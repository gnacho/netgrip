package mcp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gnacho/netgrip/internal/execx"
)

// fakeUCI puts a stub uci first in PATH and returns when it is done.
func fakeUCI(t *testing.T, body string) {
	t.Helper()
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "uci"), []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
}

func shortenProbe(t *testing.T) {
	t.Helper()
	old := execx.Probe
	execx.Probe = 200 * time.Millisecond
	t.Cleanup(func() { execx.Probe = old })
}

// The MCP endpoint reads its settings from UCI on every request: a uci behind
// a lock must cost the deadline, not the request (#1046).
func TestUCIGetRealEnforcesDeadline(t *testing.T) {
	fakeUCI(t, "exec /bin/sleep 30\n")
	shortenProbe(t)

	start := time.Now()
	if got := uciGetReal("netgrip.mcp.enabled"); got != "" {
		t.Fatalf("a hung uci must read as empty, got %q", got)
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("uciGetReal took %s, the deadline did not cut the child", elapsed)
	}
}

func TestUCIGetRealKeepsStdout(t *testing.T) {
	fakeUCI(t, "printf '1\\n'; echo warning >&2\n")

	if got := uciGetReal("netgrip.mcp.enabled"); got != "1" {
		t.Fatalf("uciGetReal = %q, want 1", got)
	}
}

// The writer keeps the command and its stderr in the error, which is what the
// panel shows when a save fails.
func TestUCISetRealKeepsErrorText(t *testing.T) {
	fakeUCI(t, "echo 'uci: Parse error' >&2; exit 1\n")

	err := uciSetReal("netgrip.mcp.enabled=1")
	if err == nil {
		t.Fatal("a failing uci set must return an error")
	}
	if !strings.Contains(err.Error(), "uci: Parse error") {
		t.Fatalf("error lost the uci output: %v", err)
	}
}
