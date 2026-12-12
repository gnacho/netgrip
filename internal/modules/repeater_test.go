package modules

import (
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

func TestRepeaterUplinks(t *testing.T) {
	uplinks := repeaterUplinks(travelmateShow)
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
	// The key never leaves the router: only its presence is reported.
	if uplinks[0].HasKey && uplinks[0].Section == "" {
		t.Fatalf("section lost: %+v", uplinks[0])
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
		"  Mi Red 24  ":   "ng_mi_red_24",
		"":                "ng_uplink",
		"!!!":             "ng_uplink",
		"Café del Puerto": "ng_caf_del_puerto",
		"openwrt":         "ng_openwrt",
	} {
		if got := uplinkSectionName(in); got != want {
			t.Errorf("uplinkSectionName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRepeaterUplinkOps(t *testing.T) {
	ops := repeaterUplinkOps("Hotel_Guest", "secret", "radio1", true)
	want := map[string]string{
		"travelmate.ng_hotel_guest":         "uplink",
		"travelmate.ng_hotel_guest.ssid":    "Hotel_Guest",
		"travelmate.ng_hotel_guest.device":  "radio1",
		"travelmate.ng_hotel_guest.key":     "secret",
		"travelmate.ng_hotel_guest.enabled": "1",
	}
	got := map[string]string{}
	for _, op := range ops {
		if op.Kind == "uci_set" {
			got[op.Args[0]] = op.Args[1]
		}
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, want %q", k, got[k], v)
		}
	}
	if !hasOpArg(ops, "uci_commit", "travelmate") || !hasOpArg(ops, "initd", "travelmate") {
		t.Fatalf("ops miss the commit or the restart: %+v", ops)
	}

	// An empty key must not overwrite the stored one.
	noKey := repeaterUplinkOps("Hotel_Guest", "", "radio1", false)
	for _, op := range noKey {
		if op.Kind == "uci_set" && op.Args[0] == "travelmate.ng_hotel_guest.key" {
			t.Fatalf("empty key wrote a key option: %+v", noKey)
		}
	}
}

var _ = executor.Op{}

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

func TestRepeaterUplinkDeleteOps(t *testing.T) {
	ops := repeaterUplinkDeleteOps("ng_hotel_guest")
	if !hasOpArg(ops, "uci_delete", "travelmate.ng_hotel_guest") {
		t.Fatalf("ops = %+v", ops)
	}
	if !hasOpArg(ops, "initd", "travelmate") {
		t.Fatalf("travelmate is not restarted: %+v", ops)
	}
}

func TestSetRepeaterUplinkEnabledOps(t *testing.T) {
	ops := repeaterUplinkEnabledOps("ng_hotel_guest", false)
	found := false
	for _, op := range ops {
		if op.Kind == "uci_set" && len(op.Args) == 2 && op.Args[0] == "travelmate.ng_hotel_guest.enabled" && op.Args[1] == "0" {
			found = true
		}
	}
	if !found {
		t.Fatalf("disable did not write enabled=0: %+v", ops)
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
	raw := `100  11 9C:9D:7E:1B:EA:B2 WPA2         CCMP       PSK        "temiscira"
 62  11 04:95:E6:76:55:A1 WPA1+WPA2    CCMP       PSK        "A&M-Ch"
  0   1 64:64:4A:A0:3D:7E WPA2         CCMP       PSK        "temiscira"
 40   6 AA:BB:CC:DD:EE:FF -            -          -          "Cafe Libre"
 35   1 11:22:33:44:55:66 -            -          -          hidden
`
	rows := parseRepeaterScan([]byte(raw))
	if len(rows) != 5 {
		t.Fatalf("got %d rows, want 5: %+v", len(rows), rows)
	}
	if rows[0].SSID != "temiscira" || rows[0].Quality != 100 || rows[0].Channel != 11 || rows[0].BSSID != "9C:9D:7E:1B:EA:B2" {
		t.Fatalf("row0 = %+v", rows[0])
	}
	if !rows[0].Encrypted {
		t.Fatalf("wpa2 net should be encrypted: %+v", rows[0])
	}
	if rows[1].SSID != "A&M-Ch" {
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
