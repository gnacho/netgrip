package modules

import (
	"log"
	"time"
)

// snapshotInterval is how often the panel takes a configuration snapshot on
// its own. PruneSnapshots keeps the newest three, so the history stays
// bounded at three days of daily copies.
const snapshotInterval = 24 * time.Hour

// StartSnapshotScheduler takes a snapshot at startup when the newest one is
// older than snapshotInterval, then checks hourly. Until now copies were only
// created by the wizard, the multi-WAN change and the NetPulse event, so a
// router that was never reconfigured kept a stale (or no) copy. The same tick
// keeps the OpenVPN CRL from expiring.
func StartSnapshotScheduler() {
	go func() {
		hourlyMaintenance(time.Now())
		ticker := time.NewTicker(time.Hour)
		defer ticker.Stop()
		for now := range ticker.C {
			hourlyMaintenance(now)
		}
	}()
}

func hourlyMaintenance(now time.Time) {
	if ensureSnapshot(now) {
		log.Printf("netgrip: automatic config snapshot created")
	}
	refreshOVPNCRL()
}

// ensureSnapshot creates a snapshot when there is none or the newest is old
// enough. Returns true only when a new copy was written.
func ensureSnapshot(now time.Time) bool {
	snaps := ListSnapshots()
	if len(snaps) > 0 {
		last := time.Unix(snaps[0].Timestamp, 0)
		if !shouldSnapshot(last, now, snapshotInterval) {
			return false
		}
	}
	if _, err := CreateSnapshot(); err != nil {
		log.Printf("netgrip: automatic snapshot: %v", err)
		return false
	}
	return true
}

// shouldSnapshot is the whole decision, pure for the tests.
func shouldSnapshot(last, now time.Time, interval time.Duration) bool {
	if interval <= 0 {
		return false
	}
	return now.Sub(last) >= interval
}
