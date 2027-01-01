package modules

import (
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// watchdogEnv points the script and the markers at a temporary directory
// and shrinks the sleeps, so a test runs the real script in milliseconds.
func watchdogEnv(t *testing.T) (dir, script, armed, done string) {
	t.Helper()
	dir = t.TempDir()
	script = filepath.Join(dir, "watchdog.sh")
	armed = filepath.Join(dir, "rollback.armed")
	done = filepath.Join(dir, "rollback.done")

	oldScript, oldArmed, oldDone := watchdogScriptPath, rollbackArmedPath, rollbackDonePath
	oldDelay, oldLog, oldInit := watchdogDelay, rollbackLogPath, watchdogInitScript
	watchdogScriptPath, rollbackArmedPath, rollbackDonePath = script, armed, done
	rollbackLogPath = filepath.Join(dir, "rollback.log")
	// The service script is a stub that records how it was called, so no
	// test reaches the host's /etc/init.d and the order can be checked.
	watchdogInitScript = filepath.Join(dir, "initd")
	stub := "#!/bin/sh\necho \"$1\" >> " + shellQuote(filepath.Join(dir, "initd.calls")) + "\n"
	if err := os.WriteFile(watchdogInitScript, []byte(stub), 0755); err != nil {
		t.Fatalf("init stub: %v", err)
	}
	watchdogDelay = 0
	t.Cleanup(func() {
		watchdogScriptPath, rollbackArmedPath, rollbackDonePath = oldScript, oldArmed, oldDone
		watchdogDelay, rollbackLogPath, watchdogInitScript = oldDelay, oldLog, oldInit
	})
	return dir, script, armed, done
}

// Arm must refuse to promise a rollback when there is nothing to roll back
// to: no rescue copy, or an empty one, arms nothing.
func TestArmUpdateWatchdogSkipsWithoutARescueCopy(t *testing.T) {
	_, script, armed, _ := watchdogEnv(t)

	called := 0
	oldRun := runDetached
	runDetached = func(string) error { called++; return nil }
	t.Cleanup(func() { runDetached = oldRun })

	// No rescue path at all.
	if err := armUpdateWatchdog("/bin/netgrip", "", "v1"); err != nil {
		t.Fatalf("arm reported an error, want a silent skip: %v", err)
	}
	// An empty rescue file is no rescue either.
	empty := filepath.Join(t.TempDir(), "empty.prev")
	_ = os.WriteFile(empty, nil, 0644)
	if err := armUpdateWatchdog("/bin/netgrip", empty, "v1"); err != nil {
		t.Fatalf("arm reported an error on an empty rescue copy: %v", err)
	}

	if called != 0 {
		t.Fatalf("runDetached was called %d times with nothing to restore", called)
	}
	if _, err := os.Stat(armed); !os.IsNotExist(err) {
		t.Fatal("an armed marker exists without a rescue copy")
	}
	if _, err := os.Stat(script); !os.IsNotExist(err) {
		t.Fatal("a script was written with nothing to restore")
	}
}

// The happy path of arming: script written and executable, armed marker
// carries the version, a stale done marker is cleared so this update gets
// its own attempt, and the script actually starts.
func TestArmUpdateWatchdogWritesScriptAndStartsIt(t *testing.T) {
	_, script, armed, done := watchdogEnv(t)
	_ = os.WriteFile(done, []byte("old"), 0644)

	prev := filepath.Join(t.TempDir(), "netgrip.prev")
	if err := os.WriteFile(prev, []byte("old-binary-bytes"), 0755); err != nil {
		t.Fatalf("seed: %v", err)
	}

	started := 0
	oldRun := runDetached
	runDetached = func(string) error { started++; return nil }
	t.Cleanup(func() { runDetached = oldRun })

	if err := armUpdateWatchdog("/bin/netgrip", prev, "v1.2.4"); err != nil {
		t.Fatalf("arm: %v", err)
	}
	if started != 1 {
		t.Fatalf("runDetached called %d times, want once", started)
	}
	info, err := os.Stat(script)
	if err != nil {
		t.Fatalf("script: %v", err)
	}
	if perm := info.Mode().Perm(); perm&0o111 == 0 {
		t.Fatalf("script mode %v is not executable", perm)
	}
	body, _ := os.ReadFile(script)
	for _, want := range []string{"/bin/netgrip", prev, "v1.2.4", "cp ", watchdogInitScript} {
		if !strings.Contains(string(body), want) {
			t.Errorf("script is missing %q", want)
		}
	}
	armedBody, err := os.ReadFile(armed)
	if err != nil {
		t.Fatalf("armed marker: %v", err)
	}
	if strings.TrimSpace(string(armedBody)) != "v1.2.4" {
		t.Fatalf("armed marker = %q, want the version", armedBody)
	}
	if _, err := os.Stat(done); !os.IsNotExist(err) {
		t.Fatal("a stale done marker survived arming")
	}
}

// A build must fail loudly, not render a broken script, when the paths are
// missing: an empty BIN would mean cp over an empty path.
func TestBuildWatchdogScriptRejectsMissingPaths(t *testing.T) {
	if _, err := buildWatchdogScript("", "/tmp/prev", "v1"); err == nil {
		t.Fatal("empty bin path accepted")
	}
	if _, err := buildWatchdogScript("/bin/netgrip", "", "v1"); err == nil {
		t.Fatal("empty rescue path accepted")
	}
}

// The date format inside the script carries percent signs; a formatter that
// treats the script as a format string would corrupt it. The tokens must
// survive rendering verbatim.
func TestBuildWatchdogScriptKeepsPercentSigns(t *testing.T) {
	out, err := buildWatchdogScript("/bin/netgrip", "/tmp/netgrip.prev", "v1.2.4")
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if !strings.Contains(out, `date '+%Y-%m-%d %H:%M:%S'`) {
		t.Fatal("the date format was mangled by substitution")
	}
	if !strings.Contains(out, "$((n+1))") {
		t.Fatal("the loop counter was mangled by substitution")
	}
}

// The values the script receives are data. Whatever they look like, sh must
// read back the same text and run nothing: the assignments are executed for
// real, up to the first sleep, and the variables printed afterwards.
func TestWatchdogScriptValuesAreInert(t *testing.T) {
	watchdogEnv(t)
	touched := filepath.Join(t.TempDir(), "touched")

	for name, value := range map[string]string{
		"plain":                "v1.2.4",
		"command substitution": "1.2.3$(touch " + touched + ")",
		"backticks":            "1.2.3`touch " + touched + "`",
		"single quote":         "1.2.3'; touch " + touched + "; '",
		"double quote":         `1.2.3"; touch ` + touched + `; "`,
		"variable and escape":  `1.2.3$HOME\\n\$x`,
		"another slot's token": "__VERSION__$(touch " + touched + ")__PREV____LOG__",
	} {
		t.Run(name, func(t *testing.T) {
			_ = os.Remove(touched)
			bin, prev := "/usr/bin/"+value, "/tmp/"+value
			rendered, err := buildWatchdogScript(bin, prev, value)
			if err != nil {
				t.Fatalf("build: %v", err)
			}
			assignments, _, found := strings.Cut(rendered, "\nsleep ")
			if !found {
				t.Fatal("the script no longer sleeps after its assignments: adjust the cut")
			}
			show := "\nprintf '%s\\n' \"$BIN\" \"$PREV\" \"$VERSION\" \"$MARKER\" \"$DONE\" \"$LOG\"\n"
			out, err := exec.Command("sh", "-c", assignments+show).CombinedOutput()
			if err != nil {
				t.Errorf("assignments failed: %v\n%s", err, out)
			}
			if _, err := os.Stat(touched); !os.IsNotExist(err) {
				t.Error("a value was executed by the shell")
			}
			want := strings.Join([]string{bin, prev, value, rollbackArmedPath, rollbackDonePath, rollbackLogPath}, "\n") + "\n"
			if string(out) != want {
				t.Errorf("sh read back\n%swant\n%s", out, want)
			}
		})
	}
}

// THE GATE, run for real: the script, executed by sh on this host, against
// a closed port, must restore the rescue copy over the panel binary, write
// the done marker and consume the armed one. This is the behaviour the
// router will rely on.
func TestWatchdogScriptRollsBackWhenThePanelNeverComesUp(t *testing.T) {
	_, script, armed, done := watchdogEnv(t)

	bin := filepath.Join(t.TempDir(), "netgrip")
	if err := os.WriteFile(bin, []byte("new-broken-binary"), 0755); err != nil {
		t.Fatalf("seed bin: %v", err)
	}
	prev := filepath.Join(t.TempDir(), "netgrip.prev")
	if err := os.WriteFile(prev, []byte("old-good-binary"), 0755); err != nil {
		t.Fatalf("seed prev: %v", err)
	}

	rendered, err := buildWatchdogScript(bin, prev, "v1.2.4")
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if err := os.WriteFile(script, []byte(rendered), 0755); err != nil {
		t.Fatalf("write: %v", err)
	}
	_ = os.WriteFile(armed, []byte("v1.2.4"), 0644)

	runWatchdog(t, rendered, map[string]string{
		"NETGRIP_WATCH_PORT":     pickClosedPort(t),
		"NETGRIP_WATCH_TRIES":    "2",
		"NETGRIP_WATCH_POLLWAIT": "0",
	})

	if got, err := os.ReadFile(bin); err != nil || string(got) != "old-good-binary" {
		t.Fatalf("the panel binary was not restored: got %q err=%v", got, err)
	}
	if _, err := os.Stat(done); err != nil {
		t.Fatalf("the done marker was not written: %v", err)
	}
	if _, err := os.Stat(armed); !os.IsNotExist(err) {
		t.Fatal("the armed marker survived the rollback: a rerun could fire again")
	}
	logBody, _ := os.ReadFile(rollbackLogPath)
	if !strings.Contains(string(logBody), "v1.2.4") {
		t.Fatalf("the rollback log does not name the failed version: %q", logBody)
	}
}

// The other half of the gate: with the panel up, the script must leave the
// binary untouched and clear the armed marker.
func TestWatchdogScriptLeavesEverythingWhenThePanelIsUp(t *testing.T) {
	_, script, armed, done := watchdogEnv(t)

	bin := filepath.Join(t.TempDir(), "netgrip")
	if err := os.WriteFile(bin, []byte("new-good-binary"), 0755); err != nil {
		t.Fatalf("seed bin: %v", err)
	}
	prev := filepath.Join(t.TempDir(), "netgrip.prev")
	if err := os.WriteFile(prev, []byte("old-good-binary"), 0755); err != nil {
		t.Fatalf("seed prev: %v", err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(200)
	}))
	t.Cleanup(srv.Close)
	port := srv.Listener.Addr().(*net.TCPAddr).Port

	rendered, err := buildWatchdogScript(bin, prev, "v1.2.4")
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if err := os.WriteFile(script, []byte(rendered), 0755); err != nil {
		t.Fatalf("write: %v", err)
	}
	_ = os.WriteFile(armed, []byte("v1.2.4"), 0644)

	runWatchdog(t, rendered, map[string]string{
		"NETGRIP_WATCH_PORT":     strconv.Itoa(port),
		"NETGRIP_WATCH_HTTPS":    "0",
		"NETGRIP_WATCH_TRIES":    "1",
		"NETGRIP_WATCH_POLLWAIT": "0",
	})

	if got, err := os.ReadFile(bin); err != nil || string(got) != "new-good-binary" {
		t.Fatalf("the running panel's binary was replaced: got %q err=%v", got, err)
	}
	if _, err := os.Stat(armed); !os.IsNotExist(err) {
		t.Fatal("the armed marker survived a live panel")
	}
	if _, err := os.Stat(done); !os.IsNotExist(err) {
		t.Fatal("a live panel must not produce a done marker: nothing fired")
	}
}

