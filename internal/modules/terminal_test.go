package modules

import (
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// useFakeTerminal puts a stand-in ttyd on the module's path. body "" means no
// binary at all; "socket" means one that behaves like the real thing and
// creates the unix socket it was given.
func useFakeTerminal(t *testing.T, body string) {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "ttyd")
	switch body {
	case "":
		// no binary written
	case "socket":
		// The real ttyd creates the socket, and that is what startTerminal
		// waits for, so the stand-in has to create one too. It re-executes
		// this test binary, which is the only thing on hand that can make a
		// unix socket without assuming socat or a netcat with -U.
		self, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		t.Setenv("NETGRIP_TTYD_HELPER", "1")
		script := "#!/bin/sh\nexec " + self + " -test.run=TestTtydHelperProcess -- \"$@\"\n"
		if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	default:
		if err := os.WriteFile(bin, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	oldBin, oldState, oldDir := terminalBin, terminalStatePath, terminalSocketDir
	terminalBin = bin
	terminalStatePath = filepath.Join(dir, "terminal.json")
	terminalSocketDir = filepath.Join(dir, "run")
	t.Cleanup(func() {
		stopTerminal()
		terminalBin, terminalStatePath, terminalSocketDir = oldBin, oldState, oldDir
	})
}

// TestTtydHelperProcess is not a test: it is the stand-in ttyd, which creates
// the socket named by -i and stays alive until it is killed.
func TestTtydHelperProcess(t *testing.T) {
	if os.Getenv("NETGRIP_TTYD_HELPER") != "1" {
		t.Skip("not the helper process")
	}
	args := os.Args
	sock := ""
	for i, a := range args {
		if a == "-i" && i+1 < len(args) {
			sock = args[i+1]
		}
	}
	if sock == "" {
		os.Exit(2)
	}
	ln, err := net.Listen("unix", sock)
	if err != nil {
		os.Exit(3)
	}
	defer ln.Close()
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, "ttyd here")
	})}
	_ = srv.Serve(ln)
}

// TestNoSecretIsPassedInArgv is #1333. ttyd used to be started with
// -c panel:<random>, and /proc/<pid>/cmdline is world readable, so anything
// on the router could read the credentials of a process that serves a root
// shell on loopback - an unprivileged process, a script in any package - and
// use them. There is now no secret to read, because there is nothing on TCP
// to connect to.
func TestNoSecretIsPassedInArgv(t *testing.T) {
	useFakeTerminal(t, "socket")
	if _, err := SetTerminal(true); err != nil {
		t.Fatalf("start: %v", err)
	}
	terminalMu.Lock()
	pid := terminalCmd.Process.Pid
	terminalMu.Unlock()

	raw, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
	if err != nil {
		t.Skipf("no /proc on this platform: %v", err)
	}
	argv := strings.Split(strings.TrimRight(string(raw), "\x00"), "\x00")
	for _, a := range argv {
		if strings.Contains(a, ":") && len(a) > 20 {
			t.Fatalf("argv still carries something that looks like a credential: %q (%v)", a, argv)
		}
		if a == "-c" || a == "--credential" {
			t.Fatalf("ttyd is still given a credential on the command line: %v", argv)
		}
		if a == "-p" || a == "--port" {
			t.Fatalf("ttyd is still listening on TCP: %v", argv)
		}
	}
}

// The directory is the access control, so its mode is the thing to check:
// ttyd creates the socket 0660 root:root, which on a 0755 directory would let
// any process with the right group in.
func TestTheSocketLivesWhereOnlyRootCanReach(t *testing.T) {
	useFakeTerminal(t, "socket")
	if _, err := SetTerminal(true); err != nil {
		t.Fatalf("start: %v", err)
	}
	fi, err := os.Stat(terminalSocketDir)
	if err != nil {
		t.Fatalf("socket directory: %v", err)
	}
	if mode := fi.Mode().Perm(); mode != 0o700 {
		t.Fatalf("socket directory is %04o, want 0700", mode)
	}
	sfi, err := os.Stat(terminalSocket())
	if err != nil {
		t.Fatalf("socket: %v", err)
	}
	if sfi.Mode()&os.ModeSocket == 0 {
		t.Fatalf("%s is not a socket: %v", terminalSocket(), sfi.Mode())
	}
	if got := TerminalProxyTarget(); got != terminalSocket() {
		t.Fatalf("proxy target = %q, want %q", got, terminalSocket())
	}
}

