package modules

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// writeManagedBackup creates path+".bak-"+version with the requested mtime.
func writeManagedBackup(t *testing.T, path, version string, mod time.Time) string {
	t.Helper()
	backup := path + ".bak-" + version
	if err := os.WriteFile(backup, []byte(version), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(backup, mod, mod); err != nil {
		t.Fatal(err)
	}
	return backup
}

func remainingBackups(t *testing.T, path string) map[string]bool {
	t.Helper()
	matches, err := filepath.Glob(path + ".bak-*")
	if err != nil {
		t.Fatal(err)
	}
	got := make(map[string]bool, len(matches))
	for _, match := range matches {
		got[filepath.Base(match)] = true
	}
	return got
}

// TestPruneManagedBackupsKeepsNewest: the cap applies per managed file and
// mtime decides, because version strings from previews do not sort.
func TestPruneManagedBackupsKeepsNewest(t *testing.T) {
	path := filepath.Join(t.TempDir(), "netgrip")
	base := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	versions := []string{"0.79.0", "0.80.1", "0.82.99-preview772775", "0.84.0", "0.85.99-preview941"}
	for i, version := range versions {
		writeManagedBackup(t, path, version, base.Add(time.Duration(i)*time.Minute))
	}

	pruneManagedBackups(path, managedBackupKeep)

	got := remainingBackups(t, path)
	if len(got) != managedBackupKeep {
		t.Fatalf("backups = %d, want %d: %v", len(got), managedBackupKeep, got)
	}
	for _, version := range versions[:2] {
		if got["netgrip.bak-"+version] {
			t.Errorf("old backup %s survived the prune", version)
		}
	}
	for _, version := range versions[2:] {
		if !got["netgrip.bak-"+version] {
			t.Errorf("new backup %s was removed", version)
		}
	}
}

// TestEnsureManagedScriptPrunesExistingBackups: a device that already has
// more backups than the cap gets collected on startup even when the script
// itself is current (the early return must not skip the prune).
func TestEnsureManagedScriptPrunesExistingBackups(t *testing.T) {
	path := filepath.Join(t.TempDir(), "netgrip-init")
	desired := []byte("#!/bin/sh\n# " + initMarker + "\n")
	if err := os.WriteFile(path, desired, 0755); err != nil {
		t.Fatal(err)
	}
	base := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	for i, version := range []string{"0.80.0", "0.81.0", "0.82.0", "0.83.0"} {
		writeManagedBackup(t, path, version, base.Add(time.Duration(i)*time.Minute))
	}

	ensureManagedScript(managedScript{
		path:    path,
		desired: desired,
		marker:  initMarker,
	}, "startup", "v0.85.0")

	if got := len(remainingBackups(t, path)); got != managedBackupKeep {
		t.Fatalf("backups = %d, want %d", got, managedBackupKeep)
	}
}