// A version that hangs is still running when the watchdog fires, and the
// stop may not end it. Copying over a running binary fails with "Text file
// busy"; the rollback must still put the previous version back (#1888).
func TestWatchdogScriptRestoresOverARunningBinary(t *testing.T) {
	dir, _, armed, done := watchdogEnv(t)

	sleepBin, err := exec.LookPath("sleep")
	if err != nil {
		t.Skip("no sleep binary on this host")
	}
	body, err := os.ReadFile(sleepBin)
	if err != nil {
		t.Fatalf("read sleep: %v", err)
	}
	bin := filepath.Join(t.TempDir(), "netgrip")
	if err := os.WriteFile(bin, body, 0755); err != nil {
		t.Fatalf("seed bin: %v", err)
	}
	hung := exec.Command(bin, "30")
	if err := hung.Start(); err != nil {
		t.Fatalf("start the hung binary: %v", err)
	}
	t.Cleanup(func() { _ = hung.Process.Kill(); _ = hung.Wait() })
	// Proof the case is the one in the issue: a plain copy over it fails.
	if err := os.WriteFile(bin, []byte("x"), 0755); err == nil {
		t.Fatal("writing over the running binary worked; this host cannot reproduce the busy case")
	}
	prev := filepath.Join(t.TempDir(), "netgrip.prev")
	if err := os.WriteFile(prev, []byte("old-good-binary"), 0755); err != nil {
		t.Fatalf("seed prev: %v", err)
	}
	rendered, err := buildWatchdogScript(bin, prev, "v1.2.4")
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	_ = os.WriteFile(armed, []byte("v1.2.4"), 0644)

	runWatchdog(t, rendered, map[string]string{
		"NETGRIP_WATCH_PORT":     pickClosedPort(t),
		"NETGRIP_WATCH_TRIES":    "1",
		"NETGRIP_WATCH_POLLWAIT": "0",
	})

	if got, err := os.ReadFile(bin); err != nil || string(got) != "old-good-binary" {
		t.Fatalf("the previous binary was not restored over the running one: got %d bytes, err=%v", len(got), err)
	}
	if _, err := os.Stat(done); err != nil {
		t.Fatalf("the done marker was not written: %v", err)
	}
	logBody, _ := os.ReadFile(rollbackLogPath)
	if !strings.Contains(string(logBody), "rolled back") {
		t.Fatalf("the rollback log does not say it rolled back: %q", logBody)
	}
	if calls, _ := os.ReadFile(filepath.Join(dir, "initd.calls")); string(calls) != "stop\nstart\n" {
		t.Fatalf("service calls = %q, want stop then start", calls)
	}
}

