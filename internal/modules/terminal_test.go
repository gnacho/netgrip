package modules

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func useFakeTerminal(t *testing.T, body string) {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "ttyd")
	if body != "" {
		if err := os.WriteFile(bin, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	oldBin, oldState := terminalBin, terminalStatePath
	terminalBin = bin
	terminalStatePath = filepath.Join(dir, "terminal.json")
	t.Cleanup(func() {
		terminalBin, terminalStatePath = oldBin, oldState
		stopTerminal()
	})
}

func TestTerminalCredentialsRandom(t *testing.T) {
	u1, p1, err := terminalCredentials()
	if err != nil {
		t.Fatal(err)
	}
	u2, p2, err := terminalCredentials()
	if err != nil {
		t.Fatal(err)
	}
	if u1 != "panel" || len(p1) != 32 {
		t.Fatalf("credentials = %q/%q", u1, p1)
	}
	if p1 == p2 {
		t.Fatalf("password repeated: %q", p1)
	}
	_ = u2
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
	// A ttyd that just stays alive: the module only needs a live child.
	useFakeTerminal(t, "exec /bin/sleep 30\n")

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
	host, user, pass := TerminalProxyTarget()
	if host == "" || user != "panel" || pass == "" {
		t.Fatalf("proxy target = %q/%q/%q", host, user, pass)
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
	if host, _, _ := TerminalProxyTarget(); host != "" {
		t.Fatalf("proxy target after stop = %q", host)
	}
}

// Stopping must work even when ttyd is gone: that is when a running shell is
// hardest to get rid of otherwise.
func TestTerminalStopWithoutTtyd(t *testing.T) {
	useFakeTerminal(t, "exec /bin/sleep 30\n")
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
