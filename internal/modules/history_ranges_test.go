package modules

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// withTempCoarse points both coarse rings and the fine path at a temporary
// directory and clears every ring, so a test starts from a fresh router.
func withTempCoarse(t *testing.T) (hourPath, sixPath string) {
	t.Helper()
	dir := t.TempDir()
	hourPath = filepath.Join(dir, "history-hour.json")
	sixPath = filepath.Join(dir, "history-six.json")

	oldHour, oldSix, oldFine := historyHourPath, historySixPath, historyPath
	historyHourPath, historySixPath = hourPath, sixPath
	historyPath = filepath.Join(dir, "history.json")

	coarserMu.Lock()
	oldRings := coarserRings
	coarserRings = nil
	coarserMu.Unlock()

	historyMu.Lock()
	oldRing, oldDirty := historyRing, historyDirty
	historyRing, historyDirty = nil, false
	historyMu.Unlock()

	t.Cleanup(func() {
		historyHourPath, historySixPath, historyPath = oldHour, oldSix, oldFine
		coarserMu.Lock()
		coarserRings = oldRings
		coarserMu.Unlock()
		historyMu.Lock()
		historyRing, historyDirty = oldRing, oldDirty
		historyMu.Unlock()
	})
	return hourPath, sixPath
}

// One bucket per window, and within a window the last counters win: that is
// what makes the delta between buckets the average rate of the window.
func TestFoldKeepsOneBucketPerWindowWithTheLastCounters(t *testing.T) {
	withTempCoarse(t)

	base := int64(1700000000)
	// Three samples inside the same hour, one in the next.
	appendHistory(HistoryEntry{Timestamp: base + 60, RxBytes: 100, TxBytes: 10, Load: 0.5, Clients: 3})
	appendHistory(HistoryEntry{Timestamp: base + 120, RxBytes: 200, TxBytes: 20, Load: 0.9, Clients: 4})
	appendHistory(HistoryEntry{Timestamp: base + 180, RxBytes: 300, TxBytes: 30, Load: 0.7, Clients: 5})
	appendHistory(HistoryEntry{Timestamp: base + 3700, RxBytes: 400, TxBytes: 40, Load: 0.2, Clients: 2})

	hour := coarserEntries(0)
	if len(hour) != 2 {
		t.Fatalf("hour ring has %d buckets, want 2 (one per hour)", len(hour))
	}
	// The first bucket carries the LAST counters of that hour, not the sum.
	if hour[0].RxBytes != 300 || hour[0].TxBytes != 30 {
		t.Fatalf("first bucket = rx %d tx %d, want the last sample of the hour (300/30)", hour[0].RxBytes, hour[0].TxBytes)
	}
	if hour[0].Clients != 5 || hour[0].Load != 0.7 {
		t.Fatalf("first bucket keeps clients %d load %v, want the last ones (5, 0.7)", hour[0].Clients, hour[0].Load)
	}
	if hour[0].Timestamp%historyHourStep != 0 {
		t.Fatalf("bucket timestamp %d is not aligned to the hour step", hour[0].Timestamp)
	}
	if hour[1].RxBytes != 400 {
		t.Fatalf("second bucket rx = %d, want 400", hour[1].RxBytes)
	}
}

// A month ring folds six hours at a time.
func TestFoldBucketsTheSixHourRing(t *testing.T) {
	withTempCoarse(t)

	base := int64(1700000000)
	aligned := (base / historySixStep) * historySixStep
	appendHistory(HistoryEntry{Timestamp: aligned + 60, RxBytes: 10})
	appendHistory(HistoryEntry{Timestamp: aligned + 3600, RxBytes: 20})
	appendHistory(HistoryEntry{Timestamp: aligned + historySixStep + 60, RxBytes: 30})

	six := coarserEntries(1)
	if len(six) != 2 {
		t.Fatalf("six hour ring has %d buckets, want 2", len(six))
	}
	if six[0].RxBytes != 20 {
		t.Fatalf("first six hour bucket rx = %d, want 20 (the last of the window)", six[0].RxBytes)
	}
}

