// Package headscale tests the Headscale installer. Only the part that runs
// before the script touches the system is covered here: option parsing happens
// above the root check, so these need neither root nor network.
//
// The rest of the script cannot be driven from a test yet. It sources
// /etc/os-release by absolute path, so a run on a host that is not Debian or
// Ubuntu dies at the distribution check and no PATH stub can help. Making the
// whole installer testable is tracked separately; it was verified by hand on a
// clean Debian 13.
package headscale

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func installScript(t *testing.T) string {
	t.Helper()
	path, err := filepath.Abs("install.sh")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
	return path
}

// run returns the combined output and the exit code of the installer.
func run(t *testing.T, args ...string) (string, int) {
	t.Helper()
	cmd := exec.Command("bash", append([]string{installScript(t)}, args...)...)
	cmd.Stdin = nil
	out, err := cmd.CombinedOutput()
	code := 0
	if ee, ok := err.(*exec.ExitError); ok {
		code = ee.ExitCode()
	} else if err != nil {
		t.Fatalf("running the installer: %v", err)
	}
	return string(out), code
}

// The defect: --domain, --email and --user each shifted inside the case and the
// loop shifted again, so with nothing after them the second shift ran out of
// arguments and set -e killed the script with exit 1 and no output at all. For
// something whose documented use is `curl -fsSL ... | sudo bash -s -- --domain
// NAME`, dropping the value is an easy mistake and a bare exit code is the
// worst possible answer.
func TestEveryOptionSaysWhenItsValueIsMissing(t *testing.T) {
	for _, tc := range []struct {
		name, arg, want string
	}{
		{"domain", "--domain", "--domain needs a value"},
		{"email", "--email", "--email needs a value"},
		{"user", "--user", "--user needs a value"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, code := run(t, tc.arg)
			if code != 1 {
				t.Errorf("exit code %d, want 1", code)
			}
			if strings.TrimSpace(out) == "" {
				t.Fatalf("%s with no value printed nothing at all", tc.arg)
			}
			if !strings.Contains(out, tc.want) {
				t.Errorf("output %q does not contain %q", out, tc.want)
			}
		})
	}
}

// Swallowing the next option as the value is the same mistake one step along:
// --email --no-ui would have put "--no-ui" in the Caddyfile as the ACME
// contact, and --no-ui would never have been applied.
func TestAnOptionIsNotTakenAsAValue(t *testing.T) {
	for _, arg := range []string{"--domain", "--email", "--user"} {
		out, code := run(t, arg, "--no-ui")
		if code != 1 {
			t.Errorf("%s --no-ui: exit code %d, want 1", arg, code)
		}
		if !strings.Contains(out, "got the option --no-ui") {
			t.Errorf("%s --no-ui: output %q does not name the option it got", arg, out)
		}
	}
}

// The guard must not reject a value that is merely unusual, and a complete
// command line has to get past parsing. Without root the script stops at the
// root check, which is proof enough that nothing above it rejected the input.
func TestACompleteCommandLineGetsPastParsing(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("as root the script would carry on and install packages")
	}
	for _, args := range [][]string{
		{"--domain", "headscale.example.com"},
		{"--domain", "headscale.example.com", "--email", "me@example.com"},
		{"--domain", "headscale.example.com", "--user", "home", "--no-ui", "--force"},
	} {
		out, code := run(t, args...)
		if code != 1 || !strings.Contains(out, "run as root") {
			t.Errorf("%v: exit %d, output %q; want the root check", args, code, out)
		}
	}
}

// --help has to work before anything else, since the error messages point at it.
func TestHelpWorksAndDescribesTheOptions(t *testing.T) {
	out, code := run(t, "--help")
	if code != 0 {
		t.Errorf("exit code %d, want 0", code)
	}
	for _, opt := range []string{"--domain", "--email", "--user", "--no-ui", "--force"} {
		if !strings.Contains(out, opt) {
			t.Errorf("--help does not mention %s", opt)
		}
	}
}

