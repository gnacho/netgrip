package modules

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testQuerylogYAML = `dns:
  hostsfile_enabled: true
querylog:
  dir_path: /etc/adguardhome/data
  interval: 90d
  size_memory: 20000
  enabled: true
  file_enabled: true
statistics:
  dir_path: /etc/adguardhome/data
  interval: 1d
`

func writeYAML(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "adguardhome.yaml")
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestReadAdGuardQuerylogConfig(t *testing.T) {
	oldYAML := adguardYAMLPath
	adguardYAMLPath = writeYAML(t, testQuerylogYAML)
	t.Cleanup(func() { adguardYAMLPath = oldYAML })

	dir, enabled, err := readAdGuardQuerylogConfig()
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if dir != "/etc/adguardhome/data" {
		t.Fatalf("dir_path = %q, want /etc/adguardhome/data", dir)
	}
	if !enabled {
		t.Fatal("file_enabled = false, want true")
	}
}

// A relative dir_path is resolved against the work dir (which is a tmpfs
// symlink on real routers).
func TestReadAdGuardQuerylogConfigRelativeDir(t *testing.T) {
	oldYAML, oldWork := adguardYAMLPath, adguardWorkDir
	adguardYAMLPath = writeYAML(t, "querylog:\n  dir_path: data\n  file_enabled: false\n")
	adguardWorkDir = "/var/lib/adguardhome"
	t.Cleanup(func() { adguardYAMLPath, adguardWorkDir = oldYAML, oldWork })

	dir, enabled, err := readAdGuardQuerylogConfig()
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if dir != "/var/lib/adguardhome/data" {
		t.Fatalf("dir = %q, want /var/lib/adguardhome/data", dir)
	}
	if enabled {
		t.Fatal("file_enabled = true, want false")
	}
}

func TestAdGuardQuerylogConsumerReportsFile(t *testing.T) {
	oldYAML := adguardYAMLPath
	dir := t.TempDir()
	yaml := strings.Replace(testQuerylogYAML, "/etc/adguardhome/data", dir, 1)
	adguardYAMLPath = writeYAML(t, yaml)
	t.Cleanup(func() { adguardYAMLPath = oldYAML })

	if err := os.WriteFile(filepath.Join(dir, "querylog.json"), []byte(strings.Repeat("x", 4096)), 0600); err != nil {
		t.Fatal(err)
	}

	c := adguardQuerylogConsumer()
	if c.SizeBytes != 4096 {
		t.Fatalf("size = %d, want 4096", c.SizeBytes)
	}
	if c.Detail != "grows" {
		t.Fatalf("detail = %q, want grows", c.Detail)
	}
	if !c.Cleanable {
		t.Fatal("cleanable = false, want true")
	}
}

func TestDisableAdGuardQuerylogFile(t *testing.T) {
	oldYAML := adguardYAMLPath
	adguardYAMLPath = writeYAML(t, testQuerylogYAML)
	t.Cleanup(func() { adguardYAMLPath = oldYAML })

	if err := disableAdGuardQuerylogFile(); err != nil {
		t.Fatalf("disable: %v", err)
	}

	data, err := os.ReadFile(adguardYAMLPath)
	if err != nil {
		t.Fatal(err)
	}
	got := string(data)
	if !strings.Contains(got, "file_enabled: false") {
		t.Fatal("file_enabled was not flipped to false")
	}
	// Compare whole lines: "hostsfile_enabled: true" contains the substring
	// "file_enabled: true", so a substring check would false-positive.
	for _, line := range strings.Split(got, "\n") {
		if strings.TrimSpace(line) == "file_enabled: true" {
			t.Fatal("file_enabled: true still present")
		}
	}
	// hostsfile_enabled is a different key and must be untouched.
	if !strings.Contains(got, "hostsfile_enabled: true") {
		t.Fatal("hostsfile_enabled was changed")
	}

	// A backup was written beside the original.
	matches, _ := filepath.Glob(adguardYAMLPath + ".bak-diskspace-*")
	if len(matches) == 0 {
		t.Fatal("no backup written")
	}
}

