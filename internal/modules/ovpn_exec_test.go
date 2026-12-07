package modules

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The OpenVPN probes run under a deadline: a stuck pgrep or ubus must not
// hold the request that asked (#1046).
func TestOVPNProbeEnforcesDeadline(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "pgrep"), []byte("#!/bin/sh\nexec /bin/sleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)

	old := ovpnProbeTimeout
	ovpnProbeTimeout = 200 * time.Millisecond
	t.Cleanup(func() { ovpnProbeTimeout = old })

	start := time.Now()
	if ovpnRunning() {
		t.Fatal("a hung pgrep must not report the server running")
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("pgrep took %s, the deadline did not cut the child", elapsed)
	}
}

// easyrsa needs its working directory and EASYRSA_PKI in the environment, and
// its stderr is what explains a refusal: the helper must keep all three.
func TestOVPNCombinedKeepsDirEnvAndStderr(t *testing.T) {
	dir := t.TempDir()
	out, err := ovpnCombined(5*time.Second, dir, append(os.Environ(), "EASYRSA_PKI=/pki"), "sh", "-c",
		`pwd; printf 'PKI=%s\n' "$EASYRSA_PKI"; echo refused >&2; exit 3`)
	if err == nil {
		t.Fatal("a failing command must return an error")
	}
	got := string(out)
	if !strings.Contains(got, dir) {
		t.Fatalf("output has no working directory %q:\n%s", dir, got)
	}
	if !strings.Contains(got, "PKI=/pki") {
		t.Fatalf("EASYRSA_PKI did not reach the child:\n%s", got)
	}
	if !strings.Contains(got, "refused") {
		t.Fatalf("stderr was dropped, easyrsa's reason would be lost:\n%s", got)
	}
}

// Probes parse stdout only, so a warning on stderr must not become data.
func TestOVPNOutputDropsStderr(t *testing.T) {
	bin := t.TempDir()
	script := "#!/bin/sh\nprintf '12345\\n'; echo warning >&2\n"
	if err := os.WriteFile(filepath.Join(bin, "pgrep"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)

	out, err := ovpnOutput("pgrep", "-f", "openvpn")
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(string(out)); got != "12345" {
		t.Fatalf("ovpnOutput = %q, want the pid only", got)
	}
}
