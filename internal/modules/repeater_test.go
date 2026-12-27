package modules

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gnacho/netgrip/internal/executor"
)

const travelmateShow = `travelmate.global=travelmate
travelmate.global.trm_enabled='1'
travelmate.global.trm_captive='1'
travelmate.global.trm_proactive='0'
travelmate.global.trm_radio='radio1'
travelmate.hotel=uplink
travelmate.hotel.ssid='Hotel_Guest'
travelmate.hotel.device='radio1'
travelmate.hotel.key='secret'
travelmate.hotel.enabled='1'
travelmate.openwrt=uplink
travelmate.openwrt.ssid='openwrt'
travelmate.openwrt.enabled='0'
`

const repeaterWirelessShow = `wireless.radio1=wifi-device
wireless.radio0=wifi-device
wireless.default_radio1=wifi-iface
wireless.default_radio1.device='radio1'
wireless.default_radio1.mode='ap'
wireless.default_radio1.ssid='openwrt'
wireless.trm_uplink1=wifi-iface
wireless.trm_uplink1.device='radio1'
wireless.trm_uplink1.mode='sta'
wireless.trm_uplink1.ssid='Hotel_Guest'
wireless.trm_uplink1.key='secret'
`

func TestRepeaterUplinks(t *testing.T) {
	uplinks := repeaterUplinks(travelmateShow, repeaterWirelessShow)
	if len(uplinks) != 2 {
		t.Fatalf("uplinks = %+v, want two", uplinks)
	}
	// Sorted by SSID: Hotel_Guest before openwrt (upper-case sorts first).
	if uplinks[0].SSID != "Hotel_Guest" || uplinks[0].Radio != "radio1" || !uplinks[0].Enabled || !uplinks[0].HasKey {
		t.Fatalf("first = %+v", uplinks[0])
	}
	if uplinks[1].SSID != "openwrt" || uplinks[1].Enabled || uplinks[1].HasKey {
		t.Fatalf("second = %+v", uplinks[1])
	}
	// Only a client section makes a network able to connect (#1503). An access
	// point with the same name is not one.
	if !uplinks[0].Linked || uplinks[0].station != "trm_uplink1" || uplinks[1].Linked {
		t.Fatalf("links = %+v", uplinks)
	}
}

func TestProbeRepeaterNotInstalled(t *testing.T) {
	dir := t.TempDir()
	old := travelmateInit
	travelmateInit = filepath.Join(dir, "missing")
	t.Cleanup(func() { travelmateInit = old })

	if probe := ProbeRepeater(); probe.Installed {
		t.Fatalf("probe = %+v, want not installed", probe)
	}
	if _, _, err := SetRepeaterEnabled(true); err == nil {
		t.Fatal("enabling a missing travelmate must fail")
	}
}

