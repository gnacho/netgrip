package main

import (
	"io"
	"os"
	"strings"
	"testing"

	"github.com/gnacho/netgrip/internal/modules"
)

// captureStdout runs fn with stdout redirected and returns what it printed.
func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("pipe: %v", err)
	}
	os.Stdout = w
	done := make(chan string, 1)
	go func() {
		b, _ := io.ReadAll(r)
		done <- string(b)
	}()
	fn()
	_ = w.Close()
	os.Stdout = old
	return <-done
}

// captureBoth does the same for stdout and stderr, for the commands that
// print their flag usage when they refuse an argument.
func captureBoth(t *testing.T, fn func()) {
	t.Helper()
	oldOut, oldErr := os.Stdout, os.Stderr
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("pipe: %v", err)
	}
	os.Stdout, os.Stderr = w, w
	done := make(chan struct{})
	go func() {
		_, _ = io.Copy(io.Discard, r)
		close(done)
	}()
	fn()
	_ = w.Close()
	os.Stdout, os.Stderr = oldOut, oldErr
	<-done
}

// The bug: `netgrip version` was not claimed, so the panel started. It has
// to print the version (the same line -version prints) and report itself
// handled, never fall through to the server (#1281).
func TestSubcommandVersionPrintsAndIsHandled(t *testing.T) {
	var code int
	var handled bool
	out := captureStdout(t, func() {
		code, handled = subcommand([]string{"version"})
	})

	if !handled {
		t.Fatal("`netgrip version` was not handled: it would start the panel")
	}
	if code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	if strings.TrimSpace(out) != version {
		t.Fatalf("printed %q, want the version %q", strings.TrimSpace(out), version)
	}
}

// A flag is the panel's business, not a subcommand's: -version goes through
// flag parsing as it always did.
func TestSubcommandLeavesFlagsAndEmptyArgsAlone(t *testing.T) {
	for _, args := range [][]string{
		nil,
		{},
		{"-version"},
		{"-listen", "127.0.0.1"},
	} {
		if _, handled := subcommand(args); handled {
			t.Fatalf("subcommand(%q) claimed the argument; the panel would never start", args)
		}
	}
}

// The maintenance words keep being claimed, with their exit code passed
// through. doctor and token are called with arguments that make them fail
// fast and without touching the system, so the test only checks the claim.
func TestSubcommandClaimsTheMaintenanceWords(t *testing.T) {
	for _, word := range []string{"token", "pair", "doctor"} {
		var handled bool
		captureBoth(t, func() {
			_, handled = subcommand([]string{word, "--no-such-flag"})
		})
		if !handled {
			t.Fatalf("subcommand(%q) was not claimed: it would start the panel", word)
		}
	}
}

// verify-release is claimed, and fails closed: a wrong argument count and an
// asset with no signed digest beside it are both a non-zero exit, which is
// what keeps the heal script from installing it (#1478).
func TestSubcommandVerifyReleaseFailsClosed(t *testing.T) {
	unsigned := t.TempDir() + "/netgrip.apk"
	if err := os.WriteFile(unsigned, []byte("package"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		args []string
		want int
	}{
		{[]string{"verify-release"}, 2},
		{[]string{"verify-release", "a", "b"}, 2},
		{[]string{"verify-release", unsigned}, 1},
	} {
		var code int
		var handled bool
		captureBoth(t, func() { code, handled = subcommand(tc.args) })
		if !handled {
			t.Fatalf("subcommand(%q) was not claimed", tc.args)
		}
		if code != tc.want {
			t.Fatalf("subcommand(%q) exit %d, want %d", tc.args, code, tc.want)
		}
	}
}

// A word that is not a command must never reach the server (#1521).
func TestSubcommandRefusesUnknownWords(t *testing.T) {
	for word, want := range map[string]int{"help": 0, "foo": 2, "fleet": 2, "": 2} {
		var code int
		var handled bool
		captureBoth(t, func() { code, handled = subcommand([]string{word}) })
		if !handled || code != want {
			t.Errorf("subcommand(%q) = %d, %v, want %d and handled", word, code, handled, want)
		}
	}
}

// unlock and resume list every item and fail when one of them did (#1684).
func TestSubcommandUnlockAndResume(t *testing.T) {
	oldSuspend, oldResume := suspendRestrictions, resumeRestrictions
	t.Cleanup(func() { suspendRestrictions, resumeRestrictions = oldSuspend, oldResume })
	ran := ""
	var items []modules.RestrictionItem
	suspendRestrictions = func() []modules.RestrictionItem { ran += "suspend "; return items }
	resumeRestrictions = func() []modules.RestrictionItem { ran += "resume "; return items }

	for _, tc := range []struct {
		args   []string
		status string
		want   int
		ran    string
	}{
		{[]string{"unlock"}, "lifted", 0, "suspend "},
		{[]string{"unlock"}, "kept", 0, "suspend "},
		{[]string{"unlock"}, "failed", 1, "suspend "},
		{[]string{"resume"}, "restored", 0, "resume "},
		{[]string{"resume"}, "failed", 1, "resume "},
		{[]string{"unlock", "now"}, "lifted", 2, ""},
	} {
		ran = ""
		items = []modules.RestrictionItem{{Kind: "quota", Target: "the table", Status: tc.status, Detail: "why"}}
		var code int
		var handled bool
		out := captureStdout(t, func() { code, handled = subcommand(tc.args) })
		if !handled || code != tc.want || ran != tc.ran {
			t.Errorf("%q with a %s item: exit %d, handled %v, ran %q", tc.args, tc.status, code, handled, ran)
		}
		if tc.ran != "" && !strings.Contains(out, "the table: why") {
			t.Errorf("%q did not list the item: %q", tc.args, out)
		}
	}
}
