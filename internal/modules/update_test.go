package modules

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const owutVerboseSample = `ASU-Server     https://sysupgrade.openwrt.org
Upstream       https://downloads.openwrt.org
Target         qualcommax/ipq807x
Profile        redmi_ax6
Package-arch   aarch64_cortex-a53
Version-from   25.12.5 r33051-f5dae5ece4 (kernel 6.12.94)
Version-to     25.12.5 r33051-f5dae5ece4 (kernel 6.12.94)
33 packages are out-of-date
  netgrip                             0.2.0-r1                       missing to-version
1 packages missing in target version, cannot upgrade
WARNING: There are 1 missing default packages, confirm this is expected before proceeding
ERROR: Checks reveal errors, do not upgrade
`

func TestParseOwutVerboseNetgripMissing(t *testing.T) {
	missing := []string{}
	for _, m := range reMissingPkg.FindAllStringSubmatch(owutVerboseSample, -1) {
		missing = append(missing, m[1])
	}
	if len(missing) != 1 || missing[0] != "netgrip" {
		t.Fatalf("unexpected missing packages: %v", missing)
	}
	if !onlyNetgrip(missing) {
		t.Fatal("onlyNetgrip should be true")
	}
	if !reMissingCount.MatchString(owutVerboseSample) {
		t.Fatal("missing count not matched")
	}
	if reSafe.MatchString(owutVerboseSample) {
		t.Fatal("sample should NOT be safe to proceed")
	}
}

func TestOnlyNetgrip(t *testing.T) {
	if onlyNetgrip([]string{"netgrip", "luci-app-usteer"}) {
		t.Fatal("should be false with other packages")
	}
	if onlyNetgrip([]string{}) {
		t.Fatal("should be false when empty")
	}
}

func TestCoreVersion(t *testing.T) {
	a := "25.12.5 r33051-f5dae5ece4 (kernel 6.12.94)"
	b := "25.12.5 r33051-f5dae5ece4"
	if coreVersion(a) != coreVersion(b) {
		t.Fatalf("core versions differ: %q vs %q", coreVersion(a), coreVersion(b))
	}
}

func TestEnsureLine(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "rc.local")

	// New file with marker: line goes before the marker.
	if err := ensureLine(path, "hook-line", "exit 0"); err != nil {
		t.Fatal(err)
	}
	content, _ := os.ReadFile(path)
	if !strings.Contains(string(content), "hook-line\nexit 0") {
		t.Fatalf("hook not before marker: %q", content)
	}

	// Idempotent.
	if err := ensureLine(path, "hook-line", "exit 0"); err != nil {
		t.Fatal(err)
	}
	content, _ = os.ReadFile(path)
	if strings.Count(string(content), "hook-line") != 1 {
		t.Fatalf("duplicated line: %q", content)
	}

	// Existing file without marker: append at the end.
	path2 := filepath.Join(dir, "sysupgrade.conf")
	if err := os.WriteFile(path2, []byte("/etc/config\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ensureLine(path2, "/root/netgrip.apk", ""); err != nil {
		t.Fatal(err)
	}
	content, _ = os.ReadFile(path2)
	if string(content) != "/etc/config\n/root/netgrip.apk\n" {
		t.Fatalf("unexpected content: %q", content)
	}
}

// pinUpgradePaths points the upgrade state and log at a temp dir and lets a
// test pin whether the recorded PID counts as a live owut process.
func pinUpgradePaths(t *testing.T, alive bool) string {
	t.Helper()
	dir := t.TempDir()
	oldState, oldLog, oldAlive := upgradeStatePath, upgradeLogPath, upgradeProcessAlive
	upgradeStatePath = filepath.Join(dir, "upgrade.json")
	upgradeLogPath = filepath.Join(dir, "upgrade.log")
	upgradeProcessAlive = func(pid int) bool { return alive && pid > 0 }
	t.Cleanup(func() {
		upgradeStatePath, upgradeLogPath, upgradeProcessAlive = oldState, oldLog, oldAlive
	})
	return dir
}

