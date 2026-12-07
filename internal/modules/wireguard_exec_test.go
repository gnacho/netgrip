package modules

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// wg calls run under a deadline: a wedged wg must not hold the request that
// asked (#1046).
func TestWGExecEnforcesDeadline(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "wg"), []byte("#!/bin/sh\nexec /bin/sleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)

	old := wgCommandTimeout
	wgCommandTimeout = 200 * time.Millisecond
	t.Cleanup(func() { wgCommandTimeout = old })

	start := time.Now()
	if wgShowIface("wg0") {
		t.Fatal("a hung wg must not report the interface up")
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("wg show took %s, the deadline did not cut the child", elapsed)
	}
}

func TestWGExecKeepsOutputAndStdin(t *testing.T) {
	bin := t.TempDir()
	script := `#!/bin/sh
case "$1" in
  show) printf 'interface: %s\n' "$2" ;;
  pubkey) read -r key; printf 'PUB-%s\n' "$key" ;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "wg"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)

	if !wgShowIface("wg0") {
		t.Fatal("a working wg show must report the interface up")
	}
	if got := wgPublicKey("abc"); got != "PUB-abc" {
		t.Fatalf("wgPublicKey = %q, the private key did not reach wg pubkey on stdin", got)
	}
}
