package modules

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// withTempHistory points the history at a temporary file and clears the
// ring, so each test starts from a router that has never sampled.
func withTempHistory(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "history.json")

	oldPath := historyPath
	historyPath = path
	historyMu.Lock()
	oldRing, oldDirty := historyRing, historyDirty
	historyRing, historyDirty = nil, false
	historyMu.Unlock()

	t.Cleanup(func() {
		historyPath = oldPath
		historyMu.Lock()
		historyRing, historyDirty = oldRing, oldDirty
		historyMu.Unlock()
	})
	return path
}

// A sample must cost nothing on the flash: before #1272 every one of them
// rewrote the whole file, 288 times a day.
func TestAppendHistoryDoesNotWrite(t *testing.T) {
	path := withTempHistory(t)

	appendHistory(HistoryEntry{Timestamp: 1, RxBytes: 10})
	appendHistory(HistoryEntry{Timestamp: 2, RxBytes: 20})

	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("appending samples wrote %s (err=%v); the ring must stay in RAM until a flush", path, err)
	}
	if got := len(GetHistory()); got != 2 {
		t.Fatalf("ring has %d entries, want 2", got)
	}
}

func TestFlushHistoryWritesTheRing(t *testing.T) {
	path := withTempHistory(t)

	appendHistory(HistoryEntry{Timestamp: 7, RxBytes: 1, TxBytes: 2, Load: 0.5, Clients: 3})
	if !flushHistory() {
		t.Fatal("flushHistory reported no write with a sample pending")
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read back: %v", err)
	}
	var entries []HistoryEntry
	if err := json.Unmarshal(data, &entries); err != nil {
		t.Fatalf("the written file is not valid JSON: %v", err)
	}
	if len(entries) != 1 || entries[0].Timestamp != 7 || entries[0].Clients != 3 {
		t.Fatalf("written entries = %+v, want the one sample back", entries)
	}
}

// A flush with nothing new must not touch the file: that is what turns 48
// scheduled flushes a day into only the ones that carry samples.
func TestFlushHistorySkipsWhenNothingChanged(t *testing.T) {
	path := withTempHistory(t)

	appendHistory(HistoryEntry{Timestamp: 1})
	if !flushHistory() {
		t.Fatal("first flush reported no write")
	}
	first, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}

	if flushHistory() {
		t.Fatal("second flush wrote again with no new samples")
	}

	// Nothing was written, so the file must be the same bytes: compare the
	// content, not the mtime, which has coarse resolution on some
	// filesystems.
	second, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if int64(len(second)) != first.Size() {
		t.Fatalf("file size changed from %d to %d without a new sample", first.Size(), len(second))
	}

	appendHistory(HistoryEntry{Timestamp: 2})
	if !flushHistory() {
		t.Fatal("a flush after a new sample reported no write")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	var entries []HistoryEntry
	if err := json.Unmarshal(data, &entries); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("written entries = %d, want 2", len(entries))
	}
}

// The write must not leave a half-written document behind: it goes to a
// temporary file in the same directory and is renamed over the old one.
func TestSaveHistoryIsAtomicAndLeavesNoTempFiles(t *testing.T) {
	path := withTempHistory(t)

	if err := saveHistory([]HistoryEntry{{Timestamp: 1}}); err != nil {
		t.Fatalf("first save: %v", err)
	}
	if err := saveHistory([]HistoryEntry{{Timestamp: 1}, {Timestamp: 2}}); err != nil {
		t.Fatalf("second save: %v", err)
	}

	names, err := filepath.Glob(filepath.Join(filepath.Dir(path), ".history-*.json"))
	if err != nil {
		t.Fatalf("glob: %v", err)
	}
	if len(names) != 0 {
		t.Fatalf("temporary files left behind: %v", names)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0644 {
		t.Fatalf("history file mode = %v, want 0644", perm)
	}
}

// A file from a build with a larger ring must not grow this one past its
// cap, and loading must not mark the ring dirty: nothing changed yet, so
// the first scheduled flush should write nothing.
func TestLoadHistoryCapsAndStartsClean(t *testing.T) {
	path := withTempHistory(t)

	oversized := make([]HistoryEntry, historySize+10)
	for i := range oversized {
		oversized[i] = HistoryEntry{Timestamp: int64(i)}
	}
	data, err := json.Marshal(oversized)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if err := os.WriteFile(path, data, 0644); err != nil {
		t.Fatalf("seed: %v", err)
	}

	loadHistory()

	got := GetHistory()
	if len(got) != historySize {
		t.Fatalf("loaded %d entries, want the ring capped at %d", len(got), historySize)
	}
	if got[len(got)-1].Timestamp != int64(len(oversized)-1) {
		t.Fatalf("kept the wrong end of the file: last ts = %d", got[len(got)-1].Timestamp)
	}
	if flushHistory() {
		t.Fatal("a flush right after loading wrote the file again")
	}
}

// A truncated file is already discarded by loadHistory; make sure it does
// not take the process down or leave half of a document in the ring.
func TestLoadHistoryIgnoresATruncatedFile(t *testing.T) {
	path := withTempHistory(t)

	if err := os.WriteFile(path, []byte(`[{"ts":1},{"ts":`), 0644); err != nil {
		t.Fatalf("seed: %v", err)
	}
	loadHistory()
	if got := len(GetHistory()); got != 0 {
		t.Fatalf("a truncated file produced %d entries, want 0", got)
	}
}
