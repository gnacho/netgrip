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

// A restart starts a service that is disabled at boot, so a client turned off
// that way came back with a change of zone (#1780).
func TestSetTimeZoneLeavesADisabledNTPClientStopped(t *testing.T) {
	for _, boot := range []bool{true, false} {
		writeZoneTab(t, sampleZoneTab)
		ops := stubExec(t)
		stubNTPBoot(t, boot)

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
		lines := ntpOpLines(*ops)
		if got := strings.Contains(lines, "initd sysntpd restart"); got != boot {
			t.Errorf("starts at boot = %v: sysntpd restarted = %v\n%s", boot, got, lines)
		}
		if strings.Contains(lines, "system.ntp") {
			t.Errorf("a change of zone wrote to system.ntp:\n%s", lines)
		}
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

// stubSystemUCI answers `uci -q get <key>` from a map, the way uci prints
// it: a list comes back on one line, space separated, and a missing key
// exits 1.
func stubSystemUCI(t *testing.T, values map[string]string) {
	t.Helper()
	SetUciExecForTest(t, func(args ...string) ([]byte, error) {
		if v, ok := values[args[len(args)-1]]; ok {
			return []byte(v + "\n"), nil
		}
		return nil, errUCIMissing
	})
}

const factoryNTPList = "0.openwrt.pool.ntp.org 1.openwrt.pool.ntp.org 2.openwrt.pool.ntp.org 3.openwrt.pool.ntp.org"

// The clock card has to show what sysntpd runs with, and sysntpd only loads
// the `timeserver` section system.ntp (#1591).
func TestProbeTimeReadsTheTimeserverSection(t *testing.T) {
	writeZoneTab(t, sampleZoneTab)
	cases := []struct {
		name        string
		uci         map[string]string
		wantServer  string
		wantEnabled bool
	}{
		{
			// The factory list is "no custom server": the card only offers
			// the pool of the time zone when this field is empty (#911).
			name:        "factory list",
			uci:         map[string]string{"system.ntp.server": factoryNTPList, "system.ntp.enabled": "1"},
			wantServer:  "",
			wantEnabled: true,
		},
		{
			name:        "factory list in another order",
			uci:         map[string]string{"system.ntp.server": "3.openwrt.pool.ntp.org 1.openwrt.pool.ntp.org 0.openwrt.pool.ntp.org 2.openwrt.pool.ntp.org"},
			wantServer:  "",
			wantEnabled: true,
		},
		{
			name:        "one custom server",
			uci:         map[string]string{"system.ntp.server": "ntp.example.org", "system.ntp.enabled": "1"},
			wantServer:  "ntp.example.org",
			wantEnabled: true,
		},
		{
			name:        "several custom servers",
			uci:         map[string]string{"system.ntp.server": "ntp1.example.org ntp2.example.org"},
			wantServer:  "ntp1.example.org ntp2.example.org",
			wantEnabled: true,
		},
		{
			name:        "part of the factory list is a custom list",
			uci:         map[string]string{"system.ntp.server": "0.openwrt.pool.ntp.org 1.openwrt.pool.ntp.org"},
			wantServer:  "0.openwrt.pool.ntp.org 1.openwrt.pool.ntp.org",
			wantEnabled: true,
		},
		{
			// Written by earlier versions and never read by OpenWrt: the
			// router is still on the factory list, so that is what shows.
			name: "orphan ntpserver key is ignored",
			uci: map[string]string{
				"system.@system[0].ntpserver": "old.example.org",
				"system.ntp.server":           factoryNTPList,
			},
			wantServer:  "",
			wantEnabled: true,
		},
		{
			name:        "disabled",
			uci:         map[string]string{"system.ntp.server": "ntp.example.org", "system.ntp.enabled": "0"},
			wantServer:  "ntp.example.org",
			wantEnabled: false,
		},
		{
			name:        "disabled with another spelling",
			uci:         map[string]string{"system.ntp.server": factoryNTPList, "system.ntp.enabled": "off"},
			wantServer:  "",
			wantEnabled: false,
		},
		{
			name: "orphan keys do not enable a disabled client",
			uci: map[string]string{
				"system.@system[0].ntpserver": "old.example.org",
				"system.ntp.enabled":          "0",
			},
			wantServer:  "",
			wantEnabled: false,
		},
		{
			name:        "the option that is not the real one is ignored",
			uci:         map[string]string{"system.@system[0].ntp": "0", "system.ntp.server": factoryNTPList},
			wantServer:  "",
			wantEnabled: true,
		},
		{
			name:        "no timeserver section",
			uci:         map[string]string{},
			wantServer:  "",
			wantEnabled: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stubSystemUCI(t, tc.uci)
			stubNTPBoot(t, true)
			p := ProbeTime()
			if p.NTPServer != tc.wantServer {
				t.Errorf("NTPServer = %q, want %q", p.NTPServer, tc.wantServer)
			}
			if p.NTPEnabled != tc.wantEnabled {
				t.Errorf("NTPEnabled = %v, want %v", p.NTPEnabled, tc.wantEnabled)
			}
		})
	}
}

func stubNTPBoot(t *testing.T, on bool) {
	t.Helper()
	old := ntpStartsAtBoot
	ntpStartsAtBoot = func() bool { return on }
	t.Cleanup(func() { ntpStartsAtBoot = old })
}

// LuCI turns the client off by disabling the service: the option still says 1.
func TestProbeTimeSeesNTPTurnedOffFromLuCI(t *testing.T) {
	writeZoneTab(t, sampleZoneTab)
	stubSystemUCI(t, map[string]string{"system.ntp.enabled": "1"})
	stubNTPBoot(t, false)
	if ProbeTime().NTPEnabled {
		t.Error("NTP shows as enabled with its service disabled")
	}
}

func ntpOpLines(ops []executor.Op) string {
	lines := make([]string, 0, len(ops))
	for _, op := range ops {
		lines = append(lines, op.Kind+" "+strings.Join(op.Args, " "))
	}
	return strings.Join(lines, "\n")
}

// A custom server replaces the list sysntpd reads, turns the client on and
// restarts it. Nothing is written to the key OpenWrt never read, and what an
// earlier version left there is dropped (#1591).
func TestSetNTPServerWritesTheTimeserverSection(t *testing.T) {
	ops := stubExec(t)
	if _, err := SetNTPServer(" ntp.example.org "); err != nil {
		t.Fatalf("SetNTPServer: %v", err)
	}
	want := strings.Join([]string{
		"uci_set system.ntp timeserver",
		"uci_delete system.ntp.server",
		"uci_add_list system.ntp.server ntp.example.org",
		"uci_set system.ntp.enabled 1",
		"uci_delete system.@system[0].ntpserver",
		"uci_commit system",
		"initd sysntpd enable",
		"initd sysntpd restart",
	}, "\n")
	if got := ntpOpLines(*ops); got != want {
		t.Fatalf("ops:\n%s\nwant:\n%s", got, want)
	}
	for i, op := range *ops {
		if err := executor.Validate(op); err != nil {
			t.Errorf("op %d would be refused by the executor: %v", i, err)
		}
	}
}

// Clearing the field goes back to the factory pool. An empty list would
// leave sysntpd with no server at all, and it would not start.
func TestSetNTPServerEmptyRestoresTheFactoryPool(t *testing.T) {
	ops := stubExec(t)
	// Said out loud, because the restart below depends on it. Without this the
	// test read whatever the machine running it happens to have in
	// /etc/rc.d, and asserted a restart that only belongs here when the
	// service is enabled (#1788).
	stubNTPBoot(t, true)
	if _, err := SetNTPServer(""); err != nil {
		t.Fatalf("SetNTPServer: %v", err)
	}
	want := strings.Join([]string{
		"uci_set system.ntp timeserver",
		"uci_delete system.ntp.server",
		"uci_add_list system.ntp.server 0.openwrt.pool.ntp.org",
		"uci_add_list system.ntp.server 1.openwrt.pool.ntp.org",
		"uci_add_list system.ntp.server 2.openwrt.pool.ntp.org",
		"uci_add_list system.ntp.server 3.openwrt.pool.ntp.org",
		"uci_delete system.@system[0].ntpserver",
		"uci_commit system",
		"initd sysntpd restart",
	}, "\n")
	if got := ntpOpLines(*ops); got != want {
		t.Fatalf("ops:\n%s\nwant:\n%s", got, want)
	}
}

// `restart` starts a service that is disabled at boot, so clearing a custom
// server must not run it on a client somebody turned off from LuCI: the clock
// would sync until the next reboot and then stop again, with nothing in the
// panel explaining either half. #1780 settled this for a change of time zone;
// this is the same thing on the other save path (#1788).
//
// Naming a server is the opposite case: that enables the service on purpose,
// so restarting it is the point.
func TestSetNTPServerLeavesADisabledClientStopped(t *testing.T) {
	for _, tc := range []struct {
		name    string
		server  string
		boot    bool
		restart bool
	}{
		{"cleared on a disabled client", "", false, false},
		{"cleared on an enabled client", "", true, true},
		{"named on a disabled client", "ntp.example.org", false, true},
		{"named on an enabled client", "ntp.example.org", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ops := stubExec(t)
			stubNTPBoot(t, tc.boot)
			if _, err := SetNTPServer(tc.server); err != nil {
				t.Fatalf("SetNTPServer(%q): %v", tc.server, err)
			}
			lines := ntpOpLines(*ops)
			if got := strings.Contains(lines, "initd sysntpd restart"); got != tc.restart {
				t.Errorf("restarted = %v, want %v\n%s", got, tc.restart, lines)
			}
			// The server itself is written either way: a client that is off
			// today still has to come back to the right server when it is
			// turned on again.
			if !strings.Contains(lines, "uci_commit system") {
				t.Errorf("the configuration was not committed\n%s", lines)
			}
			for i, op := range *ops {
				if err := executor.Validate(op); err != nil {
					t.Errorf("op %d would be refused by the executor: %v", i, err)
				}
			}
		})
	}
}