func TestProbeRepeaterReadsGlobals(t *testing.T) {
	dir := t.TempDir()
	init := filepath.Join(dir, "travelmate")
	if err := os.WriteFile(init, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	old := travelmateInit
	travelmateInit = init
	t.Cleanup(func() { travelmateInit = old })

	SetUciExecForTest(t, func(args ...string) ([]byte, error) {
		if len(args) == 2 && args[0] == "show" && args[1] == "travelmate" {
			return []byte(travelmateShow), nil
		}
		key := args[len(args)-1]
		switch key {
		case "travelmate.global.trm_captive":
			return []byte("1\n"), nil
		case "travelmate.global.trm_proactive":
			return []byte("0\n"), nil
		case "travelmate.global.trm_radio":
			return []byte("radio1\n"), nil
		}
		return nil, os.ErrNotExist
	})

	probe := ProbeRepeater()
	if !probe.Installed || !probe.Captive || probe.Proactive || probe.Radio != "radio1" {
		t.Fatalf("probe = %+v", probe)
	}
	if len(probe.Uplinks) != 2 {
		t.Fatalf("uplinks = %+v", probe.Uplinks)
	}
}

func TestUplinkSectionName(t *testing.T) {
	for in, want := range map[string]string{
		"Hotel_Guest":     "ng_hotel_guest",
		"openwrt":         "ng_openwrt",
		"Café del Puerto": "ng_caf_del_puerto_d1577a10",
		"咖啡":              "ng_c6681ef0",
		"酒店":              "ng_31aeafba",
	} {
		if got := uplinkSectionName(in); got != want {
			t.Errorf("uplinkSectionName(%q) = %q, want %q", in, got, want)
		}
	}
}

// uciSets collects what a batch leaves written, key by key.
func uciSets(ops []executor.Op) map[string]string {
	got := map[string]string{}
	for _, op := range ops {
		if op.Kind == "uci_set" {
			got[op.Args[0]] = op.Args[1]
		}
	}
	return got
}

func TestRepeaterUplinkOps(t *testing.T) {
	probe := RepeaterProbe{Iface: "trm_wwan", Uplinks: repeaterUplinks(travelmateShow, repeaterWirelessShow)}
	n := RepeaterNetwork{SSID: "Hotel_Guest", Key: "secret-key", Radio: "radio1", Encryption: "psk2", Enabled: true}
	ops := repeaterUplinkOps(probe, n)
	got := uciSets(ops)
	for k, v := range map[string]string{
		"wireless.ng_hotel_guest":            "wifi-iface",
		"wireless.ng_hotel_guest.device":     "radio1",
		"wireless.ng_hotel_guest.mode":       "sta",
		"wireless.ng_hotel_guest.network":    "trm_wwan",
		"wireless.ng_hotel_guest.ssid":       "Hotel_Guest",
		"wireless.ng_hotel_guest.encryption": "psk2",
		"wireless.ng_hotel_guest.key":        "secret-key",
		"wireless.ng_hotel_guest.disabled":   "1",
		"travelmate.ng_hotel_guest":          "uplink",
		"travelmate.ng_hotel_guest.ssid":     "Hotel_Guest",
		"travelmate.ng_hotel_guest.device":   "radio1",
		"travelmate.ng_hotel_guest.enabled":  "1",
		"travelmate.global.trm_enabled":      "1",
	} {
		if got[k] != v {
			t.Errorf("%s = %q, want %q", k, got[k], v)
		}
	}
	if _, ok := got["travelmate.ng_hotel_guest.key"]; ok {
		t.Error("the key was also written where travelmate does not read it")
	}
	if !hasOpArg(ops, "uci_commit", "wireless") || !hasOpArg(ops, "uci_commit", "travelmate") || !hasOpArg(ops, "initd", "travelmate") {
		t.Fatalf("ops miss a commit or the restart: %+v", ops)
	}
	if hasOpArg(ops, "uci_delete", "travelmate.hotel") {
		t.Error("a hand-made section was deleted")
	}

	// Saving again replaces both sections of the previous version.
	probe.Uplinks = []RepeaterUplink{{Section: "ng_old", SSID: "Hotel_Guest", station: "ng_old", Radio: "radio1", up: true}}
	ops = repeaterUplinkOps(probe, n)
	if !hasOpArg(ops, "uci_delete", "travelmate.ng_old") || !hasOpArg(ops, "uci_delete", "wireless.ng_old") || !hasOpArg(ops, "wifi_reload", "radio1") {
		t.Errorf("the previous sections stay: %+v", ops)
	}
}

// An upstream network is named by whoever set it up, so its name may hold a
// semicolon or a backtick - every printable character is a valid one. Since
// #1727 the station accepted them and the travelmate copy of the same name
// did not, and Apply checks every op before running any of them, so saving
// such an uplink failed as a whole (#1738).
func TestRepeaterSavesAnUplinkWhoseNameLooksLikeAShell(t *testing.T) {
	probe := RepeaterProbe{Iface: "trm_wwan", Uplinks: repeaterUplinks(travelmateShow, repeaterWirelessShow)}
	for _, ssid := range []string{"Caf; e", "Caf`e", `Caf"e`, "Caf'e", "Café; `niño`"} {
		n := RepeaterNetwork{SSID: ssid, Key: "pass;`word", Radio: "radio1", Encryption: "psk2", Enabled: true}
		ops := repeaterUplinkOps(probe, n)
		for i, op := range ops {
			if err := executor.Validate(op); err != nil {
				t.Errorf("ssid %q: op %d (%s %v) rejected: %v", ssid, i, op.Kind, op.Args, err)
			}
		}
		// Both copies of the name are written, or the test would pass by
		// writing fewer of them.
		sec := uplinkSectionName(ssid)
		got := uciSets(ops)
		for _, key := range []string{"wireless." + sec + ".ssid", "travelmate." + sec + ".ssid"} {
			if got[key] != ssid {
				t.Errorf("ssid %q: %s = %q", ssid, key, got[key])
			}
		}
	}
}

func TestRepeaterNetworkCheck(t *testing.T) {
	radios := []string{"radio0", "radio1"}
	for _, tc := range []struct {
		in   RepeaterNetwork
		want string // encryption, empty when it is rejected
	}{
		{RepeaterNetwork{SSID: "a", Key: "12345678", Radio: "radio1"}, "sae-mixed"},
		{RepeaterNetwork{SSID: "a"}, "none"},
		{RepeaterNetwork{SSID: "a", Key: "12345678", Encryption: "psk2"}, "psk2"},
		{RepeaterNetwork{SSID: "a", Key: "short", Encryption: "psk2"}, ""},
		{RepeaterNetwork{SSID: "a", Encryption: "sae"}, ""},
		{RepeaterNetwork{SSID: "a", Key: "12345678", Encryption: "wpa-eap"}, ""},
		{RepeaterNetwork{SSID: "a", Radio: "radio9"}, ""},
		{RepeaterNetwork{SSID: " "}, ""},
	} {
		n := tc.in
		err := n.check(radios)
		if (err != nil) != (tc.want == "") || (err == nil && n.Encryption != tc.want) {
			t.Errorf("%+v -> %+v, %v", tc.in, n, err)
		}
	}
}

func TestRepeaterState(t *testing.T) {
	for _, tc := range []struct{ status, state, active, host string }{
		{"connected, net ok/72", "connected", "hotel", ""},
		{"connected, net cp 'login.example'/72", "login", "hotel", "login.example"},
		{"connected, net nok/72", "no_internet", "hotel", ""},
		{"processing", "connecting", "", ""},
		{"not connected", "waiting", "", ""},
		{"program error", "error", "", ""},
	} {
		p := RepeaterProbe{Uplinks: repeaterUplinks(travelmateShow, repeaterWirelessShow)}
		p.setState([]byte(`{"data":{"travelmate_status":"` + tc.status + `","station_id":"radio1/Hotel_Guest/-"}}`))
		if p.State != tc.state || p.Active != tc.active || p.LoginHost != tc.host {
			t.Errorf("%q -> state %q active %q host %q", tc.status, p.State, p.Active, p.LoginHost)
		}
		if tc.active != "" && !p.Uplinks[0].up {
			t.Errorf("%q: the network in use is not marked up", tc.status)
		}
	}
	p := RepeaterProbe{}
	p.setState(nil)
	if p.State != "connecting" {
		t.Errorf("empty file = %q", p.State)
	}
}

func TestScanEncryption(t *testing.T) {
	for _, tc := range [][3]string{
		{"WPA2", "PSK", "psk2"}, {"WPA1+WPA2", "PSK", "psk-mixed"}, {"WPA1", "PSK", "psk"},
		{"WPA2+WPA3", "PSK+SAE", "sae-mixed"}, {"WPA3", "SAE", "sae"}, {"WPA3", "OWE", "owe"},
		{"WPA2", "802.1X", "wpa-eap"}, {"-", "-", "none"},
	} {
		if got := scanEncryption(tc[0], tc[1]); got != tc[2] {
			t.Errorf("%s %s = %q, want %q", tc[0], tc[1], got, tc[2])
		}
	}
}

// Each radio only hears its own band, so all of them are asked (#1503).
func TestScanRepeaterAsksEveryRadio(t *testing.T) {
	dir := t.TempDir()
	oldInit, oldScan := travelmateInit, travelmateScanPath
	travelmateInit, travelmateScanPath = filepath.Join(dir, "travelmate"), filepath.Join(dir, "scan")
	t.Cleanup(func() { travelmateInit, travelmateScanPath = oldInit, oldScan })
	script := `#!/bin/sh
[ "$1" = scan ] || exit 1
q=40; [ "$2" = radio1 ] && q=80
echo "$q 6 AA:BB:CC:DD:EE:FF WPA2 CCMP PSK \"net $2\"" > ` + travelmateScanPath + "\n"
	if err := os.WriteFile(travelmateInit, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	SetUciExecForTest(t, func(args ...string) ([]byte, error) {
		if len(args) == 2 && args[1] == "wireless" {
			return []byte(repeaterWirelessShow), nil
		}
		return nil, os.ErrNotExist
	})
	rows, err := ScanRepeater()
	if err != nil || len(rows) != 2 || rows[0].Radio != "radio1" || rows[1].Radio != "radio0" || rows[0].Encryption != "psk2" {
		t.Fatalf("rows = %+v, %v", rows, err)
	}
}

func TestParseRepeaterScan(t *testing.T) {
	raw := []byte(`[{"quality":72,"channel":6,"bssid":"aa:bb:cc:dd:ee:ff","ssid":"Hotel Guest","hidden":false,"encrypted":true,"wpa":[2],"ciphers":["CCMP"],"auth":["PSK"]},
{"quality":40,"channel":36,"bssid":"11:22:33:44:55:66","ssid":"","hidden":true,"encrypted":false}]`)
	got := parseRepeaterScan(raw)
	if len(got) != 2 {
		t.Fatalf("scan = %+v, want two", got)
	}
	// Order is travelmate's ranking; the parser keeps it.
	if got[0].SSID != "Hotel Guest" || got[0].Channel != 6 || got[0].Quality != 72 || !got[0].Encrypted {
		t.Fatalf("first = %+v", got[0])
	}
	if !got[1].Hidden || got[1].Encrypted || got[1].SSID != "" {
		t.Fatalf("second = %+v, want a hidden open network", got[1])
	}
	if got := parseRepeaterScan([]byte("not json")); len(got) != 0 {
		t.Fatalf("garbage = %+v, want empty", got)
	}
	if got := parseRepeaterScan(nil); len(got) != 0 {
		t.Fatalf("nil = %+v, want empty", got)
	}
}

func TestProbeRepeaterReportsSetup(t *testing.T) {
	dir := t.TempDir()
	init := filepath.Join(dir, "travelmate")
	if err := os.WriteFile(init, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	old := travelmateInit
	travelmateInit = init
	t.Cleanup(func() { travelmateInit = old })

	SetUciExecForTest(t, func(args ...string) ([]byte, error) {
		if len(args) == 2 && args[0] == "show" && args[1] == "travelmate" {
			return []byte(travelmateShow), nil
		}
		if args[len(args)-1] == "travelmate.global.trm_iface" {
			return []byte("trm_wwan\n"), nil
		}
		return nil, os.ErrNotExist
	})

	probe := ProbeRepeater()
	if !probe.SetupDone || probe.Iface != "trm_wwan" {
		t.Fatalf("setup = %v iface = %q, want done on trm_wwan", probe.SetupDone, probe.Iface)
	}
}

func TestRunRepeaterSetupRunsTheWizard(t *testing.T) {
	dir := t.TempDir()
	init := filepath.Join(dir, "travelmate")
	logPath := filepath.Join(dir, "args")
	body := "#!/bin/sh\nprintf '%s' \"$*\" > " + logPath + "\n"
	if err := os.WriteFile(init, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	old := travelmateInit
	travelmateInit = init
	t.Cleanup(func() { travelmateInit = old })
	SetUciExecForTest(t, func(args ...string) ([]byte, error) { return nil, os.ErrNotExist })

	if _, err := RunRepeaterSetup(); err != nil {
		t.Fatalf("setup: %v", err)
	}
	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	// No arguments beyond the subcommand: travelmate's own defaults are the
	// contract, and hardcoding them here would drift.
	if strings.TrimSpace(string(data)) != "setup" {
		t.Fatalf("wizard called with %q, want setup", data)
	}
}

func TestRunRepeaterSetupWithoutTravelmate(t *testing.T) {
	dir := t.TempDir()
	old := travelmateInit
	travelmateInit = filepath.Join(dir, "missing")
	t.Cleanup(func() { travelmateInit = old })

	if _, err := RunRepeaterSetup(); err == nil {
		t.Fatal("setup without travelmate must fail")
	}
}

func TestDeleteRepeaterUplinkRefusesForeignSection(t *testing.T) {
	if _, err := DeleteRepeaterUplink("hotel"); err == nil {
		t.Fatal("deleting a hand-made section must fail")
	}
}

// travelmate keeps the client up when its network or the service is switched
// off, so both take it down (#1503).
func TestRepeaterOffDropsTheConnection(t *testing.T) {
	up := RepeaterUplink{Section: "ng_hotel", Radio: "radio1", station: "ng_hotel", up: true}
	idle := RepeaterUplink{Section: "ng_cafe", Radio: "radio0", station: "ng_cafe"}

	ops := repeaterUplinkEnabledOps(up, false)
	if got := uciSets(ops); got["travelmate.ng_hotel.enabled"] != "0" || got["wireless.ng_hotel.disabled"] != "1" {
		t.Errorf("network off = %+v", ops)
	}
	if !hasOpArg(ops, "wifi_reload", "radio1") {
		t.Errorf("the radio stays connected: %+v", ops)
	}
	if ops := repeaterUplinkEnabledOps(idle, false); hasOpArg(ops, "wifi_reload", "radio0") {
		t.Errorf("an idle network bounced the radio: %+v", ops)
	}

	ops = repeaterEnabledOps(RepeaterProbe{Uplinks: []RepeaterUplink{up, idle}}, false)
	if !hasOpArg(ops, "wifi_reload", "radio1") || hasOpArg(ops, "wifi_reload", "radio0") {
		t.Errorf("service off = %+v", ops)
	}
}

func TestSetRepeaterUplinkEnabledUnknownSection(t *testing.T) {
	dir := t.TempDir()
	init := filepath.Join(dir, "travelmate")
	if err := os.WriteFile(init, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	old := travelmateInit
	travelmateInit = init
	t.Cleanup(func() { travelmateInit = old })
	SetUciExecForTest(t, func(args ...string) ([]byte, error) {
		if len(args) == 2 && args[0] == "show" && args[1] == "travelmate" {
			return []byte(travelmateShow), nil
		}
		return nil, os.ErrNotExist
	})

	if _, err := SetRepeaterUplinkEnabled("ng_nope", true); err == nil {
		t.Fatal("enabling a section that does not exist must fail")
	}
}

func TestParseRepeaterScanTravelmateFormat(t *testing.T) {
	// The real shape travelmate 2.x writes: quality channel bssid wpa cipher auth ssid
	raw := `100  11 00:00:5E:00:53:01 WPA2         CCMP       PSK        "HomeNet"
 62  11 00:00:5E:00:53:03 WPA1+WPA2    CCMP       PSK        "Shop&Cafe"
  0   1 00:00:5E:00:53:02 WPA2         CCMP       PSK        "HomeNet"
 40   6 AA:BB:CC:DD:EE:FF -            -          -          "Cafe Libre"
 35   1 11:22:33:44:55:66 -            -          -          hidden
`
	rows := parseRepeaterScan([]byte(raw))
	if len(rows) != 5 {
		t.Fatalf("got %d rows, want 5: %+v", len(rows), rows)
	}
	if rows[0].SSID != "HomeNet" || rows[0].Quality != 100 || rows[0].Channel != 11 || rows[0].BSSID != "00:00:5E:00:53:01" {
		t.Fatalf("row0 = %+v", rows[0])
	}
	if !rows[0].Encrypted {
		t.Fatalf("wpa2 net should be encrypted: %+v", rows[0])
	}
	if rows[1].SSID != "Shop&Cafe" {
		t.Fatalf("ssid with symbol = %q", rows[1].SSID)
	}
	if rows[3].SSID != "Cafe Libre" || rows[3].Encrypted {
		t.Fatalf("open net = %+v", rows[3])
	}
	if !rows[4].Hidden || rows[4].SSID != "" {
		t.Fatalf("hidden net = %+v", rows[4])
	}
}

func TestParseRepeaterScanJSONFallback(t *testing.T) {
	raw := `[{"ssid":"red","bssid":"AA:BB:CC:DD:EE:FF","channel":6,"quality":80,"encrypted":true}]`
	rows := parseRepeaterScan([]byte(raw))
	if len(rows) != 1 || rows[0].SSID != "red" {
		t.Fatalf("json fallback = %+v", rows)
	}
}

// The networks saved by the repeater are not this router's own Wi-Fi.
func TestOwnWifiSectionsLeavesTheRepeaterOut(t *testing.T) {
	got := ownWifiSections(repeaterWirelessShow)
	if len(got) != 1 || got[0] != "default_radio1" {
		t.Fatalf("sections = %v", got)
	}
}

// travelmate switches a network off after three failed attempts. The panel has
// to tell that from the owner doing it (#1506).
func TestRepeaterUplinkFailed(t *testing.T) {
	show := func(extra string) string {
		return "travelmate.ng_a=uplink\ntravelmate.ng_a.ssid='a'\ntravelmate.ng_a.device='radio0'\n" + extra
	}
	for extra, want := range map[string]bool{
		"travelmate.ng_a.enabled='1'\n":                                  false,
		"travelmate.ng_a.enabled='0'\n":                                  true,
		"travelmate.ng_a.enabled='0'\ntravelmate.ng_a.netgrip_off='0'\n": true,
		"travelmate.ng_a.enabled='0'\ntravelmate.ng_a.netgrip_off='1'\n": false,
	} {
		if got := repeaterUplinks(show(extra), "")[0].Failed; got != want {
			t.Errorf("%q: failed = %v", extra, got)
		}
	}
	if got := uciSets(repeaterUplinkEnabledOps(RepeaterUplink{Section: "ng_a"}, false)); got["travelmate.ng_a.netgrip_off"] != "1" {
		t.Errorf("switching it off is not recorded: %v", got)
	}
}

func TestRepeaterRandomMAC(t *testing.T) {
	n := RepeaterNetwork{SSID: "a", Radio: "radio0", Encryption: "none", RandomMAC: true}
	first := uciSets(repeaterUplinkOps(RepeaterProbe{}, n))["travelmate.ng_a.macaddr"]
	hw, err := net.ParseMAC(first)
	if err != nil || hw[0]&3 != 2 {
		t.Fatalf("mac = %q, want a unicast local one", first)
	}
	// Saving again keeps it: a login page remembers who already passed.
	saved := RepeaterProbe{Uplinks: []RepeaterUplink{{Section: "ng_a", SSID: "a", mac: first}}}
	if got := uciSets(repeaterUplinkOps(saved, n))["travelmate.ng_a.macaddr"]; got != first {
		t.Errorf("mac changed from %s to %s", first, got)
	}
	n.RandomMAC = false
	if got, ok := uciSets(repeaterUplinkOps(saved, n))["travelmate.ng_a.macaddr"]; ok {
		t.Errorf("mac still set: %s", got)
	}
}
