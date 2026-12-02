package modules

import (
	"log"
	"os"
	"path/filepath"
	"sort"
)

// Pre-update binary backups (#977). They are not written by the panel: the
// deploy procedure creates a gzipped copy of the running binary in /root
// (`zcat /root/netgrip-pre-<id>.gz > /usr/sbin/netgrip` is the documented
// rollback), and every deploy leaves another one behind. On a 57 MB overlay,
// eight of them held 41 MB, 73 % of the writable space.
//
// A deploy always restarts the panel, so pruning at startup bounds them
// without needing the deploy side to remember. Editing the files is safe: the
// panel never reads them, and the newest one is the rollback the deploy
// documented. Only the last useful one stays: a binary can be fetched again,
// a configuration cannot.

// selfUpdateBackupDir and selfUpdateBackupKeep are variables so tests can
// point them at a temp dir.
var (
	selfUpdateBackupDir = "/root"
	// One: the binary is replaceable and A/B is all a rollback needs. The
	// configuration is what deserves copies, and it has its own snapshots.
	selfUpdateBackupKeep = 1
)

// PruneSelfUpdateBackups keeps the newest selfUpdateBackupKeep pre-update
// binaries and removes the rest.
func PruneSelfUpdateBackups() {
	pruneSelfUpdateBackups(selfUpdateBackupDir, selfUpdateBackupKeep)
}

func pruneSelfUpdateBackups(dir string, keep int) {
	if keep < 0 {
		return
	}
	matches, err := filepath.Glob(filepath.Join(dir, "netgrip-pre-*.gz"))
	if err != nil || len(matches) <= keep {
		return
	}
	type backup struct {
		path string
		mod  int64
	}
	backups := make([]backup, 0, len(matches))
	for _, match := range matches {
		info, err := os.Stat(match)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		backups = append(backups, backup{path: match, mod: info.ModTime().Unix()})
	}
	if len(backups) <= keep {
		return
	}
	sort.Slice(backups, func(i, j int) bool { return backups[i].mod > backups[j].mod })
	for _, old := range backups[keep:] {
		if err := os.Remove(old.path); err != nil {
			log.Printf("netgrip: prune pre-update backup %s: %v", old.path, err)
			continue
		}
		log.Printf("netgrip: pruned pre-update backup %s (keeping the newest %d)", filepath.Base(old.path), keep)
	}
}
