package modules

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"sync"
	"time"
)

// Web terminal (#1106). The panel can hand out a root shell through ttyd,
// but only behind the panel's own session: ttyd binds to 127.0.0.1 with
// random credentials the browser never sees, and every request is proxied by
// the panel after requireAuth.
//
// The process is a child of the panel, not a procd service: closing the panel
// closes the shell, which is the property that makes this defensible. A crash
// of the panel leaves no orphan shell listening.
var (
	terminalBin  = "ttyd"
	terminalPort = 7681
	// terminalStatePath is a var so tests can point it at a temp dir.
	terminalStatePath = "/etc/netgrip/terminal.json"
)

type terminalState struct {
	User  string `json:"user"`
	Pass  string `json:"pass"`
	PID   int    `json:"pid"`
	Port  int    `json:"port"`
	Since int64  `json:"since"`
}

// TerminalProbe is the API view.
type TerminalProbe struct {
	// Available is false when the ttyd package is not installed.
	Available bool `json:"available"`
	Running   bool `json:"running"`
	Port      int  `json:"port,omitempty"`
}

var (
	terminalMu  sync.Mutex
	terminalCmd *exec.Cmd
)

// terminalCredentials returns a random user and password for the local ttyd.
// The browser never sees them: the panel injects them in the proxied request.
func terminalCredentials() (user, pass string, err error) {
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return "", "", err
	}
	return "panel", hex.EncodeToString(raw), nil
}

// terminalAvailable reports whether ttyd is on PATH.
func terminalAvailable() bool {
	_, err := exec.LookPath(terminalBin)
	return err == nil
}

// ProbeTerminal reports availability and whether the child is alive.
func ProbeTerminal() TerminalProbe {
	probe := TerminalProbe{Available: terminalAvailable()}
	terminalMu.Lock()
	cmd := terminalCmd
	terminalMu.Unlock()
	if cmd != nil && cmd.Process != nil && cmd.ProcessState == nil {
		probe.Running = true
		probe.Port = terminalPort
	}
	return probe
}

// startTerminal launches ttyd bound to loopback with a base path, so the
// proxy can mount it under /terminal/.
func startTerminal() error {
	user, pass, err := terminalCredentials()
	if err != nil {
		return err
	}
	// Fail early when the port is taken: ttyd would exit a second later and
	// the panel would report a shell that never listened.
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", terminalPort))
	if err != nil {
		return fmt.Errorf("terminal port %d is busy: %w", terminalPort, err)
	}
	_ = ln.Close()

	cmd := exec.Command(terminalBin,
		"-i", "127.0.0.1",
		"-p", fmt.Sprint(terminalPort),
		"-b", "/terminal/",
		"-c", user+":"+pass,
		"-W",
		"/bin/login",
	)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start ttyd: %w", err)
	}
	// Give ttyd a moment to bind; if it died, say so instead of pretending.
	// ProcessState is only filled in by Wait, so the wait has to be running
	// already: reading it after a bare Sleep was always nil and this check
	// never fired.
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	select {
	case err := <-exited:
		return fmt.Errorf("ttyd exited right after starting: %v", err)
	case <-time.After(400 * time.Millisecond):
	}
	state := terminalState{User: user, Pass: pass, PID: cmd.Process.Pid, Port: terminalPort, Since: time.Now().Unix()}
	if data, err := json.MarshalIndent(state, "", "  "); err == nil {
		_ = writeFileAtomic(terminalStatePath, data)
	}
	terminalMu.Lock()
	terminalCmd = cmd
	terminalMu.Unlock()
	return nil
}

func stopTerminal() {
	terminalMu.Lock()
	cmd := terminalCmd
	terminalCmd = nil
	terminalMu.Unlock()
	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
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

// TerminalProxyTarget is where the panel proxies /terminal/: loopback and the
// fixed port, never the LAN.
func TerminalProxyTarget() (host string, user, pass string) {
	terminalMu.Lock()
	cmd := terminalCmd
	terminalMu.Unlock()
	if cmd == nil {
		return "", "", ""
	}
	data, err := os.ReadFile(terminalStatePath)
	if err != nil {
		return "", "", ""
	}
	var st terminalState
	if err := json.Unmarshal(data, &st); err != nil {
		return "", "", ""
	}
	return fmt.Sprintf("127.0.0.1:%d", st.Port), st.User, st.Pass
}

// StopTerminalOnExit is what the panel calls on shutdown so no shell outlives
// it.
func StopTerminalOnExit() { stopTerminal() }
