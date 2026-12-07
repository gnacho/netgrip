package execx

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func fakeTool(t *testing.T, name, body string) string {
	t.Helper()
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	return bin
}

// A command that never returns must cost the budget, not the caller (#1046).
func TestOutputEnforcesDeadline(t *testing.T) {
	fakeTool(t, "uci", "exec /bin/sleep 30\n")

	start := time.Now()
	if _, err := Output(200*time.Millisecond, "uci", "show"); err == nil {
		t.Fatal("a hung command must return an error")
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("Output took %s, the deadline did not cut the child", elapsed)
	}
}

func TestOutputDropsStderr(t *testing.T) {
	fakeTool(t, "uci", "printf 'data\\n'; echo warning >&2\n")

	out, err := Output(time.Second, "uci", "show")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "warning") {
		t.Fatalf("stderr leaked into stdout: %q", out)
	}
	if !strings.Contains(string(out), "data") {
		t.Fatalf("stdout missing: %q", out)
	}
}

func TestCombinedKeepsStderr(t *testing.T) {
	fakeTool(t, "uci", "echo refused >&2; exit 3\n")

	out, err := Combined(time.Second, "uci", "commit")
	if err == nil {
		t.Fatal("a failing command must return an error")
	}
	if !strings.Contains(string(out), "refused") {
		t.Fatalf("stderr dropped: %q", out)
	}
}

func TestStdinFeedsTheChild(t *testing.T) {
	fakeTool(t, "uci", "read -r line; printf 'got:%s\\n' \"$line\"\n")

	out, err := Stdin(time.Second, "config test 'x'\n", "uci", "-m", "import", "netgrip")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "got:config test 'x'") {
		t.Fatalf("stdin did not reach the child: %q", out)
	}
}
