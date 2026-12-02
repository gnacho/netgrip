package modules

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func writeBackup(t *testing.T, dir, name string, mod time.Time) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(name), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, mod, mod); err != nil {
		t.Fatal(err)
	}
	return path
}

// A deploy leaves one of these behind; eight of them filled an overlay. Only
// the newest stays: a binary is replaceable, and A/B is all a rollback needs.
func TestPruneSelfUpdateBackupsKeepsTheNewest(t *testing.T) {
	dir := t.TempDir()
	base := time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)
	names := []string{
		"netgrip-pre-0870.gz",
		"netgrip-pre-936.gz",
		"netgrip-pre-955.gz",
		"netgrip-pre-960.gz",
		"netgrip-pre-967.gz",
	}
	var paths []string
	for i, name := range names {
		paths = append(paths, writeBackup(t, dir, name, base.Add(time.Duration(i)*time.Minute)))
	}
	// Not ours: same folder, similar name.
	other := writeBackup(t, dir, "netgrip-pre-notes.txt", base)

	oldDir, oldKeep := selfUpdateBackupDir, selfUpdateBackupKeep
	selfUpdateBackupDir, selfUpdateBackupKeep = dir, 1
	t.Cleanup(func() { selfUpdateBackupDir, selfUpdateBackupKeep = oldDir, oldKeep })

	PruneSelfUpdateBackups()

	for _, gone := range paths[:4] {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Fatalf("%s should have been pruned", filepath.Base(gone))
		}
	}
	for _, kept := range paths[4:] {
		if _, err := os.Stat(kept); err != nil {
			t.Fatalf("%s should have been kept: %v", filepath.Base(kept), err)
		}
	}
	if _, err := os.Stat(other); err != nil {
		t.Fatal("a file that is not a backup was removed")
	}
}

// Nothing to do must stay quiet and touch nothing.
func TestPruneSelfUpdateBackupsLeavesFewerAlone(t *testing.T) {
	dir := t.TempDir()
	path := writeBackup(t, dir, "netgrip-pre-987.gz", time.Now())
	selfUpdateBackupDir = dir
	t.Cleanup(func() { selfUpdateBackupDir = "/root" })

	PruneSelfUpdateBackups()

	if _, err := os.Stat(path); err != nil {
		t.Fatal("the only backup was removed")
	}
}