// When the copy cannot be made at all, the log must say the rollback
// failed instead of staying silent, and the service is still started once.
func TestWatchdogScriptLogsARollbackThatFailed(t *testing.T) {
	dir, _, armed, done := watchdogEnv(t)
	if os.Geteuid() == 0 {
		t.Skip("root writes through read-only directories")
	}

	ro := t.TempDir()
	bin := filepath.Join(ro, "netgrip")
	if err := os.WriteFile(bin, []byte("new-broken-binary"), 0755); err != nil {
		t.Fatalf("seed bin: %v", err)
	}
	if err := os.Chmod(bin, 0555); err != nil {
		t.Fatalf("chmod bin: %v", err)
	}
	if err := os.Chmod(ro, 0555); err != nil {
		t.Fatalf("chmod dir: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(ro, 0755) })
	prev := filepath.Join(t.TempDir(), "netgrip.prev")
	_ = os.WriteFile(prev, []byte("old-good-binary"), 0755)
	rendered, err := buildWatchdogScript(bin, prev, "v1.2.4")
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	_ = os.WriteFile(armed, []byte("v1.2.4"), 0644)

	runWatchdog(t, rendered, map[string]string{
		"NETGRIP_WATCH_PORT":     pickClosedPort(t),
		"NETGRIP_WATCH_TRIES":    "1",
		"NETGRIP_WATCH_POLLWAIT": "0",
	})

	if got, _ := os.ReadFile(bin); string(got) != "new-broken-binary" {
		t.Fatalf("bin changed in a read-only directory: %q", got)
	}
	logBody, _ := os.ReadFile(rollbackLogPath)
	if !strings.Contains(string(logBody), "rollback failed") || strings.Contains(string(logBody), "rolled back") {
		t.Fatalf("the log must report the failed rollback and only that: %q", logBody)
	}
	if _, err := os.Stat(done); err != nil {
		t.Fatalf("the done marker was not written: %v", err)
	}
	if calls, _ := os.ReadFile(filepath.Join(dir, "initd.calls")); string(calls) != "stop\nstart\n" {
		t.Fatalf("service calls = %q, want stop then start", calls)
	}
}

// A stale done marker from a previous rollback in the same boot stops a
// rerun from firing, even with an armed marker present: one attempt per
// update is the whole point.
func TestWatchdogScriptRefusesToFireTwice(t *testing.T) {
	_, script, armed, done := watchdogEnv(t)

	bin := filepath.Join(t.TempDir(), "netgrip")
	_ = os.WriteFile(bin, []byte("new-broken-binary"), 0755)
	prev := filepath.Join(t.TempDir(), "netgrip.prev")
	_ = os.WriteFile(prev, []byte("old-good-binary"), 0755)

	rendered, err := buildWatchdogScript(bin, prev, "v1.2.4")
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if err := os.WriteFile(script, []byte(rendered), 0755); err != nil {
		t.Fatalf("write: %v", err)
	}
	_ = os.WriteFile(armed, []byte("v1.2.4"), 0644)
	_ = os.WriteFile(done, []byte("v1.2.3"), 0644)

	runWatchdog(t, rendered, map[string]string{
		"NETGRIP_WATCH_PORT":     pickClosedPort(t),
		"NETGRIP_WATCH_TRIES":    "1",
		"NETGRIP_WATCH_POLLWAIT": "0",
	})

	if got, _ := os.ReadFile(bin); string(got) != "new-broken-binary" {
		t.Fatalf("the script rolled back despite the done marker: %q", got)
	}
	if _, err := os.Stat(armed); err != nil {
		t.Fatal("the armed marker was consumed by a run that refused to fire")
	}
}

// A panel start clears the armed marker, whichever version came back: the
// decision window only spans the post-restart gap. With no pending marker
// at all (a plain manual restart during the window) it clears too.
func TestConfirmSelfUpdateClearsTheArmedMarkerOnAnyStart(t *testing.T) {
	withTempUpdateMarkers(t)

	oldArmed := rollbackArmedPath
	rollbackArmedPath = filepath.Join(t.TempDir(), "rollback.armed")
	t.Cleanup(func() { rollbackArmedPath = oldArmed })

	if err := os.WriteFile(rollbackArmedPath, []byte("v1.2.4"), 0644); err != nil {
		t.Fatalf("seed armed: %v", err)
	}
	ConfirmSelfUpdate("1.2.3")
	if _, err := os.Stat(rollbackArmedPath); !os.IsNotExist(err) {
		t.Fatal("a plain start left the armed marker behind")
	}
}

// runWatchdog executes the rendered script for real, with the sleeps zeroed
// by the environment overrides the script honours.
func runWatchdog(t *testing.T, rendered string, env map[string]string) {
	t.Helper()
	// The top sleep comes from DELAY, substituted at build time from
	// watchdogDelay (0 in these tests): nothing to zero again.
	cmd := exec.Command("sh")
	cmd.Env = append(os.Environ(), "NETGRIP_WATCH_DELAY=0")
	for k, v := range env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	cmd.Stdin = strings.NewReader(rendered)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("watchdog script failed: %v\n%s", err, out)
	}
}

// pickClosedPort returns an address nothing listens on, so the panel check
// fails with a connection refused instead of a timeout.
func pickClosedPort(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	// Close it and hope nobody rebinds: a refused connection is what the
	// script must see. Good enough for a test window of milliseconds.
	_ = l.Close()
	return strconv.Itoa(port)
}
