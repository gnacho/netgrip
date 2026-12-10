package modules

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gnacho/netgrip/internal/execx"
)

// Disk cleanup assistant (#1169). The Resources card and FlashDetailModal warn
// when the overlay is low but never say what fills it, so the warning points
// nowhere useful. This probe lists the consumers that actually live on the
// overlay, each with its real size and a safe cleanup action.
//
// The one consumer that grows without bound is AdGuard Home's query log: with
// `querylog.file_enabled: true` and `dir_path` on the overlay, `querylog.json`
// is written for the whole `interval` (90 days) and there is no size cap. The
// `size_memory` setting only bounds the in-memory buffer, not the file.
// NetPulse already archives the DNS history into SQLite, so the on-disk query
// log is redundant and safe to drop.

// adguardYAMLPath and adguardWorkDir are vars so tests can point them at a
// temporary tree.
var (
	adguardYAMLPath = "/etc/adguardhome/adguardhome.yaml"
	adguardWorkDir  = "/var/lib/adguardhome"
)

// adguardRestartFn restarts the AdGuard Home service. A var so tests can
// replace it: the panel never wants a fake test to restart a real daemon.
var adguardRestartFn = func() error {
	_, err := execx.Combined(execx.Action, "/etc/init.d/adguardhome", "restart")
	return err
}

// DiskConsumer is one category of overlay usage the assistant can free.
type DiskConsumer struct {
	ID        string `json:"id"`
	SizeBytes int64  `json:"size_bytes"`
	Count     int    `json:"count"`
	// Cleanable: the cleanup action would free something (or, for AdGuard,
	// stop the growth). Consumers with nothing to do stay listed with their
	// size so the user sees what occupies the overlay, but the button is off.
	Cleanable bool `json:"cleanable"`
	// Detail carries a semantic hint the UI translates. Only "grows" today:
	// the AdGuard query log is still being written to disk without a cap.
	Detail string `json:"detail,omitempty"`
}

// DiskSpaceProbe is the answer to GET /api/disk.
type DiskSpaceProbe struct {
	Consumers []DiskConsumer `json:"consumers"`
}

// ProbeDiskSpace lists the overlay consumers. The overlay totals live in
// /api/system (ubus root), so this probe only adds the per-consumer split.
func ProbeDiskSpace() DiskSpaceProbe {
	return DiskSpaceProbe{
		Consumers: []DiskConsumer{
			adguardQuerylogConsumer(),
			snapshotsConsumer(),
			preupdateConsumer(),
		},
	}
}

// adguardQuerylogConsumer reports the AdGuard query log file and whether it is
// still being written to disk.
func adguardQuerylogConsumer() DiskConsumer {
	c := DiskConsumer{ID: "adguard_querylog"}
	dirPath, fileEnabled, err := readAdGuardQuerylogConfig()
	if err != nil {
		// No readable config: fall back to the default location so a stale
		// file can still be found and freed.
		dirPath = filepath.Join(adguardWorkDir, "data")
		fileEnabled = false
	}
	querylog := filepath.Join(dirPath, "querylog.json")
	if fi, err := os.Stat(querylog); err == nil && fi.Mode().IsRegular() {
		c.SizeBytes = fi.Size()
	}
	if fileEnabled {
		c.Detail = "grows"
	}
	c.Cleanable = fileEnabled || c.SizeBytes > 0
	return c
}

// readAdGuardQuerylogConfig reads dir_path and file_enabled from the querylog
// block of the AdGuard YAML. It parses the two keys only, so it stays immune
// to the rest of the schema.
func readAdGuardQuerylogConfig() (dirPath string, fileEnabled bool, err error) {
	data, err := os.ReadFile(adguardYAMLPath)
	if err != nil {
		return "", false, err
	}
	dirPath = filepath.Join(adguardWorkDir, "data")
	inQuerylog := false
	for _, line := range strings.Split(string(data), "\n") {
		if line == "querylog:" {
			inQuerylog = true
			continue
		}
		if !inQuerylog {
			continue
		}
		// A non-indented line closes the block.
		if len(line) > 0 && line[0] != ' ' && line[0] != '\t' {
			break
		}
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "dir_path:") {
			p := strings.TrimSpace(strings.TrimPrefix(trimmed, "dir_path:"))
			if p != "" {
				if strings.HasPrefix(p, "/") {
					dirPath = p
				} else {
					dirPath = filepath.Join(adguardWorkDir, p)
				}
			}
		}
		if trimmed == "file_enabled: true" {
			fileEnabled = true
		}
	}
	return dirPath, fileEnabled, nil
}

