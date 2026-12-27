package modules

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"

	"github.com/gnacho/netgrip/internal/executor"
)

// Web terminal (#1106). The panel can hand out a root shell through ttyd,
// but only behind the panel's own session: ttyd listens on a unix socket in a
// directory only root can enter, and every request is proxied by the panel
// after requireAuth.
//
// It used to listen on 127.0.0.1 with random credentials passed as -c
// user:pass. The credentials were the right idea and argv undid it: anything
// on the router can read /proc/<pid>/cmdline, which is world readable, so an
// unprivileged process or a script in any package could read them and open a
// root shell through the local ttyd (#1333). A socket in a 0700 directory
// needs no secret: the only accounts that can connect are the ones that
// already have a shell.
//
// The process is a child of the panel, not a procd service: closing the panel
// closes the shell, which is the property that makes this defensible. A crash
// of the panel leaves no orphan shell listening.
var (
	terminalBin = "ttyd"
	// terminalPkgService is the init script the ttyd package ships. It is
	// deliberately not terminalBin: that one is a path the tests point at a
	// stand-in, and the service name is a name, not a path.
	terminalPkgService = "ttyd"
	// terminalSocketDir holds the socket and is what actually keeps other
	// local processes out: ttyd creates the socket 0660 root:root (measured
	// on OpenWrt 25.12.5, ttyd 1.7.7), and a 0700 directory settles it
	// without depending on the socket's own mode or on a race to chmod it.
	// A var so tests can point it at a temp dir.
	terminalSocketDir = "/var/run/netgrip-terminal"
	// terminalStatePath is a var so tests can point it at a temp dir.
	terminalStatePath = "/etc/netgrip/terminal.json"
)

func terminalSocket() string { return filepath.Join(terminalSocketDir, "ttyd.sock") }

type terminalState struct {
	Socket string `json:"socket"`
	PID    int    `json:"pid"`
	Since  int64  `json:"since"`
}

// TerminalPackagedService is the ttyd package's own procd service, which the
// panel neither uses nor manages (#1345). Installing ttyd starts it: OpenWrt's
// default_postinst runs `enable` and `start` for every init script a package
// ships, and the shipped /etc/config/ttyd is `option interface '@lan'` with
// `option command '/bin/login'` and no `credential`, so the service answers on
// the LAN bridge at ttyd's default port over plain HTTP and offers a root
// login prompt in cleartext. The panel only needs the binary, so this is
// reported to be turned off, not managed: somebody may be running it on
// purpose and the panel does not get to decide that.
type TerminalPackagedService struct {
	// Present is whether /etc/init.d/ttyd exists at all.
	Present bool `json:"present"`
	Enabled bool `json:"enabled"`
	Running bool `json:"running"`
}

// TerminalProbe is the API view.
type TerminalProbe struct {
	// Available is false when the ttyd package is not installed.
	Available bool                    `json:"available"`
	Running   bool                    `json:"running"`
	Packaged  TerminalPackagedService `json:"packaged"`
}

var (
	terminalMu  sync.Mutex
	terminalCmd *exec.Cmd
)

// terminalAvailable reports whether ttyd is on PATH.
func terminalAvailable() bool {
	_, err := exec.LookPath(terminalBin)
	return err == nil
}

// probeTerminalPackaged looks for the package's init script and asks for its
// state only when it is there, so the usual router pays no process spawn for a
// service it does not have. The directory and both checks are parameters so
// the test does not need a router.
func probeTerminalPackaged(dir string, enabled, running func(string) bool) TerminalPackagedService {
	info, err := os.Stat(filepath.Join(dir, terminalPkgService))
	if err != nil || info.IsDir() {
		return TerminalPackagedService{}
	}
	return TerminalPackagedService{
		Present: true,
		Enabled: enabled(terminalPkgService),
		Running: running(terminalPkgService),
	}
}

// ProbeTerminal reports availability and whether the child is alive.
func ProbeTerminal() TerminalProbe {
	probe := TerminalProbe{
		Available: terminalAvailable(),
		Packaged:  probeTerminalPackaged(initdDir, executor.ServiceEnabled, executor.ServiceRunning),
	}
	terminalMu.Lock()
	cmd := terminalCmd
	terminalMu.Unlock()
	if cmd != nil && cmd.Process != nil && cmd.ProcessState == nil {
		probe.Running = true
	}
	return probe
}