func TestCleanAdGuardQuerylogDisablesAndRemoves(t *testing.T) {
	oldYAML, oldRestart := adguardYAMLPath, adguardRestartFn
	dir := t.TempDir()
	adguardYAMLPath = writeYAML(t, strings.Replace(testQuerylogYAML, "/etc/adguardhome/data", dir, 1))
	if err := os.WriteFile(filepath.Join(dir, "querylog.json"), []byte("log"), 0600); err != nil {
		t.Fatal(err)
	}
	restarted := false
	adguardRestartFn = func() error { restarted = true; return nil }
	t.Cleanup(func() { adguardYAMLPath, adguardRestartFn = oldYAML, oldRestart })

	if err := cleanAdGuardQuerylog(); err != nil {
		t.Fatalf("clean: %v", err)
	}
	if !restarted {
		t.Fatal("adguardhome was not restarted")
	}
	if _, err := os.Stat(filepath.Join(dir, "querylog.json")); !os.IsNotExist(err) {
		t.Fatal("querylog.json still present")
	}
}

func TestCleanAdGuardQuerylogRemovesWithoutRestart(t *testing.T) {
	oldYAML, oldRestart := adguardYAMLPath, adguardRestartFn
	dir := t.TempDir()
	yaml := "querylog:\n  dir_path: " + dir + "\n  file_enabled: false\n"
	adguardYAMLPath = writeYAML(t, yaml)
	if err := os.WriteFile(filepath.Join(dir, "querylog.json"), []byte("log"), 0600); err != nil {
		t.Fatal(err)
	}
	restarted := false
	adguardRestartFn = func() error { restarted = true; return nil }
	t.Cleanup(func() { adguardYAMLPath, adguardRestartFn = oldYAML, oldRestart })

	if err := cleanAdGuardQuerylog(); err != nil {
		t.Fatalf("clean: %v", err)
	}
	if restarted {
		t.Fatal("adguardhome restarted although file_enabled was already false")
	}
	if _, err := os.Stat(filepath.Join(dir, "querylog.json")); !os.IsNotExist(err) {
		t.Fatal("querylog.json still present")
	}
}

func TestSnapshotsConsumer(t *testing.T) {
	oldDir := snapshotDir
	snapshotDir = t.TempDir()
	t.Cleanup(func() { snapshotDir = oldDir })

	// Two snapshots is within the cap: nothing to prune.
	for _, id := range []string{"20261209-160113", "20261210-164607"} {
		_ = os.MkdirAll(filepath.Join(snapshotDir, id), 0755)
	}
	c := snapshotsConsumer()
	if c.Count != 2 {
		t.Fatalf("count = %d, want 2", c.Count)
	}
	if c.Cleanable {
		t.Fatal("cleanable = true with two snapshots, want false")
	}

	// A third one exceeds the cap and is prunable.
	_ = os.MkdirAll(filepath.Join(snapshotDir, "20261211-120000"), 0755)
	c = snapshotsConsumer()
	if !c.Cleanable {
		t.Fatal("cleanable = false with three snapshots, want true")
	}
}

func TestPreupdateConsumer(t *testing.T) {
	oldDir, oldKeep := selfUpdateBackupDir, selfUpdateBackupKeep
	selfUpdateBackupDir, selfUpdateBackupKeep = t.TempDir(), 1
	t.Cleanup(func() { selfUpdateBackupDir, selfUpdateBackupKeep = oldDir, oldKeep })

	c := preupdateConsumer()
	if c.Count != 0 || c.Cleanable {
		t.Fatalf("empty dir: count=%d cleanable=%v", c.Count, c.Cleanable)
	}

	_ = os.WriteFile(filepath.Join(selfUpdateBackupDir, "netgrip-pre-1fc7970.gz"), []byte("a"), 0644)
	c = preupdateConsumer()
	if c.Count != 1 || c.Cleanable {
		t.Fatalf("one backup: count=%d cleanable=%v", c.Count, c.Cleanable)
	}

	_ = os.WriteFile(filepath.Join(selfUpdateBackupDir, "netgrip-pre-2fc7970.gz"), []byte("a"), 0644)
	c = preupdateConsumer()
	if c.Count != 2 || !c.Cleanable {
		t.Fatalf("two backups: count=%d cleanable=%v", c.Count, c.Cleanable)
	}
}

func TestCleanDiskConsumerUnknownID(t *testing.T) {
	if err := CleanDiskConsumer("nope"); err == nil {
		t.Fatal("unknown id did not error")
	}
}