// A socket left behind by a killed ttyd must not stop the next one.
func TestAStaleSocketDoesNotBlockTheNextShell(t *testing.T) {
	useFakeTerminal(t, "socket")
	if err := os.MkdirAll(terminalSocketDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(terminalSocket(), []byte("stale"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := SetTerminal(true); err != nil {
		t.Fatalf("a stale socket stopped the shell: %v", err)
	}
}

// A ttyd too old for -i <socket> exits instead of creating it, and the panel
// must say so rather than report a shell nobody can reach.
func TestATtydThatNeverListensIsReported(t *testing.T) {
	useFakeTerminal(t, "exit 1\n")
	if _, err := SetTerminal(true); err == nil {
		t.Fatal("a ttyd that exited was reported as a running shell")
	}
	if probe := ProbeTerminal(); probe.Running {
		t.Fatalf("probe = %+v, want not running", probe)
	}
}

func TestProbeTerminalWithoutTtyd(t *testing.T) {
	useFakeTerminal(t, "") // no binary written
	if probe := ProbeTerminal(); probe.Available || probe.Running {
		t.Fatalf("probe = %+v, want unavailable", probe)
	}
	if _, err := SetTerminal(true); err == nil {
		t.Fatal("starting without ttyd must fail")
	}
}

func TestTerminalStartAndStop(t *testing.T) {
	useFakeTerminal(t, "socket")

	probe, err := SetTerminal(true)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if !probe.Available || !probe.Running {
		t.Fatalf("probe after start = %+v", probe)
	}
	if _, err := os.Stat(terminalStatePath); err != nil {
		t.Fatalf("state file not written: %v", err)
	}
	if sock := TerminalProxyTarget(); sock == "" {
		t.Fatal("proxy target is empty while the shell is running")
	}

	// Starting twice is a no-op, not a second shell.
	probe2, err := SetTerminal(true)
	if err != nil || !probe2.Running {
		t.Fatalf("second start = %+v, %v", probe2, err)
	}

	probe3, err := SetTerminal(false)
	if err != nil {
		t.Fatalf("stop: %v", err)
	}
	if probe3.Running {
		t.Fatalf("probe after stop = %+v", probe3)
	}
	time.Sleep(100 * time.Millisecond)
	if _, err := os.Stat(terminalStatePath); err == nil {
		t.Fatal("state file must be removed on stop")
	}
	if sock := TerminalProxyTarget(); sock != "" {
		t.Fatalf("proxy target after stop = %q", sock)
	}
}

// Stopping must work even when ttyd is gone: that is when a running shell is
// hardest to get rid of otherwise.
func TestTerminalStopWithoutTtyd(t *testing.T) {
	useFakeTerminal(t, "socket")
	if _, err := SetTerminal(true); err != nil {
		t.Fatalf("start: %v", err)
	}
	// The package disappears while the shell runs.
	terminalBin = filepath.Join(t.TempDir(), "missing")
	probe, err := SetTerminal(false)
	if err != nil {
		t.Fatalf("stop: %v", err)
	}
	if probe.Running {
		t.Fatalf("probe after stop = %+v", probe)
	}
}

// A second netgrip that finds the port taken also runs the shutdown path, and
// the socket and state file it sees belong to the one that is serving.
func TestExitLeavesAnotherPanelsTerminalAlone(t *testing.T) {
	useFakeTerminal(t, "socket")
	if _, err := SetTerminal(true); err != nil {
		t.Fatalf("start: %v", err)
	}
	terminalMu.Lock()
	cmd := terminalCmd
	terminalCmd = nil // as in a process that never started one
	terminalMu.Unlock()
	StopTerminalOnExit()
	terminalMu.Lock()
	terminalCmd = cmd
	terminalMu.Unlock()

	if TerminalProxyTarget() == "" {
		t.Fatal("the state file is gone")
	}
	if _, err := os.Stat(terminalSocket()); err != nil {
		t.Fatalf("the socket is gone: %v", err)
	}

	StopTerminalOnExit()
	if TerminalProxyTarget() != "" {
		t.Fatal("its own terminal is still there")
	}
}

// The ttyd package ships its own procd service and OpenWrt's default_postinst
// enables and starts it, so installing ttyd for the panel's terminal also puts
// a cleartext root login on the LAN. The panel does not manage that service,
// but it has to be able to say it is there (#1345).
func TestPackagedServiceIsReported(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "ttyd"), []byte("#!/bin/sh /etc/rc.common\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	yes := func(string) bool { return true }
	no := func(string) bool { return false }

	// Enabled at boot but stopped: the panel still has to warn, because the
	// next reboot brings the listener back.
	got := probeTerminalPackaged(dir, yes, no)
	if !got.Present || !got.Enabled || got.Running {
		t.Fatalf("enabled-but-stopped = %+v", got)
	}

	// Running right now.
	got = probeTerminalPackaged(dir, no, yes)
	if !got.Present || got.Enabled || !got.Running {
		t.Fatalf("running = %+v", got)
	}

	// The name it asks about must be the package's service, not something
	// else that happens to be in the directory.
	asked := ""
	probeTerminalPackaged(dir, func(n string) bool { asked = n; return false }, no)
	if asked != "ttyd" {
		t.Fatalf("asked about %q, want ttyd", asked)
	}
}

// With no init script there is no service, and nothing may be asked about it:
// ServiceRunning shells out to /etc/init.d/<name> running, and the routers
// that never installed ttyd are the common case. A directory called ttyd is
// not an init script either.
func TestPackagedServiceAbsentIsNotProbed(t *testing.T) {
	dir := t.TempDir()
	calls := 0
	count := func(string) bool { calls++; return true }

	got := probeTerminalPackaged(dir, count, count)
	if got.Present || got.Enabled || got.Running {
		t.Fatalf("missing init script = %+v", got)
	}
	if calls != 0 {
		t.Fatalf("asked the router %d times about a service that is not installed", calls)
	}

	if err := os.Mkdir(filepath.Join(dir, "ttyd"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := probeTerminalPackaged(dir, count, count); got.Present {
		t.Fatalf("a directory was taken for an init script: %+v", got)
	}
	if calls != 0 {
		t.Fatalf("asked the router %d times about a directory", calls)
	}
}

// ProbeTerminal has to carry the packaged state, which is the part the page
// reads: the helper being right is no use if the probe does not report it.
func TestProbeTerminalCarriesPackagedState(t *testing.T) {
	useFakeTerminal(t, "socket")
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "ttyd"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	old := initdDir
	initdDir = dir
	t.Cleanup(func() { initdDir = old })

	if probe := ProbeTerminal(); !probe.Packaged.Present {
		t.Fatalf("probe = %+v, want the packaged service reported", probe)
	}
}
