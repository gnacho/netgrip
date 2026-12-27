package modules

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeWifiRadio is the one radio, with one AP on it, that fakeWifiRouter
// serves.
type fakeWifiRadio struct {
	name, band, channel, htmode string
	section, ifname, ssid       string
}

// fakeWifiRouter puts a uci, ubus, wifi, iwinfo and iw on PATH that behave
// like a router with one radio: uci keeps what is set, and ubus and iwinfo
// answer from it, so a write followed by its healthcheck runs end to end. It
// returns the writes in order (uci set/delete/commit/import and wifi), one
// per line.
func fakeWifiRouter(t *testing.T, r fakeWifiRadio) func() string {
	t.Helper()
	dir := t.TempDir()
	state := filepath.Join(dir, "state")
	if err := os.Mkdir(state, 0o755); err != nil {
		t.Fatal(err)
	}
	for k, v := range map[string]string{
		"wireless." + r.name:                "wifi-device",
		"wireless." + r.name + ".band":      r.band,
		"wireless." + r.name + ".channel":   r.channel,
		"wireless." + r.name + ".htmode":    r.htmode,
		"wireless." + r.section:             "wifi-iface",
		"wireless." + r.section + ".device": r.name,
		"wireless." + r.section + ".mode":   "ap",
		"wireless." + r.section + ".ssid":   r.ssid,
		"wireless." + r.section + ".key":    "contrasena1",
	} {
		if err := os.WriteFile(filepath.Join(state, k), []byte(v+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	log := filepath.Join(dir, "writes.log")
	head := "#!/bin/sh\nd=" + dir + "\nget() { cat \"$d/state/$1\" 2>/dev/null; }\n"
	scripts := map[string]string{
		"uci": head + `[ "$1" = "-q" ] && shift
case "$1" in
get) [ -f "$d/state/$2" ] || exit 1; get "$2";;
set) echo "uci $*" >> "$d/writes.log"; printf '%s\n' "${2#*=}" > "$d/state/${2%%=*}";;
delete) echo "uci $*" >> "$d/writes.log"; rm -f "$d/state/$2";;
commit) echo "uci $*" >> "$d/writes.log";;
import) echo "uci $*" >> "$d/writes.log"; cat > /dev/null;;
export) echo "config wifi-device '` + r.name + `'";;
show)
	for f in "$d"/state/*; do
		k=${f##*/}
		case "$k" in
		*.*.*) printf "%s='%s'\n" "$k" "$(cat "$f")";;
		*) printf "%s=%s\n" "$k" "$(cat "$f")";;
		esac
	done;;
esac
exit 0
`,
		"ubus": head + `esc() { get "$1" | sed 's/\\/\\\\/g; s/"/\\"/g'; }
case "$*" in
"call network.wireless status")
	printf '{"%s":{"up":true,"config":{"band":"%s","channel":"%s","htmode":"%s"},' \
		"` + r.name + `" "$(get wireless.` + r.name + `.band)" "$(get wireless.` + r.name + `.channel)" "$(get wireless.` + r.name + `.htmode)"
	printf '"interfaces":[{"ifname":"%s","section":"%s","config":{"mode":"ap","ssid":"%s"}}]}}\n' \
		"` + r.ifname + `" "` + r.section + `" "$(esc wireless.` + r.section + `.ssid)";;
list) ;;
*) exit 4;;
esac
`,
		"wifi": head + `echo "wifi $*" >> "$d/writes.log"
`,
		"iwinfo": head + `printf '%-9s ESSID: "%s"\n' "$1" "$(get wireless.` + r.section + `.ssid)"
printf '          Mode: Master  Channel: %s (5.220 GHz)\n' "$(get wireless.` + r.name + `.channel)"
`,
		"iw": "#!/bin/sh\nexit 1\n",
	}
	for name, body := range scripts {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+"/usr/bin"+string(os.PathListSeparator)+"/bin")
	t.Setenv("NETGRIP_UBUS_NATIVE", "0")
	return func() string {
		b, _ := os.ReadFile(log)
		return strings.TrimSpace(string(b))
	}
}

// The editor accepts the Wi-Fi 7 modes a radio can already be on, and 320
// MHz only with them.
func TestValidateRadioEditAcceptsEHT(t *testing.T) {
	for _, mode := range []string{"EHT20", "EHT40", "EHT80", "EHT160", "EHT320"} {
		if err := validateRadioEdit(RadioEdit{Radio: "radio1", Htmode: mode}); err != nil {
			t.Errorf("validateRadioEdit(%s) = %v, want nil", mode, err)
		}
	}
	for _, mode := range []string{"HE320", "VHT320", "HT320", "EHT", "EHT10", "EHT240", "EHT3200", "XEHT80", "EHT80+80"} {
		if err := validateRadioEdit(RadioEdit{Radio: "radio1", Htmode: mode}); err == nil {
			t.Errorf("validateRadioEdit(%s) accepted", mode)
		}
	}
}

// Applying a channel keeps the generation the radio is on: an EHT radio stays
// EHT, and what HE, VHT and HT radios get is what they always got.
func TestApplyWifiChanKeepsRadioPrefix(t *testing.T) {
	cases := []struct {
		band, channel, htmode string
		toChannel, toWidth    int
		want                  string
		wantErr               string
	}{
		{"5g", "36", "EHT80", 44, 80, "EHT80", ""},
		{"5g", "36", "EHT80", 36, 160, "EHT160", ""},
		{"5g", "36", "EHT160", 100, 160, "EHT160", ""},
		{"5g", "36", "EHT160", 149, 80, "EHT80", ""},
		{"6g", "33", "EHT320", 65, 320, "EHT320", ""},
		{"6g", "33", "EHT320", 37, 160, "EHT160", ""},
		{"5g", "36", "HE80", 44, 80, "HE80", ""},
		{"5g", "36", "HE80", 44, 40, "HE40", ""},
		{"5g", "36", "VHT80", 149, 80, "VHT80", ""},
		{"5g", "36", "VHT80", 36, 160, "VHT160", ""},
		{"2g", "1", "HT40+", 6, 40, "HT40", ""},
		{"2g", "1", "HT40+", 6, 20, "HT20", ""},
		{"2g", "1", "HT20", 11, 20, "HT20", ""},
		{"2g", "1", "HT20", 11, 40, "HT40", ""},
		{"5g", "36", "HE80", 44, 320, "", "invalid width: 320"},
		{"5g", "36", "VHT80", 44, 320, "", "invalid width: 320"},
		{"2g", "1", "HT20", 6, 320, "", "invalid width: 320"},
		{"5g", "36", "EHT80", 44, 240, "", "invalid width: 240"},
	}
	for _, c := range cases {
		t.Run(fmt.Sprintf("%s to %d at %d", c.htmode, c.toChannel, c.toWidth), func(t *testing.T) {
			useTempChanHistory(t)
			log := fakeWifiRouter(t, fakeWifiRadio{
				name: "radio1", band: c.band, channel: c.channel, htmode: c.htmode,
				section: "default_radio1", ifname: "phy1-ap0", ssid: "Casa",
			})
			_, rolledBack, err := applyWifiChan("radio1", c.toChannel, c.toWidth, "manual")
			got := log()
			t.Logf("%s ch %s -> ch %d width %d: err=%v rolledBack=%v\n%s", c.htmode, c.channel, c.toChannel, c.toWidth, err, rolledBack, got)
			if c.wantErr != "" {
				if err == nil || err.Error() != c.wantErr {
					t.Fatalf("err = %v, want %q", err, c.wantErr)
				}
				if got != "" {
					t.Fatalf("a refused width wrote to the router:\n%s", got)
				}
				if moves := RecentWifiChanMoves(); len(moves) != 0 {
					t.Fatalf("a refused width left a move in the history: %+v", moves)
				}
				return
			}
			if err != nil || rolledBack {
				t.Fatalf("applyWifiChan: err=%v rolledBack=%v", err, rolledBack)
			}
			want := fmt.Sprintf("uci set wireless.radio1.channel=%d\nuci set wireless.radio1.htmode=%s\nuci commit wireless\nwifi reload radio1", c.toChannel, c.want)
			if got != want {
				t.Fatalf("writes:\n%s\nwant:\n%s", got, want)
			}
		})
	}
}

// The radio editor of the panel sends the mode the radio already has along
// with whatever changed. It offers no Wi-Fi 7 mode, so on an EHT radio that
// value is the only thing keeping it on Wi-Fi 7.
func TestSetWifiRadioFromPanelKeepsEHT(t *testing.T) {
	log := fakeWifiRouter(t, fakeWifiRadio{
		name: "radio1", band: "5g", channel: "36", htmode: "EHT80",
		section: "default_radio1", ifname: "phy1-ap0", ssid: "Casa",
	})
	// What WifiRadioModal posts to /api/wifi/radio after picking channel 44.
	body := `{"radio":"radio1","channel":"44","htmode":"EHT80","txpower":0,"confirm":true}`
	var req struct {
		RadioEdit
		Confirm bool `json:"confirm,omitempty"`
	}
	if err := json.Unmarshal([]byte(body), &req); err != nil {
		t.Fatal(err)
	}
	radio, rolledBack, err := SetWifiRadio(req.RadioEdit)
	if err != nil || rolledBack {
		t.Fatalf("SetWifiRadio: err=%v rolledBack=%v", err, rolledBack)
	}
	want := "uci set wireless.radio1.channel=44\nuci set wireless.radio1.htmode=EHT80\nuci commit wireless\nwifi reload radio1"
	if got := log(); got != want {
		t.Fatalf("writes:\n%s\nwant:\n%s", got, want)
	}
	if radio == nil || radio.Channel != "44" || radio.Htmode != "EHT80" {
		t.Fatalf("radio after the edit = %+v, want channel 44 on EHT80", radio)
	}
}
