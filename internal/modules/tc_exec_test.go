package modules

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// tc calls run under a deadline: a tc stuck on a netlink dump must not hold
// the request that asked (#1046).
func TestTCEnforcesDeadline(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "tc"), []byte("#!/bin/sh\nexec /bin/sleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)

	old := tcCommandTimeout
	tcCommandTimeout = 200 * time.Millisecond
	t.Cleanup(func() { tcCommandTimeout = old })

	start := time.Now()
	if got := tcQdiscShow("lan2"); got != "" {
		t.Fatalf("a hung tc must report nothing, got %q", got)
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("tc qdisc show took %s, the deadline did not cut the child", elapsed)
	}
}

// The conversion must not change what the parsers see: the same combined
// output the callers read for "noqueue" and "qdisc tbf".
func TestTCParsingKeepsOutput(t *testing.T) {
	bin := t.TempDir()
	script := `#!/bin/sh
case "$*" in
  "qdisc show dev lan2") printf 'qdisc noqueue 0: root refcnt 2\n' ;;
  "qdisc show dev lan3") printf 'qdisc tbf 1: root refcnt 2 rate 10Mbit\n' ;;
  "qdisc add dev lan2 clsact") echo 'RTNETLINK answers: File exists' >&2; exit 2 ;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "tc"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)

	if got := tcQdiscShow("lan2"); !strings.Contains(got, "noqueue") {
		t.Fatalf("tcQdiscShow(lan2) = %q, want the noqueue line", got)
	}
	if got := tcQdiscShow("lan3"); !strings.Contains(got, "qdisc tbf") {
		t.Fatalf("tcQdiscShow(lan3) = %q, want the tbf line", got)
	}
	// The error text on stderr is what ensureClsact matches on: it must reach
	// the caller.
	out, err := tcRun("qdisc", "add", "dev", "lan2", "clsact")
	if err == nil || !strings.Contains(string(out), "File exists") {
		t.Fatalf("tcRun = %q, %v: want the File exists text with an error", out, err)
	}
}
