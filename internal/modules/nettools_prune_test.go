package modules

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// useTempSnapshotDir points snapshotDir at a t.TempDir() and restores it on
// cleanup.
func useTempSnapshotDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	old := snapshotDir
	snapshotDir = dir
	t.Cleanup(func() { snapshotDir = old })
	return dir
}

// writeSnapshot creates one snapshot directory with a single file and gives
// it the requested mtime.
func writeSnapshot(t *testing.T, dir, id string, mod time.Time) {
	t.Helper()
	path := filepath.Join(dir, id)
	if err := os.MkdirAll(path, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, "network.uci"), []byte(id), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, mod, mod); err != nil {
		t.Fatal(err)
	}
}

func snapshotIDs(t *testing.T, dir string) map[string]bool {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	ids := make(map[string]bool, len(entries))
	for _, e := range entries {
		ids[e.Name()] = true
	}
	return ids
}

// TestPruneSnapshotsKeepsNewest: with more copies than the cap, only the
// three newest stay.
func TestPruneSnapshotsKeepsNewest(t *testing.T) {
	dir := useTempSnapshotDir(t)
	base := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	ids := []string{
		"20261201-090000",
		"20261201-090001",
		"20261201-090002",
		"20261201-090003",
		"20261201-090004",
	}
	for i, id := range ids {
		writeSnapshot(t, dir, id, base.Add(time.Duration(i)*time.Minute))
	}

	pruneSnapshots(3)

	got := snapshotIDs(t, dir)
	for _, id := range ids[:2] {
		if got[id] {
			t.Errorf("old snapshot %s survived the prune", id)
		}
	}
	for _, id := range ids[2:] {
		if !got[id] {
			t.Errorf("new snapshot %s was removed", id)
		}
	}
}

// TestPruneSnapshotsKeepsAllUnderCap: nothing to collect, nothing removed.
func TestPruneSnapshotsKeepsAllUnderCap(t *testing.T) {
	dir := useTempSnapshotDir(t)
	base := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	writeSnapshot(t, dir, "20261201-090000", base)
	writeSnapshot(t, dir, "20261201-090001", base.Add(time.Minute))

	pruneSnapshots(3)

	if got := len(snapshotIDs(t, dir)); got != 2 {
		t.Fatalf("snapshots = %d, want 2", got)
	}
}

// TestPruneSnapshotsLeavesUnknownDirs: only valid snapshot ids are removed;
// an unrelated directory in the snapshot folder must survive even when it
// is older than every snapshot.
func TestPruneSnapshotsLeavesUnknownDirs(t *testing.T) {
	dir := useTempSnapshotDir(t)
	base := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	stranger := filepath.Join(dir, "not-a-snapshot")
	if err := os.MkdirAll(stranger, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(stranger, base, base); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 4; i++ {
		id := time.Date(2026, 12, 1, 10, i, 0, 0, time.UTC).Format("20060102-150405")
		writeSnapshot(t, dir, id, base.Add(time.Duration(i)*time.Minute))
	}

	pruneSnapshots(3)

	got := snapshotIDs(t, dir)
	if !got["not-a-snapshot"] {
		t.Error("unrelated directory was removed")
	}
	if len(got) != 4 {
		t.Errorf("entries = %d, want 4 (3 snapshots + unrelated dir)", len(got))
	}
}