// Both rings are capped: an old sample cannot grow the file forever.
func TestCoarseRingsAreCapped(t *testing.T) {
	withTempCoarse(t)

	// Push one sample per hour, one more than the hour ring can hold.
	start := int64(1700000000)
	start = (start / historyHourStep) * historyHourStep
	for i := 0; i <= historyHourSize; i++ {
		appendHistory(HistoryEntry{Timestamp: start + int64(i)*historyHourStep, RxBytes: int64(i)})
	}
	hour := coarserEntries(0)
	if len(hour) != historyHourSize {
		t.Fatalf("hour ring has %d buckets, want the cap %d", len(hour), historyHourSize)
	}
	// The oldest fell out, so the first kept value is the second sample.
	if hour[0].RxBytes != 1 {
		t.Fatalf("first kept bucket rx = %d, want 1 (the oldest dropped)", hour[0].RxBytes)
	}
}

// A flush writes each coarse ring once it changed, and a second flush with
// nothing new leaves the files alone.
func TestFlushWritesCoarseRingsOnlyWhenTheyChanged(t *testing.T) {
	hourPath, sixPath := withTempCoarse(t)

	appendHistory(HistoryEntry{Timestamp: 1700000000, RxBytes: 5})
	if !flushHistory() {
		t.Fatal("flush reported no write with a new sample")
	}
	for _, p := range []string{hourPath, sixPath} {
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("%s was not written: %v", p, err)
		}
		var entries []HistoryEntry
		if err := json.Unmarshal(data, &entries); err != nil {
			t.Fatalf("%s is not valid JSON: %v", p, err)
		}
		if len(entries) != 1 {
			t.Fatalf("%s has %d entries, want 1", p, len(entries))
		}
	}

	before, err := os.Stat(hourPath)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if flushHistory() {
		t.Fatal("second flush wrote with no new samples")
	}
	after, err := os.Stat(hourPath)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if before.Size() != after.Size() {
		t.Fatalf("hour file size changed %d -> %d without new samples", before.Size(), after.Size())
	}
}

// Loading keeps the cap and starts clean, so a restart does not rewrite the
// files on its own.
func TestLoadCoarseRingsCapsAndStartsClean(t *testing.T) {
	hourPath, _ := withTempCoarse(t)

	oversized := make([]HistoryEntry, historyHourSize+5)
	for i := range oversized {
		oversized[i] = HistoryEntry{Timestamp: int64(i) * historyHourStep}
	}
	data, err := json.Marshal(oversized)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if err := os.WriteFile(hourPath, data, 0644); err != nil {
		t.Fatalf("seed: %v", err)
	}

	loadHistoryCoarser()
	hour := coarserEntries(0)
	if len(hour) != historyHourSize {
		t.Fatalf("loaded %d buckets, want the cap %d", len(hour), historyHourSize)
	}
	if hour[len(hour)-1].Timestamp != int64(len(oversized)-1)*historyHourStep {
		t.Fatalf("kept the wrong end of the file")
	}

	coarserMu.Lock()
	dirty := coarserRings[0].dirty
	coarserMu.Unlock()
	if dirty {
		t.Fatal("a ring loaded from disk starts dirty: the next flush would rewrite it")
	}
}

// The window answers come from the ring that fits, and 1h is recortado on
// the server so the client does not need to know the ring size.
func TestGetHistoryWindowPicksTheRing(t *testing.T) {
	withTempCoarse(t)

	base := int64(1700000000)
	appendHistory(HistoryEntry{Timestamp: base, RxBytes: 1})
	appendHistory(HistoryEntry{Timestamp: base + 300, RxBytes: 2})
	appendHistory(HistoryEntry{Timestamp: base + 7200, RxBytes: 3})

	if got := GetHistoryWindow(""); got.Name != "24h" || got.StepSeconds != 300 || len(got.Entries) != 3 {
		t.Fatalf("default window = %+v, want 24h/300s with every sample", got)
	}
	if got := GetHistoryWindow("1h"); got.Name != "1h" || len(got.Entries) != 1 {
		t.Fatalf("1h window = %+v, want only the samples of the last hour", got)
	}
	if got := GetHistoryWindow("7d"); got.Name != "7d" || got.StepSeconds != historyHourStep {
		t.Fatalf("7d window = %+v, want the hour ring", got)
	}
	if got := GetHistoryWindow("30d"); got.Name != "30d" || got.StepSeconds != historySixStep {
		t.Fatalf("30d window = %+v, want the six hour ring", got)
	}
	// An unknown window must not invent a ring: it answers the default.
	if got := GetHistoryWindow("90d"); got.Name != "24h" {
		t.Fatalf("unknown window = %q, want the 24h default", got.Name)
	}
}
