package modules

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

// Per-change history, with undo (#1223).
//
// NetGrip already snapshots the config it is about to touch and keeps named
// snapshots the user can roll back to. What it did not keep is the chain:
// "what did the panel change half an hour ago, and can I put it back the way
// it was?". Named snapshots answer that only if someone remembered to take
// one, which nobody does before a change they were not expecting to regret.
//
// So every successful risky apply records one entry: when, which configs it
// wrote, and their content *before* it ran. That content is stored as a
// content-addressed blob, so ten changes over the same untouched config cost
// one blob, and the journal grows with distinct states rather than with the
// number of changes (and is capped anyway).
//
// Undo runs nothing itself: it hands back the old content and the caller
// applies it through the same confirm window as any other risky change,
// which is what makes pressing it safe.

const (
	changeJournalSize = 100
	changeJournalFile = "changes.json"
	changeBlobDir     = "blobs"
)

// Change is one recorded apply.
type Change struct {
	ID   string `json:"id"`
	Time int64  `json:"time"`
	// Configs are the UCI configs the change wrote, named the way the UI
	// names them ("wireless", "network", "firewall").
	Configs []string `json:"configs"`
	// Reloads are the services reloaded to apply it, needed to apply the
	// same thing again on undo.
	Reloads []string `json:"reloads"`
	// Blobs maps config -> content hash of the state before the change.
	Blobs map[string]string `json:"blobs"`
	// Undone marks an entry whose state was already put back, so the list
	// says so instead of offering the undo twice.
	Undone bool `json:"undone,omitempty"`
}

// ChangeJournal is what GET /api/changes returns.
type ChangeJournal struct {
	Changes []Change `json:"changes"`
	// Capped: the limit was reached and older entries were dropped.
	Capped bool `json:"capped"`
}

var (
	changeJournalMu     sync.Mutex
	changeEntries       []Change
	changeJournalLoaded bool
	changeSeq           uint64
)

// changesDir is the seam the tests swap. Production is /etc/netgrip, which
// survives sysupgrade: the journal is exactly what someone wants to consult
// after a reboot went wrong.
var changesDir = "/etc/netgrip"

// SetChangesDirForTest points the journal at a temp dir and drops the cache.
func SetChangesDirForTest(dir string) func() {
	changeJournalMu.Lock()
	old := changesDir
	changesDir = dir
	changeEntries = nil
	changeJournalLoaded = false
	changeJournalMu.Unlock()
	return func() {
		changeJournalMu.Lock()
		changesDir = old
		changeEntries = nil
		changeJournalLoaded = false
		changeJournalMu.Unlock()
	}
}

// loadChangesLocked reads the journal once. Called with the mutex held.
func loadChangesLocked() {
	if changeJournalLoaded {
		return
	}
	changeJournalLoaded = true
	changeEntries = []Change{}
	data, err := os.ReadFile(filepath.Join(changesDir, changeJournalFile))
	if err != nil {
		return
	}
	var stored []Change
	if err := json.Unmarshal(data, &stored); err != nil {
		// A corrupt journal must not take the panel down, and must not be
		// silently rewritten either: start empty, leave the file for the
		// owner to look at.
		return
	}
	changeEntries = stored
}

func saveChangesLocked() error {
	data, err := json.Marshal(changeEntries)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(changesDir, 0o755); err != nil {
		return err
	}
	tmp := filepath.Join(changesDir, changeJournalFile+".tmp")
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(changesDir, changeJournalFile))
}

func blobPath(hash string) string {
	return filepath.Join(changesDir, changeBlobDir, hash)
}

// StoreSnapshotBlob keeps a config snapshot under its hash and returns the
// hash, so a caller outside this package can refer to the content by a name
// that survives a restart. Content-addressed and idempotent: the journal and
// the confirm window store the same snapshot once.
func StoreSnapshotBlob(content string) (string, error) {
	return storeBlob(content)
}

// SnapshotBlobPath is where StoreSnapshotBlob put a snapshot. The revert
// watchdog of a pending apply is a detached shell script, so it needs the
// path rather than the content: it has to be able to put the configuration
// back when this process is no longer around to hand it over (#1325).
func SnapshotBlobPath(hash string) string {
	return blobPath(hash)
}

// BootID identifies the current boot, so a pending window found on disk can
// be told apart from one armed before a reboot.
func BootID() string {
	return readBootID()
}

