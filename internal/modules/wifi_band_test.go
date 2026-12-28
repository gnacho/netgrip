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

// 6 GHz is planned with its own blocks; the channel numbers overlap 5 GHz
// numbers, so a 6 GHz plan must never be answered with the 5 GHz table
// (#1671).
func TestRecommendOnSixGHzUsesSixGHzBlocks(t *testing.T) {
	for _, width := range []int{20, 40, 80, 160, 320} {
		radio := WifiChanRadio{Band: "6g", Channel: 37, Width: width, Htmode: "EHT160", Utilization: 95, ScanComplete: true,
			Neighbors: []WifiChanNeighbor{{Freq: 6135, Channel: 37, Signal: -50}}}
		plan := buildChannelPlan(radio)
		if plan == nil {
			t.Fatalf("width %d: 6 GHz has no plan", width)
		}
		if plan.Band != "6g" || plan.Channel != 37 {
			t.Errorf("width %d: plan band=%q channel=%d", width, plan.Band, plan.Channel)
		}
		if plan.Recommended == 0 || plan.Recommended == 37 {
			t.Errorf("width %d: recommended %d, want a quieter 6 GHz channel (37 is busy)", width, plan.Recommended)
		}
		for _, s := range plan.Scores {
			if s.Channel < 1 || s.Channel > 233 {
				t.Errorf("width %d: channel %d is not a 6 GHz channel number", width, s.Channel)
			}
		}
		if plan.Reason != "less_congested" || plan.Confidence != "high" {
			t.Errorf("width %d: reason=%q confidence=%q, want less_congested/high", width, plan.Reason, plan.Confidence)
		}
	}
}

// Unknown bands (60 GHz) are not planned with the 5 GHz or 2.4 GHz tables.
func TestUnknownBandHasNoPlan(t *testing.T) {
	if plan := buildChannelPlan(WifiChanRadio{Band: "60g", Channel: 1, Width: 2160, ScanComplete: true}); plan != nil {
		t.Fatalf("60 GHz got a plan: %+v", plan)
	}
}