func snapshotsConsumer() DiskConsumer {
	c := DiskConsumer{ID: "netgrip_snapshots"}
	snaps := ListSnapshots()
	c.Count = len(snaps)
	c.SizeBytes = dirSize(snapshotDir)
	// PruneSnapshots keeps the newest maxSnapshots; anything above that is
	// removable now.
	c.Cleanable = len(snaps) > maxSnapshots
	return c
}

func preupdateConsumer() DiskConsumer {
	c := DiskConsumer{ID: "netgrip_preupdate"}
	matches, _ := filepath.Glob(filepath.Join(selfUpdateBackupDir, "netgrip-pre-*.gz"))
	var total int64
	for _, m := range matches {
		if fi, err := os.Stat(m); err == nil && fi.Mode().IsRegular() {
			total += fi.Size()
		}
	}
	c.Count = len(matches)
	c.SizeBytes = total
	c.Cleanable = len(matches) > selfUpdateBackupKeep
	return c
}

// dirSize sums the regular files under dir, without shelling out to du (busybox
// du is not scriptable and its -h output is locale-dependent).
func dirSize(dir string) int64 {
	var total int64
	_ = filepath.Walk(dir, func(_ string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		if info.Mode().IsRegular() {
			total += info.Size()
		}
		return nil
	})
	return total
}

// CleanDiskConsumer runs the cleanup for one consumer id. All three actions
// are reversible or non-destructive: pruning snapshots/binaries only removes
// redundant copies, and dropping the AdGuard query log keeps the durable
// history in NetPulse's SQLite.
func CleanDiskConsumer(id string) error {
	switch id {
	case "netgrip_snapshots":
		PruneSnapshots()
		InvalidateKey("drift")
		return nil
	case "netgrip_preupdate":
		PruneSelfUpdateBackups()
		return nil
	case "adguard_querylog":
		return cleanAdGuardQuerylog()
	}
	return fmt.Errorf("unknown disk consumer %q", id)
}

// cleanAdGuardQuerylog stops AdGuard from writing the query log to disk (when
// it still does) and removes the file. The durable DNS history lives in
// NetPulse, so dropping the file loses nothing.
func cleanAdGuardQuerylog() error {
	dirPath, fileEnabled, _ := readAdGuardQuerylogConfig()
	if dirPath == "" {
		dirPath = filepath.Join(adguardWorkDir, "data")
	}

	if fileEnabled {
		if err := disableAdGuardQuerylogFile(); err != nil {
			return fmt.Errorf("disable query log file: %w", err)
		}
		if err := adguardRestartFn(); err != nil {
			return fmt.Errorf("restart adguardhome: %w", err)
		}
	}

	querylog := filepath.Join(dirPath, "querylog.json")
	if err := os.Remove(querylog); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("remove query log: %w", err)
	}
	InvalidateKey("disk")
	return nil
}

// disableAdGuardQuerylogFile flips `querylog.file_enabled` to false in the
// YAML, backing the file up first. Only the querylog block is touched.
func disableAdGuardQuerylogFile() error {
	data, err := os.ReadFile(adguardYAMLPath)
	if err != nil {
		return err
	}
	backup := adguardYAMLPath + ".bak-diskspace-" + time.Now().Format("20060102-150405")
	if err := os.WriteFile(backup, data, 0600); err != nil {
		return err
	}

	lines := strings.Split(string(data), "\n")
	inQuerylog := false
	changed := false
	for i, line := range lines {
		if line == "querylog:" {
			inQuerylog = true
			continue
		}
		if !inQuerylog {
			continue
		}
		if len(line) > 0 && line[0] != ' ' && line[0] != '\t' {
			break
		}
		if strings.TrimSpace(line) == "file_enabled: true" {
			lines[i] = strings.Replace(line, "file_enabled: true", "file_enabled: false", 1)
			changed = true
		}
	}
	if !changed {
		return fmt.Errorf("file_enabled not found in the querylog block")
	}
	return os.WriteFile(adguardYAMLPath, []byte(strings.Join(lines, "\n")), 0600)
}
