package modules

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// The snapshot is taken once per version, not once per boot: a panel that
// restarts for any reason must not churn the A/B pair.
func TestEnsureConfigSnapshotOncePerVersion(t *testing.T) {
	dir := t.TempDir()
	oldPath, oldCreate := snapshotVersionPath, createSnapshotFn
	snapshotVersionPath = filepath.Join(dir, "snapshot-version")
	calls := 0
	createSnapshotFn = func() (*ConfigSnapshot, error) {
		calls++
		return &ConfigSnapshot{ID: "20261202-140000", Configs: 9}, nil
	}
	t.Cleanup(func() { snapshotVersionPath, createSnapshotFn = oldPath, oldCreate })

	EnsureConfigSnapshotForVersion("0.87.0-abc")
	if calls != 1 {
		t.Fatalf("first boot created %d snapshots, want 1", calls)
	}
	EnsureConfigSnapshotForVersion("0.87.0-abc")
	if calls != 1 {
		t.Fatalf("a second boot of the same version created another: %d", calls)
	}
	EnsureConfigSnapshotForVersion("0.88.0-def")
	if calls != 2 {
		t.Fatalf("a new version did not create a snapshot: %d", calls)
	}
	if got, _ := os.ReadFile(snapshotVersionPath); string(got) != "0.88.0-def\n" {
		t.Fatalf("marker = %q", got)
	}
}

// A failing snapshot must not write the marker, so the next boot tries again.
func TestEnsureConfigSnapshotRetriesAfterFailure(t *testing.T) {
	dir := t.TempDir()
	oldPath, oldCreate := snapshotVersionPath, createSnapshotFn
	snapshotVersionPath = filepath.Join(dir, "snapshot-version")
	createSnapshotFn = func() (*ConfigSnapshot, error) { return nil, errors.New("no configs exported") }
	t.Cleanup(func() { snapshotVersionPath, createSnapshotFn = oldPath, oldCreate })

	EnsureConfigSnapshotForVersion("0.87.0-abc")

	if _, err := os.Stat(snapshotVersionPath); !os.IsNotExist(err) {
		t.Fatal("the marker was written after a failed snapshot")
	}
}
