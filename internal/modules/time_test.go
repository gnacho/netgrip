package modules

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gnacho/netgrip/internal/executor"
)

// writeZoneTab creates a zone.tab fixture and points the module at it.
func writeZoneTab(t *testing.T, body string) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "zone.tab")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	old := zoneTabPath
	zoneTabPath = path
	t.Cleanup(func() { zoneTabPath = old })
}

// stubExec replaces the op runner and init.d runner for the test, recording
// every op so the assertions read the plan the module produced.
func stubExec(t *testing.T) *[]executor.Op {
	t.Helper()
	var ops []executor.Op
	oldOps, oldRun := execOps, execRun
	execOps = func(list []executor.Op, _ []executor.Op) error {
		ops = append(ops, list...)
		return nil
	}
	execRun = func(op executor.Op) error {
		ops = append(ops, op)
		return nil
	}
	t.Cleanup(func() { execOps, execRun = oldOps, oldRun })
	return &ops
}

const sampleZoneTab = `# tz zone.tab
ES	+4024-00341	Europe/Madrid	Spain (mainland)
ES	+2806-01524	Atlantic/Canary	Spain (Canary Islands)
GB	+513030-0000731	Europe/London
XX	+0000+00000	Invalid;drop
US	+404251-0740023	America/New_York
`

// TZif v2 files end with the POSIX string between newlines; the bytes before
// are binary and irrelevant here.
const tzifFixture = "TZif2\x00\x00binaryjunk\nCET-1CEST,M3.5.0,M10.5.0/3\n"

func TestTimeZonesParsesZoneTab(t *testing.T) {
	writeZoneTab(t, sampleZoneTab)
	zones := timeZones()
	ids := []string{}
	for _, z := range zones {
		ids = append(ids, z.ID)
	}
	want := []string{"America/New_York", "Atlantic/Canary", "Europe/London", "Europe/Madrid"}
	if strings.Join(ids, ",") != strings.Join(want, ",") {
		t.Fatalf("zones = %v, want %v", ids, want)
	}
	if zones[3].Label != "Madrid (Europe)" {
		t.Errorf("label = %q", zones[3].Label)
	}
}

func TestTimeZonesFallsBackWithoutZoneInfo(t *testing.T) {
	old := zoneTabPath
	zoneTabPath = filepath.Join(t.TempDir(), "missing")
	t.Cleanup(func() { zoneTabPath = old })
	zones := timeZones()
	if len(zones) == 0 {
		t.Fatal("expected the built-in list")
	}
	if zones[0].ID != "Europe/Madrid" {
		t.Errorf("first fallback zone = %q", zones[0].ID)
	}
}

func TestPosixTZFromTZif(t *testing.T) {
	if got := posixTZFromTZif([]byte(tzifFixture)); got != "CET-1CEST,M3.5.0,M10.5.0/3" {
		t.Fatalf("tz = %q", got)
	}
	if got := posixTZFromTZif([]byte("no footer here")); got != "" {
		t.Fatalf("expected empty, got %q", got)
	}
}

func TestPosixTZRejectsInjection(t *testing.T) {
	if rePosixTZ.MatchString("CET-1' ; rm -rf / \n") {
		t.Fatal("posix regex must reject shell-ish content")
	}
	if !rePosixTZ.MatchString("<+05>-5") {
		t.Fatal("posix regex must accept offset-style zones")
	}
}

func TestZoneIDValidation(t *testing.T) {
	good := []string{"Europe/Madrid", "UTC", "America/Argentina/Buenos_Aires", "Etc/GMT+5"}
	for _, z := range good {
		if !reZoneID.MatchString(z) {
			t.Errorf("%q should be accepted", z)
		}
	}
	bad := []string{"", " Europe/Madrid", "Europe/../etc/passwd", "a;b", "/absolute"}
	for _, z := range bad {
		if reZoneID.MatchString(z) {
			t.Errorf("%q should be rejected", z)
		}
	}
}

func TestSetTimeZoneRejectsUnknown(t *testing.T) {
	writeZoneTab(t, sampleZoneTab)
	ops := stubExec(t)
	if _, err := SetTimeZone("Mars/Olympus"); err == nil {
		t.Fatal("expected an error for an unknown zone")
	}
	if _, err := SetTimeZone("Europe/../x"); err == nil {
		t.Fatal("expected an error for an invalid identifier")
	}
	if len(*ops) != 0 {
		t.Fatalf("refused zones must not touch the router, got %v", *ops)
	}
}

func TestSetTimeZoneWritesBothKeys(t *testing.T) {
	writeZoneTab(t, sampleZoneTab)
	ops := stubExec(t)

	dir := t.TempDir()
	oldDir, oldLink := zoneInfoDir, localtimeTgt
	zoneInfoDir = dir
	localtimeTgt = filepath.Join(dir, "localtime")
	t.Cleanup(func() { zoneInfoDir, localtimeTgt = oldDir, oldLink })
	if err := os.MkdirAll(filepath.Join(dir, "Europe"), 0o755); err != nil {
		t.Fatal(err)
	}
	zoneFile := filepath.Join(dir, "Europe", "Madrid")
	if err := os.WriteFile(zoneFile, []byte(tzifFixture), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := SetTimeZone("Europe/Madrid"); err != nil {
		t.Fatalf("SetTimeZone: %v", err)
	}
	joined := ""
	for _, op := range *ops {
		joined += op.Kind + " " + strings.Join(op.Args, " ") + "\n"
	}
	if !strings.Contains(joined, "uci_set system.@system[0].zonename Europe/Madrid") {
		t.Errorf("zonename not written:\n%s", joined)
	}
	if !strings.Contains(joined, "uci_set system.@system[0].timezone CET-1CEST,M3.5.0,M10.5.0/3") {
		t.Errorf("timezone not written:\n%s", joined)
	}
	if !strings.Contains(joined, "initd system reload") {
		t.Errorf("system reload missing:\n%s", joined)
	}
	target, err := os.Readlink(localtimeTgt)
	if err != nil || target != zoneFile {
		t.Fatalf("/etc/localtime -> %q (%v), want %q", target, err, zoneFile)
	}
}

func TestSetTimeZoneFailsWithoutZoneData(t *testing.T) {
	writeZoneTab(t, sampleZoneTab)
	stubExec(t)
	dir := t.TempDir()
	oldDir, oldLink := zoneInfoDir, localtimeTgt
	zoneInfoDir = dir
	localtimeTgt = filepath.Join(dir, "localtime")
	t.Cleanup(func() { zoneInfoDir, localtimeTgt = oldDir, oldLink })

	if _, err := SetTimeZone("Europe/Madrid"); err == nil {
		t.Fatal("expected an error when the zone file is missing")
	} else if !strings.Contains(err.Error(), "zoneinfo-core") {
		t.Errorf("error should name the package: %v", err)
	}
}

func TestSetNTPServerValidates(t *testing.T) {
	stubExec(t)
	if _, err := SetNTPServer("bad server"); err == nil {
		t.Fatal("expected an error for a name with a space")
	}
	if _, err := SetNTPServer("pool.ntp.org"); err != nil {
		t.Fatalf("valid server rejected: %v", err)
	}
	if _, err := SetNTPServer(""); err != nil {
		t.Fatalf("empty server should fall back to the pool: %v", err)
	}
}
