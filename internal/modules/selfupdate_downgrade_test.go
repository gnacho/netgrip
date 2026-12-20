package modules

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

// TestAGenuineOldReleaseIsRefused is #1332. The signed message is the bare
// hex digest - no version, no asset, no architecture - so every digest ever
// signed stays valid forever. Anyone who can steer the download can serve an
// older release with its real signature and have it accepted, which is a
// downgrade to a build with a known bug and no forgery needed.
func TestAGenuineOldReleaseIsRefused(t *testing.T) {
	for _, tc := range []struct {
		name    string
		says    string
		running string
		refused bool
	}{
		{"an older release, properly signed", "0.80.0", "0.91.0", true},
		{"the version already running", "0.91.0", "0.91.0", true},
		{"one patch behind", "0.91.0", "0.91.1", true},
		{"a newer release", "0.92.0", "0.91.0", false},
		{"a newer major", "1.0.0", "0.91.0", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			old := askBinaryVersion
			askBinaryVersion = func(string) (string, error) { return tc.says, nil }
			t.Cleanup(func() { askBinaryVersion = old })

			err := refuseDowngrade("/tmp/whatever", tc.running)
			if tc.refused && err == nil {
				t.Fatalf("a download claiming %s was accepted over %s", tc.says, tc.running)
			}
			if !tc.refused && err != nil {
				t.Fatalf("a legitimate update was refused: %v", err)
			}
			if tc.refused && !strings.Contains(err.Error(), tc.says) {
				t.Fatalf("the refusal does not say what it got: %v", err)
			}
		})
	}
}

// The version has to come from the artifact, not from the release metadata:
// that part is exactly what an attacker steering the download controls. If
// the binary cannot be asked, the update stops rather than guessing.
func TestABinaryThatWillNotSayIsRefused(t *testing.T) {
	old := askBinaryVersion
	askBinaryVersion = func(string) (string, error) { return "", fmt.Errorf("exec format error") }
	t.Cleanup(func() { askBinaryVersion = old })

	err := refuseDowngrade("/tmp/whatever", "0.91.0")
	if err == nil {
		t.Fatal("a binary that could not be identified was accepted")
	}
	if !strings.Contains(err.Error(), "which version") {
		t.Fatalf("the refusal is not about the identification: %v", err)
	}
}

// A development build has no version to compare against; refusing every
// update on a dev binary would be a different bug.
func TestADevelopmentBuildIsNotJudged(t *testing.T) {
	called := false
	old := askBinaryVersion
	askBinaryVersion = func(string) (string, error) { called = true; return "0.1.0", nil }
	t.Cleanup(func() { askBinaryVersion = old })

	for _, running := range []string{"", "dev"} {
		if err := refuseDowngrade("/tmp/whatever", running); err != nil {
			t.Fatalf("a %q build was refused an update: %v", running, err)
		}
	}
	if called {
		t.Fatal("the binary was run for a build with nothing to compare against")
	}
}

// askBinaryVersion reads what the binary prints, which is a bare version. A
// binary printing anything else must not be parsed into a version that
// happens to compare favourably.
func TestTheVersionIsReadFromWhatTheBinaryPrints(t *testing.T) {
	// Covered through the real implementation with a stand-in executable, so
	// the parsing is exercised rather than described.
	dir := t.TempDir()
	path := dir + "/netgrip"
	writeFakeBinary(t, path, "0.92.0\n")
	got, err := askBinaryVersion(path)
	if err != nil {
		t.Fatalf("asking a working binary: %v", err)
	}
	if got != "0.92.0" {
		t.Fatalf("version = %q, want 0.92.0", got)
	}

	writeFakeBinary(t, path, "")
	if _, err := askBinaryVersion(path); err == nil {
		t.Fatal("a binary that printed nothing was accepted as identified")
	}
}

func writeFakeBinary(t *testing.T, path, prints string) {
	t.Helper()
	script := "#!/bin/sh\n"
	if prints != "" {
		script += "printf '%s' '" + prints + "'\n"
	}
	script += "exit 0\n"
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
}