// An unknown option was already handled; this keeps the new need() from
// shadowing it.
func TestAnUnknownOptionStillExplainsItself(t *testing.T) {
	out, code := run(t, "--nope")
	if code != 1 || !strings.Contains(out, "unknown option: --nope") {
		t.Errorf("exit %d, output %q", code, out)
	}
}

// A class defect rather than a single line. Under `set -euo pipefail` the
// failure of a command inside `X="$(cmd | tail -1)"` reaches the assignment
// through pipefail and set -e kills the script there, printing nothing: the
// guard written on the next line never runs. That is how the installer used to
// die with Caddy already configured and no explanation, and on an IPv6-only
// VPS it died the same way at the public-IP lookup.
//
// Structural rather than behavioural because these lines sit past the root
// check, where a test cannot reach them. The rule for this file is that a
// substitution absorbs the failure with `|| true` and then says what happened,
// which is what USER_ID already did and what made its guard work.
func TestNoCommandSubstitutionCanDieSilently(t *testing.T) {
	data, err := os.ReadFile(installScript(t))
	if err != nil {
		t.Fatal(err)
	}
	for i, line := range strings.Split(string(data), "\n") {
		code := line
		if idx := strings.Index(code, " #"); idx >= 0 {
			code = code[:idx]
		}
		if !strings.Contains(code, `="$(`) || !strings.Contains(code, "|") {
			continue
		}
		if strings.Contains(code, "|| true") {
			continue
		}
		t.Errorf("line %d: a pipe inside a substitution with no `|| true`; "+
			"pipefail plus set -e would exit here with no message:\n\t%s",
			i+1, strings.TrimSpace(line))
	}
}

// runPiped feeds the script to bash on stdin, which is how the guide and the
// script's own header tell people to run it:
//
//	curl -fsSL .../install.sh | sudo bash -s -- --domain NAME
func runPiped(t *testing.T, args ...string) (string, int) {
	t.Helper()
	data, err := os.ReadFile(installScript(t))
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", append([]string{"-s", "--"}, args...)...)
	cmd.Stdin = bytes.NewReader(data)
	out, err := cmd.CombinedOutput()
	code := 0
	if ee, ok := err.(*exec.ExitError); ok {
		code = ee.ExitCode()
	} else if err != nil {
		t.Fatalf("running the installer from a pipe: %v", err)
	}
	return string(out), code
}

// The defect: usage() read the header comment out of "$0", which is "bash" when
// the script arrives on stdin, so there was no file to read. sed exited 2 on it,
// pipefail carried that out of the pipeline and set -e ended the script before
// the exit 0 beside the call, leaving --help printing nothing at all with status
// 2 in the one form the documentation recommends (#1574). Asking an installer
// for its help before piping it into root is the careful thing to do.
func TestHelpWorksWhenPipedIntoBash(t *testing.T) {
	out, code := runPiped(t, "--help")
	if code != 0 {
		t.Errorf("exit code %d, want 0", code)
	}
	if strings.TrimSpace(out) == "" {
		t.Fatal("--help printed nothing when piped into bash")
	}
	for _, want := range []string{"--domain", "--email", "--user", "--no-ui", "--force"} {
		if !strings.Contains(out, want) {
			t.Errorf("piped --help does not mention %s", want)
		}
	}
	// Without the file there is no long help, so it has to point somewhere.
	if !strings.Contains(out, "docs/headscale.md") {
		t.Error("piped --help does not link the guide, which is the only place the full help exists")
	}
}

// The errors added in #1572 end in "(see --help)", which is only useful advice
// if --help works in the same form the error was printed in.
func TestTheAdviceInTheErrorsIsUsableWherePrinted(t *testing.T) {
	out, code := runPiped(t, "--domain")
	if code != 1 || !strings.Contains(out, "--domain needs a value") {
		t.Fatalf("piped --domain with no value: exit %d, output %q", code, out)
	}
	if !strings.Contains(out, "--help") {
		t.Fatal("the error does not point at --help")
	}
	if help, code := runPiped(t, "--help"); code != 0 || strings.TrimSpace(help) == "" {
		t.Errorf("the error points at --help, which in this form gives exit %d and %q", code, help)
	}
}
