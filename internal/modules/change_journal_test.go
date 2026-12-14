package modules

import (
	"os"
	"path/filepath"
	"testing"
)

func journalFixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	restore := SetChangesDirForTest(dir)
	t.Cleanup(restore)
	return dir
}

func TestRecordChangeKeepsTheStateItOverwrote(t *testing.T) {
	journalFixture(t)

	before := map[string]string{
		"wireless": "config wifi-iface 'default_radio0'\n\toption ssid 'Casa'\n",
		"network":  "config interface 'lan'\n\toption ipaddr '192.168.1.1'\n",
	}
	entry := RecordChange(before, []string{"wireless", "network"})
	if entry.ID == "" {
		t.Fatal("no entry recorded")
	}
	if len(entry.Configs) != 2 || entry.Configs[0] != "network" || entry.Configs[1] != "wireless" {
		t.Errorf("configs = %v, want sorted [network wireless]", entry.Configs)
	}

	got, reloads, err := PrepareUndo(entry.ID)
	if err != nil {
		t.Fatalf("PrepareUndo: %v", err)
	}
	for config, want := range before {
		if got[config] != want {
			t.Errorf("%s = %q, want %q", config, got[config], want)
		}
	}
	if len(reloads) != 2 {
		t.Errorf("reloads = %v, want the two services back", reloads)
	}
}

func TestRecordChangeSkipsWhatCannotBeUndone(t *testing.T) {
	journalFixture(t)
	if entry := RecordChange(nil, []string{"network"}); entry.ID != "" {
		t.Errorf("recorded an entry with no snapshots: %+v", entry)
	}
	if j := ListChanges(); len(j.Changes) != 0 {
		t.Errorf("journal should be empty, got %+v", j.Changes)
	}
}

func TestRecordChangeDeduplicatesBlobs(t *testing.T) {
	dir := journalFixture(t)
	same := "config interface 'lan'\n\toption ipaddr '192.168.1.1'\n"

	first := RecordChange(map[string]string{"network": same}, []string{"network"})
	second := RecordChange(map[string]string{"network": same}, []string{"network"})
	if first.ID == "" || second.ID == "" || first.ID == second.ID {
		t.Fatalf("ids should differ: %q %q", first.ID, second.ID)
	}

	entries, err := os.ReadDir(filepath.Join(dir, changeBlobDir))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Errorf("blobs on disk = %d, want 1 (same content, one blob)", len(entries))
	}
}

func TestListChangesIsNewestFirst(t *testing.T) {
	journalFixture(t)
	RecordChange(map[string]string{"a": "one"}, []string{"network"})
	second := RecordChange(map[string]string{"a": "two"}, []string{"network"})

	j := ListChanges()
	if len(j.Changes) != 2 {
		t.Fatalf("got %d entries, want 2", len(j.Changes))
	}
	if j.Changes[0].ID != second.ID {
		t.Errorf("newest should be first, got %q want %q", j.Changes[0].ID, second.ID)
	}
}

func TestJournalSurvivesAReload(t *testing.T) {
	dir := journalFixture(t)
	entry := RecordChange(map[string]string{"wireless": "x"}, []string{"wireless"})

	// Simulate the process restarting: drop the in-memory copy, keep the dir.
	SetChangesDirForTest(dir)
	j := ListChanges()
	if len(j.Changes) != 1 || j.Changes[0].ID != entry.ID {
		t.Fatalf("journal not read back from disk: %+v", j.Changes)
	}
	if _, _, err := PrepareUndo(entry.ID); err != nil {
		t.Errorf("undo of a reloaded entry failed: %v", err)
	}
}

func TestUndoRefusesUnknownAndTwice(t *testing.T) {
	journalFixture(t)
	entry := RecordChange(map[string]string{"network": "x"}, []string{"network"})

	if _, _, err := PrepareUndo("nope"); err == nil {
		t.Error("unknown id should fail")
	}
	MarkUndone(entry.ID)
	if _, _, err := PrepareUndo(entry.ID); err == nil {
		t.Error("an entry already undone should refuse")
	}
	if j := ListChanges(); !j.Changes[0].Undone {
		t.Error("Undone flag did not stick")
	}
}

func TestJournalTrimsAndCollectsGarbage(t *testing.T) {
	dir := journalFixture(t)
	// Each entry has distinct content, so each has its own blob.
	for i := 0; i < changeJournalSize+5; i++ {
		RecordChange(map[string]string{"network": string(rune('a' + i%26))}, []string{"network"})
	}
	j := ListChanges()
	if len(j.Changes) != changeJournalSize {
		t.Fatalf("kept %d entries, want %d", len(j.Changes), changeJournalSize)
	}
	if !j.Capped {
		t.Error("Capped should be true once the limit is hit")
	}
	// Blobs stay deduplicated by content, so the count cannot exceed the
	// distinct contents ever written (26 distinct letters here).
	entries, err := os.ReadDir(filepath.Join(dir, changeBlobDir))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) > 26 {
		t.Errorf("blobs on disk = %d, more than the 26 distinct contents", len(entries))
	}
}

func TestCorruptJournalStartsEmptyWithoutOverwriting(t *testing.T) {
	dir := journalFixture(t)
	path := filepath.Join(dir, changeJournalFile)
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if j := ListChanges(); len(j.Changes) != 0 {
		t.Errorf("corrupt journal should read as empty, got %+v", j.Changes)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "{not json" {
		t.Errorf("the corrupt file was rewritten: %q", data)
	}
}