// startTerminal launches ttyd on a unix socket with a base path, so the proxy
// can mount it under /terminal/.
func startTerminal() error {
	sock := terminalSocket()
	// The directory is the access control, so it is made before ttyd runs
	// and its mode is set explicitly: MkdirAll goes through the umask, and a
	// 0755 directory would leave the socket's own 0660 as the only barrier.
	if err := os.MkdirAll(terminalSocketDir, 0o700); err != nil {
		return fmt.Errorf("terminal socket directory: %w", err)
	}
	if err := os.Chmod(terminalSocketDir, 0o700); err != nil {
		return fmt.Errorf("terminal socket directory mode: %w", err)
	}
	// A socket left behind by a killed ttyd stops the next one from binding.
	_ = os.Remove(sock)

	cmd := exec.Command(terminalBin,
		"-i", sock,
		"-b", "/terminal/",
		"-W",
		"/bin/login",
	)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start ttyd: %w", err)
	}
	// Reaped from the start, so ProcessState is set the moment it dies and
	// both the wait below and ProbeTerminal see a dead shell as dead.
	gone := make(chan error, 1)
	go func() { gone <- cmd.Wait() }()
	// Wait for the socket rather than for a fixed delay: the answer to "is
	// there a shell listening" is the socket being there, and an old ttyd
	// without unix socket support exits instead of creating it.
	if err := waitForSocket(gone, sock, 3*time.Second); err != nil {
		_ = cmd.Process.Kill()
		return err
	}
	state := terminalState{Socket: sock, PID: cmd.Process.Pid, Since: time.Now().Unix()}
	if data, err := json.MarshalIndent(state, "", "  "); err == nil {
		_ = writeFileAtomic(terminalStatePath, data)
	}
	terminalMu.Lock()
	terminalCmd = cmd
	terminalMu.Unlock()
	return nil
}

// waitForSocket returns once ttyd has created its socket, or with the reason
// it never will: it died, or it is still not there when the time is up.
func waitForSocket(gone <-chan error, sock string, timeout time.Duration) error {
	deadline := time.After(timeout)
	for {
		if fi, err := os.Stat(sock); err == nil && fi.Mode()&os.ModeSocket != 0 {
			return nil
		}
		select {
		case err := <-gone:
			return fmt.Errorf("ttyd exited right after starting (%v): it may be too old for -i <socket>", err)
		case <-deadline:
			return fmt.Errorf("ttyd did not create %s", sock)
		case <-time.After(25 * time.Millisecond):
		}
	}
}

func stopTerminal() {
	terminalMu.Lock()
	cmd := terminalCmd
	terminalCmd = nil
	terminalMu.Unlock()
	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
	_ = os.Remove(terminalSocket())
	_ = os.Remove(terminalStatePath)
}

// SetTerminal starts or stops the shell and returns the new probe.
//
// Stopping never depends on the binary being installed: a shell started
// before the package was removed must still be killable, and that is exactly
// when it matters.
func SetTerminal(enable bool) (TerminalProbe, error) {
	if !enable {
		stopTerminal()
		return ProbeTerminal(), nil
	}
	if !terminalAvailable() {
		return ProbeTerminal(), fmt.Errorf("ttyd is not installed (opkg install ttyd)")
	}
	probe := ProbeTerminal()
	if probe.Running {
		return probe, nil
	}
	if err := startTerminal(); err != nil {
		return ProbeTerminal(), err
	}
	return ProbeTerminal(), nil
}

// TerminalProxyTarget is the unix socket the panel proxies /terminal/ to, or
// "" when no shell is running. There is no host and no port: nothing listens
// on TCP, so nothing on the network can reach the shell without going
// through the panel's own session.
func TerminalProxyTarget() string {
	terminalMu.Lock()
	cmd := terminalCmd
	terminalMu.Unlock()
	if cmd == nil {
		return ""
	}
	data, err := os.ReadFile(terminalStatePath)
	if err != nil {
		return ""
	}
	var st terminalState
	if err := json.Unmarshal(data, &st); err != nil {
		return ""
	}
	return st.Socket
}

// StopTerminalOnExit is what the panel calls on shutdown so no shell outlives
// it. A panel that started none leaves the files alone: they can belong to
// the one already serving, when a second netgrip finds the port taken.
func StopTerminalOnExit() {
	terminalMu.Lock()
	started := terminalCmd != nil
	terminalMu.Unlock()
	if started {
		stopTerminal()
	}
}
