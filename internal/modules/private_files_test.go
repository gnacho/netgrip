package modules

import (
	"os"
	"path/filepath"
	"testing"
)

func fileMode(t *testing.T, path string) os.FileMode {
	t.Helper()
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return st.Mode().Perm()
}

func TestSnapshotsAreOnlyForTheOwner(t *testing.T) {
	setForTest(t, &snapshotDir, t.TempDir())
	// The directory as older versions left it.
	if err := os.Chmod(snapshotDir, 0o755); err != nil {
		t.Fatal(err)
	}
	fakeUCIExport(t, map[string]string{"wireless": "package wireless\n"})
	snap, err := CreateSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(snapshotDir, snap.ID)
	if got := fileMode(t, snapshotDir); got != 0o700 {
		t.Errorf("snapshot directory mode = %o", got)
	}
	if got := fileMode(t, dir); got != 0o700 {
		t.Errorf("snapshot mode = %o", got)
	}
	if got := fileMode(t, filepath.Join(dir, "wireless.uci")); got != 0o600 {
		t.Errorf("config mode = %o", got)
	}
}

// A save replaces the file instead of writing over it: whatever mode it had,
// the new one is private, and a save cut short leaves the old one whole.
func TestSettingsWithSecretsAreReplacedPrivately(t *testing.T) {
	for name, tc := range map[string]struct {
		path *string
		save func(path string) error
	}{
		"email":    {&emailConfigPath, func(string) error { return SaveEmailConfig(EmailConfig{Host: "mail.example"}) }},
		"telegram": {&telegramConfigPath, func(string) error { return SaveTelegramConfig(TelegramConfig{}) }},
		"ntfy":     {&ntfyConfigPath, func(string) error { return SaveNtfyConfig(NtfyConfig{}) }},
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "settings")
			setForTest(t, tc.path, path)
			if err := os.WriteFile(path, []byte("{}"), 0o644); err != nil {
				t.Fatal(err)
			}
			before, _ := os.Stat(path)
			if err := tc.save(path); err != nil {
				t.Fatal(err)
			}
			after, _ := os.Stat(path)
			if os.SameFile(before, after) {
				t.Error("written over the old file")
			}
			if got := fileMode(t, path); got != 0o600 {
				t.Errorf("mode = %o", got)
			}
		})
	}
}