func writeUpgradeState(t *testing.T, st upgradeState) {
	t.Helper()
	data, err := json.Marshal(st)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(upgradeStatePath, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestProbeUpgradeTracksTheOwutProcess(t *testing.T) {
	pinUpgradePaths(t, true)

	if st := ProbeUpgrade(); st.UpgradeStarted || st.UpgradeError != "" {
		t.Fatalf("no marker should read as idle, got %+v", st)
	}

	writeUpgradeState(t, upgradeState{PID: 4242, StartedAt: 100, VersionFrom: "25.12.6", VersionTo: "25.12.7"})
	if st := ProbeUpgrade(); !st.UpgradeStarted || st.UpgradeError != "" {
		t.Fatalf("live owut should read as running, got %+v", st)
	}

	// Same marker, dead process and no reaper result: must not keep claiming
	// the upgrade is running.
	upgradeProcessAlive = func(int) bool { return false }
	if st := ProbeUpgrade(); st.UpgradeStarted || st.UpgradeError == "" {
		t.Fatalf("dead owut with no result should be an error, got %+v", st)
	}

	// A recorded failure is returned as-is.
	writeUpgradeState(t, upgradeState{FinishedAt: 200, Error: "owut: exit status 1"})
	if st := ProbeUpgrade(); st.UpgradeStarted || st.UpgradeError != "owut: exit status 1" {
		t.Fatalf("recorded failure should surface, got %+v", st)
	}

	// A recorded success (owut exited 0 while the reboot was on its way) is
	// reported as idle with no error.
	writeUpgradeState(t, upgradeState{FinishedAt: 300})
	if st := ProbeUpgrade(); st.UpgradeStarted || st.UpgradeError != "" {
		t.Fatalf("clean exit should not be an error, got %+v", st)
	}
}

func TestReapUpgradeRecordsFailureAndTail(t *testing.T) {
	dir := pinUpgradePaths(t, false)
	if err := os.WriteFile(upgradeLogPath, []byte(strings.Repeat("progress\n", 80)+"ASU server error: build failed\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sh", "-c", "exit 3")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	reapUpgrade(cmd, 123, "25.12.6", "25.12.7")

	raw, err := os.ReadFile(filepath.Join(dir, "upgrade.json"))
	if err != nil {
		t.Fatal(err)
	}
	var st upgradeState
	if err := json.Unmarshal(raw, &st); err != nil {
		t.Fatal(err)
	}
	if st.PID != 0 || st.FinishedAt == 0 {
		t.Fatalf("finished state missing: %+v", st)
	}
	if !strings.Contains(st.Error, "exit status 3") || !strings.Contains(st.Error, "ASU server error: build failed") {
		t.Fatalf("error should carry exit and log tail, got %q", st.Error)
	}
	if st.VersionFrom != "25.12.6" || st.VersionTo != "25.12.7" {
		t.Fatalf("versions lost: %+v", st)
	}
	if len(st.Error) > 520 {
		t.Fatalf("error should be bounded, got %d bytes", len(st.Error))
	}
}

func TestStartUpgradeRefusesASecondRun(t *testing.T) {
	pinUpgradePaths(t, true)
	writeUpgradeState(t, upgradeState{PID: 4242, StartedAt: 100, VersionFrom: "25.12.6", VersionTo: "25.12.7"})
	if err := StartUpgrade(false, "25.12.6", "25.12.7"); !errors.Is(err, ErrUpgradeRunning) {
		t.Fatalf("second start = %v, want ErrUpgradeRunning", err)
	}
}

func TestCheckUpdateSkipsOwutWhileUpgradeRuns(t *testing.T) {
	pinUpgradePaths(t, true)
	writeUpgradeState(t, upgradeState{PID: 4242, StartedAt: 100, VersionFrom: "25.12.6 r1 (kernel 6.12.112)", VersionTo: "25.12.7 r2 (kernel 6.12.112)"})
	check := CheckUpdate()
	if !check.UpgradeStarted || !check.OwutPresent {
		t.Fatalf("running upgrade should be reported without asking owut: %+v", check)
	}
	if !check.Available || check.SameVersion {
		t.Fatalf("versions should say an upgrade is pending: %+v", check)
	}
	if check.VersionFrom == "" || check.VersionTo == "" {
		t.Fatalf("versions should survive the skip: %+v", check)
	}
}
