package modules

import (
	"errors"
	"strings"
	"testing"
)

// #1290: no country plus a 5 GHz channel above 48 is critical (the radio
// cannot start under the world regdomain).
func TestWifiCountryCheckCriticalOnRestricted5GHzChannel(t *testing.T) {
	check, ok := wifiCountryCheckFor([]wifiCountryRadio{
		{Radio: "radio0", Band: "2g", Channel: "6"},
		{Radio: "radio1", Band: "5g", Channel: "149"},
	})
	if !ok {
		t.Fatal("check should be emitted when radios exist")
	}
	if check.OK || check.Info {
		t.Fatalf("check = %+v, want critical (ok=false, info=false)", check)
	}
	if check.Key != "wifi_country" {
		t.Fatalf("key = %q, want wifi_country", check.Key)
	}
	if !strings.Contains(check.Detail, "radio1") || !strings.Contains(check.Detail, "149") {
		t.Fatalf("detail should name the radio and channel: %q", check.Detail)
	}
}

func TestWifiCountryCheckWarnsWhenNoRestrictedChannel(t *testing.T) {
	check, ok := wifiCountryCheckFor([]wifiCountryRadio{
		{Radio: "radio0", Band: "2g", Channel: "6"},
		{Radio: "radio1", Band: "5g", Channel: "36"},
	})
	if !ok || check.OK || !check.Info {
		t.Fatalf("check = %+v, %v; want warning (ok=false, info=true)", check, ok)
	}
}

func TestWifiCountryCheckCleanWithCountry(t *testing.T) {
	check, ok := wifiCountryCheckFor([]wifiCountryRadio{
		{Radio: "radio0", Band: "2g", Channel: "6", Country: "ES"},
		{Radio: "radio1", Band: "5g", Channel: "149", Country: "ES"},
	})
	if !ok || !check.OK || check.Info {
		t.Fatalf("check = %+v, %v; want ok", check, ok)
	}
	if !strings.Contains(check.Detail, "ES") {
		t.Fatalf("detail should name the country: %q", check.Detail)
	}
}

func TestWifiCountryCheckOmittedWithoutRadios(t *testing.T) {
	if _, ok := wifiCountryCheckFor(nil); ok {
		t.Fatal("no radios must omit the check")
	}
}

func TestWifiCountryRestrictedChannel(t *testing.T) {
	cases := []struct {
		band, channel string
		want          bool
	}{
		{"5g", "149", true},
		{"5g", "52", true},
		{"5g", "48", false},
		{"5g", "36", false},
		{"5g", "auto", false},
		{"2g", "13", false},
		{"6g", "37", false}, // 6 GHz channel numbers are not 5 GHz ones
	}
	for _, c := range cases {
		if _, got := wifiCountryRestrictedChannel(c.band, c.channel); got != c.want {
			t.Errorf("restricted(%q, %q) = %v, want %v", c.band, c.channel, got, c.want)
		}
	}
}

func TestWifiCountryRadiosWithFakeUci(t *testing.T) {
	const show = "wireless.radio0=wifi-device\nwireless.radio0.band='2g'\nwireless.radio0.channel='6'\n" +
		"wireless.radio1=wifi-device\nwireless.radio1.band='5g'\nwireless.radio1.channel='149'\nwireless.radio1.country='ES'\n" +
		"wireless.iface0=wifi-iface\nwireless.iface0.device='radio0'\nwireless.iface0.disabled='0'\n" +
		"wireless.iface1=wifi-iface\nwireless.iface1.device='radio1'\nwireless.iface1.disabled='0'\n"
	SetUciExecForTest(t, func(args ...string) ([]byte, error) {
		if len(args) == 2 && args[0] == "show" && args[1] == "wireless" {
			return []byte(show), nil
		}
		return nil, errors.New("unexpected uci call: " + joinArgs(args))
	})
	radios := wifiCountryRadios()
	if len(radios) != 2 {
		t.Fatalf("radios = %+v, want 2", radios)
	}
	if radios[1].Radio != "radio1" || radios[1].Country != "ES" || radios[1].Band != "5g" || radios[1].Channel != "149" {
		t.Fatalf("radio1 parsed wrong: %+v", radios[1])
	}
	if radios[0].Country != "" {
		t.Fatalf("radio0 country = %q, want empty", radios[0].Country)
	}
}

