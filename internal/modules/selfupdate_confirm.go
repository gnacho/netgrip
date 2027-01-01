package modules

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"sync"
)

// A self-update reports success before it restarts the service, because the
// process that would report it is the one being replaced (#1046). So a
// binary that installs cleanly and then fails to start was recorded as
// applied, and the panel and NetPulse both showed a version that is not
// running (#1274).
//
// The fix for that lie is a marker written before the restart and cleared
// by whatever starts next:
//
//   - the expected version starts: the marker is removed and the update is
//     confirmed,
//   - something else starts (the old binary, a manual rollback, an apk
//     install that did not take): the marker becomes an unconfirmed record
//     the panel can show, with the command that gets the router back.
//
// This cannot rescue a panel that never starts at all. That needs a checker
// that outlives the restart, which is the second half of #1274 and is built
// on top of this record.
var (
	pendingUpdatePath     = "/etc/netgrip/update-pending.json"
	unconfirmedUpdatePath = "/etc/netgrip/update-unconfirmed.json"
)

// PendingUpdate is written before the restart and read by the next start.
type PendingUpdate struct {
	// From is the version that was running when the update was applied.
	From string `json:"from"`
	// To is the version the update installed and the next start must
	// report.
	To string `json:"to"`
	// Rescue is where the copy of the previous binary was left, so the
	// recovery command can name a path that exists.
	Rescue string `json:"rescue,omitempty"`
	// Binary is the path that was replaced.
	Binary string `json:"binary,omitempty"`
	At     int64  `json:"at"`
}

// UnconfirmedUpdate is what the panel shows when the version that came back
// is not the one that was installed.
type UnconfirmedUpdate struct {
	Expected string `json:"expected"`
	Running  string `json:"running"`
	// Recover is the exact command that puts the previous binary back,
	// empty when there is no rescue copy left to name.
	Recover string `json:"recover,omitempty"`
	At      int64  `json:"at"`
}

var unconfirmedMu sync.Mutex

// markUpdatePending records what the next start has to confirm. It is one
// write per update, not a periodic one, and it lives on the overlay on
// purpose: the point is that the record survives the restart, and a reboot
// too, which is exactly when somebody comes looking for why the panel is on
// the old version.
func markUpdatePending(p PendingUpdate) {
	if err := writeJSONFile(pendingUpdatePath, p); err != nil {
		// Not fatal: an update that cannot write the marker still
		// installs. It just cannot be confirmed afterwards, so say so
		// rather than failing the update over bookkeeping.
		log.Printf("netgrip: self-update: cannot record the pending confirmation: %v", err)
	}
}

// ConfirmSelfUpdate runs once the panel's port is open, before the panel
// serves its first request. It is the only place that turns "installed"
// into "running". Not earlier: a version that starts and then cannot open
// the port would confirm itself and call the watchdog off, and the router
// would be left without a panel (#1888).
func ConfirmSelfUpdate(currentVersion string) {
	// Whatever came back and is listening, the watchdog's decision window
	// is over: it only spans the post-restart gap, and a stale armed marker
	// must not survive for a later run to consume.
	clearRollbackArmed()

	data, err := os.ReadFile(pendingUpdatePath)
	if err != nil {
		// No update is waiting for confirmation, which is the normal
		// start.
		return
	}
	var p PendingUpdate
	if err := json.Unmarshal(data, &p); err != nil {
		// A truncated marker says nothing useful and would otherwise sit
		// there forever.
		log.Printf("netgrip: self-update: unreadable pending marker, removing it: %v", err)
		_ = os.Remove(pendingUpdatePath)
		return
	}
	_ = os.Remove(pendingUpdatePath)

	if versionsMatch(currentVersion, p.To) {
		unconfirmedMu.Lock()
		_ = os.Remove(unconfirmedUpdatePath)
		unconfirmedMu.Unlock()
		log.Printf("netgrip: self-update to %s confirmed: it is the version now running", p.To)
		return
	}

	// The update installed and something else came back. Before this, the
	// panel kept saying the update had been applied.
	rec := UnconfirmedUpdate{
		Expected: p.To,
		Running:  currentVersion,
		Recover:  recoverCommand(p),
		At:       p.At,
	}
	unconfirmedMu.Lock()
	err = writeJSONFile(unconfirmedUpdatePath, rec)
	unconfirmedMu.Unlock()
	if err != nil {
		log.Printf("netgrip: self-update: cannot record the unconfirmed update: %v", err)
	}
	if rec.Recover != "" {
		log.Printf("netgrip: self-update to %s did not take: %s is running. To go back: %s",
			p.To, currentVersion, rec.Recover)
	} else {
		log.Printf("netgrip: self-update to %s did not take: %s is running", p.To, currentVersion)
	}
}

// GetUnconfirmedUpdate returns the last update that did not come back as
// the version it installed, or nil. The panel reads it to stop claiming a
// version it is not running.
func GetUnconfirmedUpdate() *UnconfirmedUpdate {
	unconfirmedMu.Lock()
	defer unconfirmedMu.Unlock()
	data, err := os.ReadFile(unconfirmedUpdatePath)
	if err != nil {
		return nil
	}
	var rec UnconfirmedUpdate
	if err := json.Unmarshal(data, &rec); err != nil {
		return nil
	}
	return &rec
}

// ClearUnconfirmedUpdate removes the record, so a later update that does
// come back clean leaves no stale warning behind.
func ClearUnconfirmedUpdate() {
	unconfirmedMu.Lock()
	defer unconfirmedMu.Unlock()
	_ = os.Remove(unconfirmedUpdatePath)
}

// recoverCommand names a path that exists. The rescue copy lives on tmpfs,
// so it is gone after a reboot: promising a file that is not there would be
// worse than saying nothing, and the panel already offers an install of a
// chosen release for that case.
func recoverCommand(p PendingUpdate) string {
	if p.Rescue == "" || p.Binary == "" {
		return ""
	}
	if _, err := os.Stat(p.Rescue); err != nil {
		return ""
	}
	return "cp " + p.Rescue + " " + p.Binary + " && /etc/init.d/netgrip restart"
}

// versionsMatch compares what the panel reports against the release tag,
// which carries a leading v in the tag and not in the build string.
func versionsMatch(running, target string) bool {
	return normalizeVer(running) == normalizeVer(target) && normalizeVer(running) != ""
}

// writeJSONFile writes through a temporary file and renames, so a cut
// cannot leave half a marker that the next start has to guess about.
func writeJSONFile(path string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".update-*.json")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer func() { _ = os.Remove(name) }()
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
	return os.Rename(name, path)
}
