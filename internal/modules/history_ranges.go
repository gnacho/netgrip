package modules

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"sync"
)

// Windows beyond a day need a coarser resolution, not more of the same
// points: a week at five minute resolution is 2016 samples and a month is
// 8640, which is neither what a router should keep in RAM nor what a chart
// can show (#1283).
//
// Two rings are folded from the fine one as samples arrive:
//
//   - one bucket per hour, 168 of them: a week;
//   - one bucket per six hours, 120 of them: a month.
//
// A bucket keeps the last counters seen in its window, so the delta between
// two buckets is still the average rate of that window, and the average
// load and the last client count of the window.
const (
	historyHourStep = int64(3600)
	historyHourSize = 168
	historySixStep  = int64(6 * 3600)
	historySixSize  = 120
)

// Paths are vars so tests can point them at a temporary directory.
var (
	historyHourPath = "/etc/netgrip/history-hour.json"
	historySixPath  = "/etc/netgrip/history-six.json"
)

// coarserRing is one coarse resolution with its own dirty flag, so a flush
// only writes the files that actually changed.
type coarserRing struct {
	path  *string
	step  int64
	max   int
	ring  []HistoryEntry
	dirty bool
}

var (
	coarserMu sync.Mutex
	// coarser rings, indexed by position: hour first, then six hours. Guarded
	// by coarserMu on their own, so a flush of one does not have to hold the
	// fine ring's lock while it encodes JSON.
	coarserRings []*coarserRing
)

func coarser() []*coarserRing {
	if coarserRings == nil {
		coarserRings = []*coarserRing{
			{path: &historyHourPath, step: historyHourStep, max: historyHourSize},
			{path: &historySixPath, step: historySixStep, max: historySixSize},
		}
	}
	return coarserRings
}

// foldIntoCoarser adds one fine sample to every coarser ring.
func foldIntoCoarser(entry HistoryEntry) {
	coarserMu.Lock()
	defer coarserMu.Unlock()
	for _, r := range coarser() {
		upsertBucket(r, entry)
	}
}

// upsertBucket keeps one point per window: the last counters seen inside it
// replace the previous ones, and a sample that opens a new window appends.
// Counters are cumulative, so the last value of the window is what makes the
// delta between buckets equal to that window's average rate.
func upsertBucket(r *coarserRing, entry HistoryEntry) {
	bucketTS := (entry.Timestamp / r.step) * r.step
	if n := len(r.ring); n > 0 && r.ring[n-1].Timestamp == bucketTS {
		r.ring[n-1] = HistoryEntry{
			Timestamp: bucketTS,
			RxBytes:   entry.RxBytes,
			TxBytes:   entry.TxBytes,
			Load:      entry.Load,
			Clients:   entry.Clients,
		}
		r.dirty = true
		return
	}
	r.ring = append(r.ring, HistoryEntry{
		Timestamp: bucketTS,
		RxBytes:   entry.RxBytes,
		TxBytes:   entry.TxBytes,
		Load:      entry.Load,
		Clients:   entry.Clients,
	})
	if len(r.ring) > r.max {
		r.ring = r.ring[len(r.ring)-r.max:]
	}
	r.dirty = true
}

// flushCoarser writes every coarse ring that changed since the last write,
// with the same temporary-file-and-rename as the fine ring. A failure keeps
// the dirty flag so the next flush retries instead of dropping the samples.
func flushCoarser() {
	coarserMu.Lock()
	defer coarserMu.Unlock()
	for _, r := range coarser() {
		if !r.dirty {
			continue
		}
		copyOut := make([]HistoryEntry, len(r.ring))
		copy(copyOut, r.ring)
		if err := saveHistoryTo(*r.path, copyOut); err != nil {
			log.Printf("netgrip: history: %v", err)
			continue
		}
		r.dirty = false
	}
}

// loadCoarser reads one coarse ring from disk, capping it to its size and
// starting clean: nothing changed yet, so the first flush writes nothing.
func loadCoarser(r *coarserRing) {
	data, err := os.ReadFile(*r.path)
	if err != nil {
		return
	}
	var entries []HistoryEntry
	if err := json.Unmarshal(data, &entries); err != nil {
		// A file from an older build, or a truncated one: start empty rather
		// than carry half a document.
		return
	}
	if len(entries) > r.max {
		entries = entries[len(entries)-r.max:]
	}
	r.ring = entries
	r.dirty = false
}

func loadHistoryCoarser() {
	coarserMu.Lock()
	defer coarserMu.Unlock()
	for _, r := range coarser() {
		loadCoarser(r)
	}
}

// HistoryWindow is one of the ranges the endpoint can answer. The zero value
// is the fine ring, which is the default the current client relies on.
type HistoryWindow struct {
	// Name as the client asked for it, normalized ("24h" when empty).
	Name string
	// StepSeconds is the distance between the samples answered, so the
	// client does not have to guess what resolution it got.
	StepSeconds int64
	Entries     []HistoryEntry
}

// GetHistoryWindow answers a window from the ring that fits it. 1h and 24h
// come from the fine ring (1h recortado aquí, para que el cliente no tenga
// que saber el tamaño del anillo); 7d and 30d from the coarse ones.
func GetHistoryWindow(window string) HistoryWindow {
	switch window {
	case "1h":
		entries := GetHistory()
		if n := len(entries); n > 0 {
			cutoff := entries[n-1].Timestamp - 3600
			kept := make([]HistoryEntry, 0, len(entries))
			for _, e := range entries {
				if e.Timestamp >= cutoff {
					kept = append(kept, e)
				}
			}
			entries = kept
		}
		return HistoryWindow{Name: "1h", StepSeconds: int64(historyEvery.Seconds()), Entries: entries}
	case "7d":
		return HistoryWindow{Name: "7d", StepSeconds: historyHourStep, Entries: coarserEntries(0)}
	case "30d":
		return HistoryWindow{Name: "30d", StepSeconds: historySixStep, Entries: coarserEntries(1)}
	default:
		return HistoryWindow{Name: "24h", StepSeconds: int64(historyEvery.Seconds()), Entries: GetHistory()}
	}
}

func coarserEntries(i int) []HistoryEntry {
	coarserMu.Lock()
	defer coarserMu.Unlock()
	rings := coarser()
	if i < 0 || i >= len(rings) {
		return nil
	}
	out := make([]HistoryEntry, len(rings[i].ring))
	copy(out, rings[i].ring)
	return out
}

// saveHistoryTo is saveHistory for a given path, so both the fine ring and
// the coarse ones share the atomic write.
func saveHistoryTo(path string, entries []HistoryEntry) error {
	data, err := json.Marshal(entries)
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".history-*.json")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0644); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}