// storeBlob writes content under its hash unless already present, and returns
// the hash. Deduplication is what lets a hundred entries live in flash.
func storeBlob(content string) (string, error) {
	sum := sha256.Sum256([]byte(content))
	hash := hex.EncodeToString(sum[:])
	path := blobPath(hash)
	if _, err := os.Stat(path); err == nil {
		return hash, nil
	}
	if err := os.MkdirAll(filepath.Join(changesDir, changeBlobDir), 0o755); err != nil {
		return "", err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(content), 0o600); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, path); err != nil {
		return "", err
	}
	return hash, nil
}

// nextChangeID is unique within a process and monotonic, so two changes in
// the same second (two toggles from the panel) do not collide.
func nextChangeID(now time.Time) string {
	changeSeq++
	return fmt.Sprintf("%x-%04x", now.UnixNano(), changeSeq&0xffff)
}

// RecordChange appends one entry for an apply that succeeded, storing the
// state it overwrote. A change with nothing to undo is not recorded: an entry
// that cannot be undone is noise in a list whose whole purpose is undo.
func RecordChange(snapshots map[string]string, reloads []string) Change {
	if len(snapshots) == 0 {
		return Change{}
	}
	changeJournalMu.Lock()
	defer changeJournalMu.Unlock()
	loadChangesLocked()

	blobs := map[string]string{}
	configs := make([]string, 0, len(snapshots))
	for config, content := range snapshots {
		hash, err := storeBlob(content)
		if err != nil {
			// Without the blob the entry could not be undone; skip it rather
			// than keep a promise the journal cannot keep.
			return Change{}
		}
		blobs[config] = hash
		configs = append(configs, config)
	}
	sort.Strings(configs)

	now := time.Now()
	entry := Change{
		ID:      nextChangeID(now),
		Time:    now.Unix(),
		Configs: configs,
		Reloads: append([]string{}, reloads...),
		Blobs:   blobs,
	}
	changeEntries = append(changeEntries, entry)

	var dropped []Change
	if len(changeEntries) > changeJournalSize {
		dropped = append(dropped, changeEntries[:len(changeEntries)-changeJournalSize]...)
		changeEntries = changeEntries[len(changeEntries)-changeJournalSize:]
	}
	if err := saveChangesLocked(); err != nil {
		return Change{}
	}
	collectGarbageLocked(dropped)
	return entry
}

// collectGarbageLocked deletes blobs no remaining entry references. Called
// with the mutex held, after trimming.
func collectGarbageLocked(dropped []Change) {
	if len(dropped) == 0 {
		return
	}
	live := map[string]bool{}
	for _, e := range changeEntries {
		for _, h := range e.Blobs {
			live[h] = true
		}
	}
	for _, e := range dropped {
		for _, h := range e.Blobs {
			if live[h] {
				continue
			}
			_ = os.Remove(blobPath(h))
		}
	}
}

// ListChanges returns the journal, newest first.
func ListChanges() ChangeJournal {
	changeJournalMu.Lock()
	defer changeJournalMu.Unlock()
	loadChangesLocked()
	out := make([]Change, len(changeEntries))
	for i, e := range changeEntries {
		out[len(changeEntries)-1-i] = e
	}
	return ChangeJournal{Changes: out, Capped: len(changeEntries) >= changeJournalSize}
}

var (
	errChangeNotFound      = errors.New("change not found")
	errChangeAlreadyUndone = errors.New("change already undone")
)

// PrepareUndo returns the state an entry overwrote plus the reloads that make
// it take effect. It changes nothing on the device: the caller applies it,
// through the same confirm window as any other risky change.
func PrepareUndo(id string) (map[string]string, []string, error) {
	changeJournalMu.Lock()
	loadChangesLocked()
	var found *Change
	for i := range changeEntries {
		if changeEntries[i].ID == id {
			copied := changeEntries[i]
			found = &copied
			break
		}
	}
	changeJournalMu.Unlock()

	if found == nil {
		return nil, nil, errChangeNotFound
	}
	if found.Undone {
		return nil, nil, errChangeAlreadyUndone
	}
	snapshots := map[string]string{}
	for config, hash := range found.Blobs {
		data, err := os.ReadFile(blobPath(hash))
		if err != nil {
			return nil, nil, fmt.Errorf("read blob for %s: %w", config, err)
		}
		snapshots[config] = string(data)
	}
	return snapshots, append([]string{}, found.Reloads...), nil
}

// MarkUndone flags an entry after its state was put back, so the list says so
// and does not offer it again.
func MarkUndone(id string) {
	changeJournalMu.Lock()
	defer changeJournalMu.Unlock()
	loadChangesLocked()
	for i := range changeEntries {
		if changeEntries[i].ID == id {
			changeEntries[i].Undone = true
			_ = saveChangesLocked()
			return
		}
	}
}