// #1293: a disabled radio or one with no enabled interface is not in use and
// must not be reported (the house gateway keeps a disabled radio1 on 149).
func TestWifiCountryRadiosSkipsDisabledOrUnused(t *testing.T) {
	const show = "wireless.radio0=wifi-device\nwireless.radio0.band='2g'\nwireless.radio0.channel='1'\nwireless.radio0.country='ES'\nwireless.radio0.disabled='0'\n" +
		"wireless.radio1=wifi-device\nwireless.radio1.band='5g'\nwireless.radio1.channel='149'\nwireless.radio1.disabled='1'\n" +
		"wireless.radio2=wifi-device\nwireless.radio2.band='5g'\nwireless.radio2.channel='149'\n" +
		"wireless.iface0=wifi-iface\nwireless.iface0.device='radio0'\nwireless.iface0.disabled='0'\n" +
		"wireless.iface1=wifi-iface\nwireless.iface1.device='radio1'\nwireless.iface1.disabled='1'\n" +
		"wireless.iface2=wifi-iface\nwireless.iface2.device='radio2'\nwireless.iface2.disabled='1'\n"
	SetUciExecForTest(t, func(args ...string) ([]byte, error) {
		if len(args) == 2 && args[0] == "show" && args[1] == "wireless" {
			return []byte(show), nil
		}
		return nil, errors.New("unexpected uci call: " + joinArgs(args))
	})
	radios := wifiCountryRadios()
	if len(radios) != 1 || radios[0].Radio != "radio0" {
		t.Fatalf("radios = %+v, want only radio0", radios)
	}
	check, ok := wifiCountryCheckFor(radios)
	if !ok || !check.OK || check.Info {
		t.Fatalf("check = %+v, %v; want clean", check, ok)
	}
}

func TestRadioEditAcceptsAndWritesCountry(t *testing.T) {
	edit := RadioEdit{Radio: "radio1", Country: "ES"}
	if err := validateRadioEdit(edit); err != nil {
		t.Fatalf("validateRadioEdit: %v", err)
	}
	ops := radioEditOps(edit)
	found := false
	for _, op := range ops {
		if op.Kind == "uci_set" && len(op.Args) == 2 && op.Args[0] == "wireless.radio1.country" && op.Args[1] == "ES" {
			found = true
		}
	}
	if !found {
		t.Fatalf("country op missing: %+v", ops)
	}
	for _, bad := range []string{"E", "ESP", "E1"} {
		if err := validateRadioEdit(RadioEdit{Radio: "radio1", Country: bad}); err == nil {
			t.Errorf("validateRadioEdit accepted bad country %q", bad)
		}
	}
}

func TestIwinfoEssidQuotedAndWithSpaces(t *testing.T) {
	info := "phy0-ap0   ESSID: \"Casa de Nacho\"\n          Mode: Master  Channel: 149 (5.745 GHz)\n"
	if got := iwinfoEssid(info); got != "Casa de Nacho" {
		t.Fatalf("iwinfoEssid = %q, want %q", got, "Casa de Nacho")
	}
	if !iwinfoBroadcasting(info, "Casa de Nacho", false) {
		t.Fatal("expected broadcasting true for matching SSID")
	}
}

func TestIwinfoBroadcastingDetectsDeadAndHidden(t *testing.T) {
	dead := "phy1-ap0   ESSID: unknown\n          Mode: Master  Channel: 0 (unknown GHz)\n"
	if iwinfoBroadcasting(dead, "Casa", false) {
		t.Fatal("channel 0 must not count as broadcasting")
	}
	hidden := "phy1-ap0   ESSID: unknown\n          Mode: Master  Channel: 36 (5.180 GHz)\n"
	if !iwinfoBroadcasting(hidden, "Casa", true) {
		t.Fatal("hidden SSID with a real channel counts as broadcasting")
	}
	other := "phy1-ap0   ESSID: \"Otra\"\n          Mode: Master  Channel: 36 (5.180 GHz)\n"
	if iwinfoBroadcasting(other, "Casa", false) {
		t.Fatal("a different SSID must not count")
	}
}

func TestMissingBroadcastNamesWhatIsDown(t *testing.T) {
	probe := []WifiUI{
		{Section: "default_radio0", SSID: "Casa-2.4", Ifname: "phy0-ap0"},
		{Section: "default_radio1", SSID: "Casa-5", Ifname: "phy1-ap0"},
	}
	info := func(ifname string) (string, error) {
		if ifname == "phy0-ap0" {
			return "phy0-ap0   ESSID: \"Casa-2.4\"\n          Mode: Master  Channel: 6 (2.437 GHz)\n", nil
		}
		return "phy1-ap0   ESSID: unknown\n          Mode: Master  Channel: 0 (unknown GHz)\n", nil
	}
	got := missingBroadcast(probe, []string{"default_radio0", "default_radio1"}, info)
	if len(got) != 1 || got[0] != "Casa-5" {
		t.Fatalf("missingBroadcast = %v, want [Casa-5]", got)
	}
}

func TestRadioEditOpsKeepsOtherOptionsUntouched(t *testing.T) {
	ops := radioEditOps(RadioEdit{Radio: "radio0", Channel: "6"})
	if len(ops) != 1 {
		t.Fatalf("ops = %+v, want only the channel", ops)
	}
	if len(radioEditOps(RadioEdit{Radio: "radio0"})) != 0 {
		t.Fatal("empty edit must produce no ops")
	}
}
