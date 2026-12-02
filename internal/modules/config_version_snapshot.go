package modules

import (
	"log"
	"os"
	"strings"
)

// Config snapshot per version (#998). The deploy procedure copies a binary and
// restarts the panel; the self-updater replaces it and restarts too. Neither
// path is the same code, so the one place a configuration copy can be tied to
// "this version" is boot.
//
// Two snapshots are kept (A/B), so the pair is "the config this version runs
// with" and "the config the previous one ran with", which is what a rollback
// needs. The binary needs nothing: it can be fetched again.

// snapshotVersionPath remembers which version the newest snapshot belongs to.
var snapshotVersionPath = "/etc/netgrip/snapshot-version"

// createSnapshotFn (snapshot_push.go) is CreateSnapshot, replaceable in
// tests: uci is not available on a dev machine.

// EnsureConfigSnapshotForVersion takes a snapshot when the running version
// changed since the last one, so every deploy, manual or self-updated, leaves
// a configuration copy behind.
func EnsureConfigSnapshotForVersion(version string) {
	if strings.TrimSpace(version) == "" {
		return
	}
	if last, err := os.ReadFile(snapshotVersionPath); err == nil {
		if strings.TrimSpace(string(last)) == version {
			return
		}
	}
	snap, err := createSnapshotFn()
	if err != nil {
		log.Printf("netgrip: config snapshot for %s: %v (continuing)", version, err)
		return
	}
	if err := os.WriteFile(snapshotVersionPath, []byte(version+"\n"), 0600); err != nil {
		log.Printf("netgrip: config snapshot marker: %v (continuing)", err)
		return
	}
	log.Printf("netgrip: config snapshot %s taken for version %s (%d configs)", snap.ID, version, snap.Configs)
}
