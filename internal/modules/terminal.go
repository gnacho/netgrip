package modules

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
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
// closes the shell, which is the property that makes this defensible.
//
// A panel that ends without closing it does leave an orphan, though - killing
// a parent does not kill its children on Linux, so ttyd is reparented to init
// and goes on holding its socket and whatever shells were open. That is what
// SIGKILL, an OOM kill and a panic all look like. It cannot be reached from
// the network while there is no panel proxying to it, because nothing listens
// on TCP and the socket sits in a 0700 root directory, but it is still a root
// shell nobody is accounting for, so the next start reaps it
// (ReapOrphanTerminalAtBoot, #1762).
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
	// terminalKill is a var so the reap test can lay out a fake /proc (procDir
	// is already one) and know that the kill was asked for, without needing a
	// real ttyd to kill.
	terminalKill = func(pid int) error {
		proc, err := os.FindProcess(pid)
		if err != nil {
			return err
		}
		return proc.Signal(syscall.SIGKILL)
	}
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
	// terminalExited is written by the goroutine that waits for the child and
	// read by ProbeTerminal, both under terminalMu. ProbeTerminal used to get
	// the same answer from cmd.ProcessState, which the mutex does not cover:
	// it guards the pointer, not the struct behind it, and Wait writes that
	// field from another goroutine (#1762).
	terminalExited bool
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
	probe.Running = terminalCmd != nil && !terminalExited
	terminalMu.Unlock()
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
	// Published before the wait starts, because the child can die between the
	// two and the flag is only set for the child that is current: the other
	// order loses that death and leaves a dead shell reported as running.
	terminalMu.Lock()
	terminalCmd, terminalExited = cmd, false
	terminalMu.Unlock()
	// Reaped from the start, so a shell that dies is seen as dead by both the
	// wait below and ProbeTerminal.
	gone := make(chan error, 1)
	go func() {
		err := cmd.Wait()
		terminalMu.Lock()
		if terminalCmd == cmd {
			terminalExited = true
		}
		terminalMu.Unlock()
		gone <- err
	}()
	// Wait for the socket rather than for a fixed delay: the answer to "is
	// there a shell listening" is the socket being there, and an old ttyd
	// without unix socket support exits instead of creating it.
	if err := waitForSocket(gone, sock, 3*time.Second); err != nil {
		_ = cmd.Process.Kill()
		terminalMu.Lock()
		if terminalCmd == cmd {
			terminalCmd, terminalExited = nil, false
		}
		terminalMu.Unlock()
		return err
	}
	state := terminalState{Socket: sock, PID: cmd.Process.Pid, Since: time.Now().Unix()}
	if data, err := json.MarshalIndent(state, "", "  "); err == nil {
		_ = writeFileAtomic(terminalStatePath, data)
	}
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
	terminalCmd, terminalExited = nil, false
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

// isNetgripTerminal reports whether an argv is one of our shells. The socket
// is the whole test: the ttyd package's own service listens on TCP and is
// started by procd, so it is an orphan by the PPID check and has to be told
// apart here, and nothing but this file ever passes -i with that path.
func isNetgripTerminal(args []string, sock string) bool {
	if len(args) < 3 || filepath.Base(args[0]) != filepath.Base(terminalBin) {
		return false
	}
	for i := 0; i+1 < len(args); i++ {
		if args[i] == "-i" && args[i+1] == sock {
			return true
		}
	}
	return false
}

// ReapOrphanTerminalAtBoot ends a shell left behind by a panel that stopped
// without closing it. Killing a process does not kill its children on Linux,
// so a SIGKILL, an OOM kill or a panic leaves ttyd reparented to init with
// whatever shells were open still attached (#1762).
//
// The other half of the issue was to start ttyd with a parent death signal
// instead. That one is not taken: on Linux PDEATHSIG is delivered when the
// *thread* that forked exits, not the process, and the Go runtime is free to
// retire that thread at any moment (golang/go#27505), so the shell would die
// under the user at random. Cleaning up at start has no such edge.
//
// Two checks, both required. The argv has to carry our socket, which is what
// separates our shell from the ttyd package's service. And the parent has to
// be init: a ttyd whose parent is alive belongs to a panel that is serving
// it, and ending someone else's shell is exactly what StopTerminalOnExit is
// careful not to do.
func ReapOrphanTerminalAtBoot() {
	sock := terminalSocket()
	entries, err := os.ReadDir(procDir)
	if err != nil {
		return
	}
	reaped := false
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid == os.Getpid() {
			continue
		}
		// Anything unreadable from here on is a process that ended while it
		// was being looked at, which needs no reaping.
		cmdline, err := os.ReadFile(filepath.Join(procDir, e.Name(), "cmdline"))
		if err != nil {
			continue
		}
		args := strings.Split(strings.TrimRight(string(cmdline), "\x00"), "\x00")
		if !isNetgripTerminal(args, sock) {
			continue
		}
		stat, err := os.ReadFile(filepath.Join(procDir, e.Name(), "stat"))
		if err != nil {
			continue
		}
		if p, ok := parseProcessStat(string(stat)); !ok || p.PPID != 1 {
			continue
		}
		if err := terminalKill(pid); err != nil {
			log.Printf("netgrip: orphan web terminal %d: %v", pid, err)
			continue
		}
		log.Printf("netgrip: ended an orphan web terminal (pid %d)", pid)
		reaped = true
	}
	if reaped {
		// The socket outlives a killed ttyd and the state file describes a
		// shell that is gone. Only after a kill: a live panel elsewhere is
		// listening on that socket, and unlinking it would cut its terminal
		// off as surely as killing the process.
		_ = os.Remove(sock)
		_ = os.Remove(terminalStatePath)
	}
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
