package modules

import (
	"fmt"
	"strings"
	"testing"
)

// 320 MHz only exists in 6 GHz: applying a channel refuses it on any other
// band, also on a radio that is already on a Wi-Fi 7 mode, and a refusal
// writes nothing and leaves no move in the history.
func TestApplyWifiChanRefuses320OutsideSixGHz(t *testing.T) {
	cases := []struct {
		band, channel, htmode string
		toChannel             int
		want                  string
	}{
		{"5g", "36", "EHT160", 36, ""},
		{"5g", "36", "EHT320", 100, ""},
		{"2g", "1", "EHT40", 6, ""},
		{"", "36", "EHT160", 36, ""},
		{"6g", "33", "EHT160", 65, "EHT320"},
		{"6g", "1", "EHT320", 33, "EHT320"},
	}
	for _, c := range cases {
		t.Run(fmt.Sprintf("%s %s to %d", c.band, c.htmode, c.toChannel), func(t *testing.T) {
			useTempChanHistory(t)
			log := fakeWifiRouter(t, fakeWifiRadio{
				name: "radio1", band: c.band, channel: c.channel, htmode: c.htmode,
				section: "default_radio1", ifname: "phy1-ap0", ssid: "Casa",
			})
			_, rolledBack, err := applyWifiChan("radio1", c.toChannel, 320, "manual")
			got := log()
			t.Logf("band %q %s ch %s -> ch %d width 320: err=%v rolledBack=%v\n%s", c.band, c.htmode, c.channel, c.toChannel, err, rolledBack, got)
			if c.want == "" {
				if err == nil || err.Error() != "invalid width: 320" {
					t.Fatalf("err = %v, want %q", err, "invalid width: 320")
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

// The radio editor refuses EHT320 outside 6 GHz before it writes anything.
// It is the one rule tied to a band: every other mode stays as permissive
// across bands as it was.
func TestSetWifiRadioRefuses320OutsideSixGHz(t *testing.T) {
	cases := []struct {
		name, radio, band, htmode string
		edit                      RadioEdit
		want                      string
	}{
		{"5g", "radio1", "5g", "EHT160", RadioEdit{Radio: "radio1", Htmode: "EHT320"}, ""},
		{"5g already on it", "radio1", "5g", "EHT320", RadioEdit{Radio: "radio1", Channel: "44", Htmode: "EHT320"}, ""},
		{"2g", "radio1", "2g", "EHT40", RadioEdit{Radio: "radio1", Htmode: "EHT320"}, ""},
		{"no band", "radio1", "", "EHT160", RadioEdit{Radio: "radio1", Htmode: "EHT320"}, ""},
		{"6g", "radio1", "6g", "EHT160", RadioEdit{Radio: "radio1", Htmode: "EHT320"},
			"uci set wireless.radio1.htmode=EHT320\nuci commit wireless\nwifi reload radio1"},
		{"5g at 160", "radio1", "5g", "EHT80", RadioEdit{Radio: "radio1", Htmode: "EHT160"},
			"uci set wireless.radio1.htmode=EHT160\nuci commit wireless\nwifi reload radio1"},
		{"2g on a 5g mode", "radio1", "2g", "HE20", RadioEdit{Radio: "radio1", Htmode: "VHT80"},
			"uci set wireless.radio1.htmode=VHT80\nuci commit wireless\nwifi reload radio1"},
		{"5g already on it, other field", "radio1", "5g", "EHT320", RadioEdit{Radio: "radio1", TxPower: 20},
			"uci set wireless.radio1.txpower=20\nuci commit wireless\nwifi reload radio1"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			log := fakeWifiRouter(t, fakeWifiRadio{
				name: c.radio, band: c.band, channel: "36", htmode: c.htmode,
				section: "default_radio1", ifname: "phy1-ap0", ssid: "Casa",
			})
			_, rolledBack, err := SetWifiRadio(c.edit)
			got := log()
			t.Logf("band %q %s, edit %+v: err=%v rolledBack=%v\n%s", c.band, c.htmode, c.edit, err, rolledBack, got)
			if c.want == "" {
				if err == nil || !strings.Contains(err.Error(), "6 GHz") {
					t.Fatalf("err = %v, want a refusal that names 6 GHz", err)
				}
				if rolledBack {
					t.Fatal("a refused mode was reported as rolled back: nothing was applied")
				}
				if got != "" {
					t.Fatalf("a refused mode wrote to the router:\n%s", got)
				}
				return
			}
			if err != nil || rolledBack {
				t.Fatalf("SetWifiRadio: err=%v rolledBack=%v", err, rolledBack)
			}
			if got != c.want {
				t.Fatalf("writes:\n%s\nwant:\n%s", got, c.want)
			}
		})
	}
}

// The quick recommendation has no 6 GHz channel list, so on a 6 GHz radio it
// keeps the channel in use instead of answering with a 5 GHz number.
func TestRecommendOnSixGHzKeepsTheChannel(t *testing.T) {
	if c := chanCandidates("6g", 160, 37); len(c) != 0 {
		t.Errorf("chanCandidates(6g) = %v, want none: those are 5 GHz channels", c)
	}
	for _, width := range []int{20, 40, 80, 160, 320} {
		for _, scanComplete := range []bool{true, false} {
			// The channel in use is as busy as it gets, and nothing else was
			// heard: the case where a move is most tempting.
			loads := []ChanLoad{{Channel: 37, Utilization: 95, Neighbors: 6}}
			sug, reason := recommendChannel(loads, 37, width, "6g", "EHT160", scanComplete)
			if sug.Channel != 37 || sug.Width != width || sug.Htmode != "EHT160" {
				t.Errorf("width %d scan %v: suggestion = %+v, want channel 37 kept as it is", width, scanComplete, sug)
			}
			if reason != "current_ok" || sug.Reason != "current_ok" || sug.Confidence != "low" {
				t.Errorf("width %d scan %v: reason=%q confidence=%q, want current_ok/low", width, scanComplete, reason, sug.Confidence)
			}
		}
	}
}

// The 2.4 and 5 GHz candidate lists are what they were, row by row. A radio
// that reports no band keeps the 5 GHz list it always got.
func TestChanCandidatesOtherBandsUnchanged(t *testing.T) {
	cases := []struct {
		band           string
		width, current int
		want           string
	}{
		{"2g", 20, 6, "1,6,11"},
		{"2g", 40, 3, "1,6,11"},
		{"5g", 20, 36, "36,37,38,39,40,41,42,43,44,45,46,47,48,49,50,51,149,150,151,152,153,154,155,156,157,158,159,160,161,162,163,164,165"},
		{"5g", 40, 36, "36,38,40,42,44,46,48,50,149,151,153,155,157,159,161,163,165"},
		{"5g", 80, 36, "36,40,44,48,149,153,157,161,165"},
		{"5g", 160, 36, "36,44,149,157,165"},
		{"5g", 80, 100, "36,40,44,48,149,153,157,161,165,100"},
		{"5g", 160, 52, "36,44,149,157,165,52"},
		{"", 80, 36, "36,40,44,48,149,153,157,161,165"},
	}
	for _, c := range cases {
		if got := strings.Join(ints(chanCandidates(c.band, c.width, c.current)), ","); got != c.want {
			t.Errorf("chanCandidates(%q, %d, %d) = %s, want %s", c.band, c.width, c.current, got, c.want)
		}
	}
}
