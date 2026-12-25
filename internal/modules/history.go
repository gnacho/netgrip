package modules

import (
	"context"
	"encoding/json"
	"log"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/gnacho/netgrip/internal/ubus"
)

const (
	historySize  = 288
	historyEvery = 5 * time.Minute

	// The ring lives in RAM and reaches the overlay every half hour. The
	// old code wrote the whole file on every sample, which is 288 full
	// rewrites a day of a file in /etc, the directory that survives a
	// sysupgrade, for a chart that only covers 24 hours (#1272). On NOR
	// flash that churn is the expensive kind. Half an hour is what an
	// unclean stop can cost, and a clean one costs nothing because the
	// signal handler flushes.
	historyFlushEvery = 30 * time.Minute
)

// historyPath is a var so tests can point it at a temporary directory.
var historyPath = "/etc/netgrip/history.json"

type HistoryEntry struct {
	Timestamp int64   `json:"ts"`
	RxBytes   int64   `json:"rx"`
	TxBytes   int64   `json:"tx"`
	Load      float64 `json:"load"`
	Clients   int     `json:"clients"`
}

var (
	historyMu    sync.Mutex
	historyRing  []HistoryEntry
	historyDirty bool
	historyOnce  sync.Once
)

func StartHistoryCollector() {
	historyOnce.Do(func() {
		loadHistory()
		loadHistoryCoarser()
		go collectLoop()
		go flushLoop()
	})
}

func collectLoop() {
	ticker := time.NewTicker(historyEvery)
	defer ticker.Stop()
	sample()
	for range ticker.C {
		sample()
	}
}

// historyFlushed closes once the write on the way out is done.
var historyFlushed = make(chan struct{})

// WaitHistoryFlushed holds the exit for that write, up to limit.
func WaitHistoryFlushed(limit time.Duration) {
	select {
	case <-historyFlushed:
	case <-time.After(limit):
	}
}

// flushLoop writes the ring on its own cadence, and once more when procd
// stops the panel. The agent watches the same two signals
// (netpulse_agent.go), and several notified contexts in one process is
// fine: the runtime delivers the signal to every subscriber.
func flushLoop() {
	defer close(historyFlushed)
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	ticker := time.NewTicker(historyFlushEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			flushHistory()
		case <-ctx.Done():
			// The process is going away: this is the only write that
			// decides whether a restart keeps the last samples.
			flushHistory()
			return
		}
	}
}

func sample() {
	counters := NetDevCounters()
	bridge := LANBridge()
	var rx, tx int64
	for _, c := range counters {
		if c.Name == bridge {
			rx = c.RxBytes
			tx = c.TxBytes
			break
		}
	}
	info, _ := ubus.DefaultBackend.SystemInfo()
	var load float64
	if info != nil && len(info.Load) > 0 {
		load = info.Load[0]
	}
	clients := len(ListClients(""))

	appendHistory(HistoryEntry{
		Timestamp: time.Now().Unix(),
		RxBytes:   rx,
		TxBytes:   tx,
		Load:      load,
		Clients:   clients,
	})
}

// appendHistory adds one sample to the fine ring and folds it into the
// coarse ones (#1283). It never touches the disk: the flush is on its own
// schedule, so a sample costs nothing but memory.
func appendHistory(entry HistoryEntry) {
	historyMu.Lock()
	historyRing = append(historyRing, entry)
	if len(historyRing) > historySize {
		historyRing = historyRing[len(historyRing)-historySize:]
	}
	historyDirty = true
	historyMu.Unlock()

	foldIntoCoarser(entry)
}

func GetHistory() []HistoryEntry {
	historyMu.Lock()
	defer historyMu.Unlock()
	out := make([]HistoryEntry, len(historyRing))
	copy(out, historyRing)
	return out
}

// flushHistory writes the ring when it changed since the last write, and
// reports whether it wrote. A router that is sampling nothing new (no
// samples yet, or a flush right after another one) does not touch the
// flash at all.
func flushHistory() bool {
	historyMu.Lock()
	if !historyDirty {
		historyMu.Unlock()
		return false
	}
	ringCopy := make([]HistoryEntry, len(historyRing))
	copy(ringCopy, historyRing)
	historyMu.Unlock()

	if err := saveHistory(ringCopy); err != nil {
		// Keep the dirty flag: the next flush tries again with the same
		// samples instead of dropping them because one write failed.
		log.Printf("netgrip: history: %v", err)
		return false
	}

	historyMu.Lock()
	historyDirty = false
	historyMu.Unlock()
	// Same cadence and same condition for the coarse rings: they only reach
	// the disk when their buckets changed, which is at most once per hour
	// and once per six hours.
	flushCoarser()
	return true
}

func loadHistory() {
	data, err := os.ReadFile(historyPath)
	if err != nil {
		return
	}
	var entries []HistoryEntry
	if err := json.Unmarshal(data, &entries); err != nil {
		return
	}
	if len(entries) > historySize {
		entries = entries[len(entries)-historySize:]
	}
	historyMu.Lock()
	historyRing = entries
	historyDirty = false
	historyMu.Unlock()
}

// saveHistory writes through a temporary file in the same directory and
// renames it over the old one, so a power cut leaves either the previous
// file or the new one. Writing straight over the live file could leave a
// truncated document, which loadHistory discards without a word, silently
// losing the whole history.
func saveHistory(entries []HistoryEntry) error {
	return saveHistoryTo(historyPath, entries)
}