func TestSetNTPServerRefusedWritesNothing(t *testing.T) {
	ops := stubExec(t)
	if _, err := SetNTPServer("ntp1.example.org ntp2.example.org"); err == nil {
		t.Fatal("expected an error for two servers in one field")
	}
	if len(*ops) != 0 {
		t.Fatalf("a refused server must not touch the router, got:\n%s", ntpOpLines(*ops))
	}
}

// sysntpd defaults use_dhcp to 1: the probe has to say that the servers DHCP
// hands out are in use unless the option turns them off (#1681).
func TestNTPUseDHCPDefaultsToOn(t *testing.T) {
	for v, want := range map[string]bool{
		"": true, "1": true, "on": true, "yes": true,
		"0": false, "off": false, "false": false, "no": false, "disabled": false,
	} {
		if got := ntpUseDHCP(v); got != want {
			t.Errorf("ntpUseDHCP(%q) = %v, want %v", v, got, want)
		}
	}
}

func TestProbeTimeReportsDHCPTimeServers(t *testing.T) {
	writeZoneTab(t, sampleZoneTab)
	stubNTPBoot(t, true)
	for v, want := range map[string]bool{"": true, "1": true, "0": false} {
		stubSystemUCI(t, map[string]string{"system.ntp.use_dhcp": v})
		if got := ProbeTime().NTPUseDHCP; got != want {
			t.Errorf("use_dhcp=%q: NTPUseDHCP = %v, want %v", v, got, want)
		}
	}
}
