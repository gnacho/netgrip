package modules

import (
	"strings"
	"testing"
	"time"
)

// iwinfo prints the name between quotes without escaping them, the C tool
// and the ucode one alike, so the name ends at the last quote of its line.
func TestIwinfoEssidKeepsQuotesInTheName(t *testing.T) {
	const tail = "\n          Access Point: 00:11:22:33:44:55\n          Mode: Master  Channel: 36 (5.180 GHz)\n"
	cases := []struct{ name, info, want string }{
		{"plain", `wlan0     ESSID: "Mi Red"` + tail, "Mi Red"},
		{"ucode layout", `phy0-ap0 ESSID: "Mi Red"` + "\n         Mode: Master  Channel: 36 (5.180 GHz)  HT Mode: HE80\n", "Mi Red"},
		{"no network", `wlan0     ESSID: unknown` + tail, "unknown"},
		{"quoted word at the end", `wlan0     ESSID: "La "Casa""` + tail, `La "Casa"`},
		{"quoted word in the middle", `wlan0     ESSID: "Casa "5G" de Ana"` + tail, `Casa "5G" de Ana`},
		{"quote at the end", `wlan0     ESSID: "Fin""` + tail, `Fin"`},
		{"quote at the start", `wlan0     ESSID: ""Inicio"` + tail, `"Inicio`},
		{"only a quote", `wlan0     ESSID: """` + tail, `"`},
		{"spaces kept", `wlan0     ESSID: "Casa  "` + tail, "Casa  "},
		{"empty", `wlan0     ESSID: ""` + tail, ""},
		{"no ESSID field", "wlan0     Access Point: 00:11:22:33:44:55\n", ""},
		{"last line without newline", `wlan0     ESSID: "La "Casa""`, `La "Casa"`},
		// The name never reaches into the lines below it.
		{"second interface below", `phy0-ap0 ESSID: "A"` + "\n         Mode: Master  Channel: 36 (5.180 GHz)\n" + `phy0-ap1 ESSID: "B"` + "\n", "A"},
		{"unterminated", `wlan0     ESSID: "Casa` + "\n" + `          Encryption: "none"` + "\n", ""},
		{"nothing after the label", "wlan0     ESSID:\n          Access Point: 00:11:22:33:44:55\n", ""},
	}
	for _, c := range cases {
		got := iwinfoEssid(c.info)
		t.Logf("%-26s %q", c.name, got)
		if got != c.want {
			t.Errorf("%s: iwinfoEssid = %q, want %q", c.name, got, c.want)
		}
	}
}

// A network whose name carries a double quote, as LuCI lets it, is on the
// air after an edit: the check that follows the apply has to see it there
// instead of reverting the edit.
func TestSetWifiOnSsidWithQuoteIsNotRolledBack(t *testing.T) {
	oldTries, oldDelay := wifiBroadcastTries, wifiBroadcastDelay
	wifiBroadcastTries, wifiBroadcastDelay = 2, time.Millisecond
	t.Cleanup(func() { wifiBroadcastTries, wifiBroadcastDelay = oldTries, oldDelay })

	router := func(t *testing.T, ssid string) func() string {
		return fakeWifiRouter(t, fakeWifiRadio{
			name: "radio0", band: "2g", channel: "6", htmode: "HE20",
			section: "default_radio0", ifname: "phy0-ap0", ssid: ssid,
		})
	}
	for _, ssid := range []string{`La "Casa"`, `Casa "5G" de Ana`, `Fin"`, `"`} {
		t.Run("new key on "+ssid, func(t *testing.T) {
			log := router(t, ssid)
			ui, rolledBack, err := SetWifi(WifiEdit{Section: "default_radio0", Key: "otraclave123"})
			if err != nil || rolledBack {
				t.Fatalf("SetWifi: err=%v rolledBack=%v\n%s", err, rolledBack, log())
			}
			want := "uci set wireless.default_radio0.key=otraclave123\nuci commit wireless\nwifi reload radio0"
			if got := log(); got != want {
				t.Fatalf("writes:\n%s\nwant:\n%s", got, want)
			}
			if ui == nil || ui.SSID != ssid {
				t.Fatalf("state after the edit = %+v, want SSID %q", ui, ssid)
			}
		})
	}
	t.Run("rename to a name with a quote", func(t *testing.T) {
		log := router(t, "Casa")
		_, rolledBack, err := SetWifi(WifiEdit{Section: "default_radio0", SSID: `La "Casa"`})
		if err != nil || rolledBack {
			t.Fatalf("SetWifi: err=%v rolledBack=%v\n%s", err, rolledBack, log())
		}
		want := "uci set wireless.default_radio0.ssid=La \"Casa\"\nuci commit wireless\nwifi reload radio0"
		if got := log(); got != want {
			t.Fatalf("writes:\n%s\nwant:\n%s", got, want)
		}
	})
	// The check still reverts when the network on the air is another one.
	t.Run("another name on the air still reverts", func(t *testing.T) {
		log := router(t, `La "Casa"`)
		old := iwinfoInfoFn
		iwinfoInfoFn = func(string) (string, error) {
			return `phy0-ap0  ESSID: "La "Otra""` + "\n          Mode: Master  Channel: 6 (2.437 GHz)\n", nil
		}
		t.Cleanup(func() { iwinfoInfoFn = old })
		_, rolledBack, err := SetWifi(WifiEdit{Section: "default_radio0", Key: "otraclave123"})
		if err == nil || !rolledBack || !strings.Contains(err.Error(), "not broadcasting") {
			t.Fatalf("SetWifi: err=%v rolledBack=%v, want a rollback for not broadcasting\n%s", err, rolledBack, log())
		}
		if !strings.Contains(log(), "uci import wireless") {
			t.Fatalf("the rollback did not restore wireless:\n%s", log())
		}
	})
}
