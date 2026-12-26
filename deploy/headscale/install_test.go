package headscale

import (
	"os/exec"
	"strings"
	"testing"
)

// A value option with nothing after it must explain itself, not exit silently
// under set -e.
func TestInstallerMissingOptionValue(t *testing.T) {
	for _, tc := range []struct {
		opt, want string
	}{
		{"--domain", "--domain is required"},
		{"--email", "--email needs a value"},
		{"--user", "--user needs a value"},
	} {
		t.Run(tc.opt, func(t *testing.T) {
			// Option parsing runs before the root check, so this never installs anything.
			out, err := exec.Command("bash", "install.sh", tc.opt).CombinedOutput()
			if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 1 {
				t.Fatalf("expected exit status 1, got %v:\n%s", err, out)
			}
			if !strings.Contains(string(out), tc.want) {
				t.Fatalf("expected output to contain %q, got:\n%s", tc.want, out)
			}
		})
	}
}
