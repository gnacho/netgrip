package modules

import (
	"fmt"
	"testing"
)

const surveyFixture = `Survey data from phy0-ap0
	frequency:			2412 MHz [in use]
	noise:				-87 dBm
	channel active time:		79249139 ms
	channel busy time:		42716927 ms
	channel receive time:		37057520 ms
	channel BSS receive time:	0 ms
	channel transmit time:		595839 ms
Survey data from phy0-ap0
	frequency:			2417 MHz
	noise:				-87 dBm
	channel active time:		0 ms
	channel busy time:		0 ms
`

const scanFixture = `BSS 00:00:5e:00:53:10(on phy0-ap0)
	last seen: 79283.884s [boottime]
	freq: 2412.0
	signal: -56.00 dBm
	SSID: HomeNet
	HT capabilities:
BSS aa:bb:cc:dd:ee:ff(on phy0-ap0)
	last seen: 10.2s [boottime]
	freq: 2417.0
	channel width: 40 MHz
	signal: -70.00 dBm
	SSID: vecino2
BSS 11:22:33:44:55:66(on phy0-ap0)
	last seen: 5.1s [boottime]
	freq: 2437.0
	signal: -80.00 dBm
	SSID: vecino6
`

func TestParseSurveyInUse(t *testing.T) {
	freq, noise, util, ok := parseSurveyInUse(surveyFixture)
	if !ok {
		t.Fatal("expected in-use survey block")
	}
	if freq != 2412 {
		t.Errorf("freq = %d, want 2412", freq)
	}
	if noise != -87 {
		t.Errorf("noise = %v, want -87", noise)
	}
	if util < 53.8 || util > 54.0 {
		t.Errorf("util = %v, want ~53.9", util)
	}
}

func TestParseSurveyInUseMissing(t *testing.T) {
	if _, _, _, ok := parseSurveyInUse(""); ok {
		t.Fatal("empty output must not parse")
	}
	if _, _, _, ok := parseSurveyInUse("Survey data from phy0\n\tfrequency: 2412 MHz\n"); ok {
		t.Fatal("block without [in use] must not parse")
	}
}

func TestParseScanNeighbors(t *testing.T) {
	ns, ok := parseScanNeighbors(scanFixture)
	if !ok {
		t.Fatal("expected neighbors")
	}
	if len(ns) != 3 {
		t.Fatalf("got %d neighbors, want 3", len(ns))
	}
	if ns[0].BSSID != "00:00:5e:00:53:10" || ns[0].Channel != 1 || ns[0].SSID != "HomeNet" {
		t.Errorf("n0 = %+v", ns[0])
	}
	if ns[1].Channel != 2 || ns[1].Width != 40 {
		t.Errorf("n1 = %+v, want ch2 width40", ns[1])
	}
	if ns[2].Channel != 6 || ns[2].Width != 20 {
		t.Errorf("n2 = %+v, want ch6 width20 (default)", ns[2])
	}
	if _, ok := parseScanNeighbors(""); ok {
		t.Fatal("empty scan must report ok=false")
	}
}

func TestFreqToChannel(t *testing.T) {
	cases := map[int]int{2412: 1, 2437: 6, 2462: 11, 2484: 14, 5180: 36, 5200: 40, 5240: 48, 5745: 149, 5975: 5, 6115: 33}
	for freq, want := range cases {
		if got := freqToChannel(freq); got != want {
			t.Errorf("freqToChannel(%d) = %d, want %d", freq, got, want)
		}
	}
	if got := freqToChannel(1000); got != 0 {
		t.Errorf("unknown freq = %d, want 0", got)
	}
}

// A radio left on channel "auto" is a normal OpenWrt setup and has no number
// in ubus: the probe must resolve it from the live survey instead of dropping
// the radio, which turned the page into "no radios active".
func TestRadioChannelResolvesAutoFromSurvey(t *testing.T) {
	cases := []struct {
		name       string
		config     string
		surveyFreq int
		surveyOK   bool
		want       int
	}{
		{"fixed config wins", "36", 5180, true, 36},
		{"auto at 2.4 GHz", "auto", 2412, true, 1},
		{"auto at 5 GHz", "auto", 5500, true, 100},
		{"auto at 6 GHz", "auto", 5975, true, 5},
		{"auto without survey", "auto", 0, false, 0},
		{"empty config without survey", "", 0, false, 0},
	}
	for _, c := range cases {
		if got := radioChannel(c.config, c.surveyFreq, c.surveyOK); got != c.want {
			t.Errorf("%s: radioChannel(%q, %d, %v) = %d, want %d", c.name, c.config, c.surveyFreq, c.surveyOK, got, c.want)
		}
	}
}

// The old quick engine and the plan scored the same radio differently; the
// suggestion now comes from the plan itself (#1671).
func TestSuggestionComesFromThePlan(t *testing.T) {
	radio := WifiChanRadio{Radio: "radio0", Band: "2g", Channel: 6, Width: 20, Htmode: "HE20", Utilization: 80, ScanComplete: true}
	for i := 0; i < 4; i++ {
		radio.Neighbors = append(radio.Neighbors, WifiChanNeighbor{Channel: 6, Freq: 2437, Signal: -55})
	}
	plan := buildChannelPlan(radio)
	if plan == nil {
		t.Fatal("no plan")
	}
	sug := suggestionFromPlan(plan, radio.Channel, radio.Htmode)
	if sug.Channel != plan.Recommended || sug.Reason != plan.Reason || sug.Confidence != plan.Confidence || sug.Width != plan.Width {
		t.Fatalf("suggestion %+v does not match plan %+v", sug, plan)
	}
	if sug.Channel != 1 && sug.Channel != 11 {
		t.Errorf("suggestion = ch%d, want a free preferred channel", sug.Channel)
	}
	if sug.Reason != "less_congested" || sug.Confidence != "high" {
		t.Errorf("reason=%q confidence=%q, want less_congested/high", sug.Reason, sug.Confidence)
	}
}

func TestSuggestionKeepsCurrentWhenPlanHasNoVerdict(t *testing.T) {
	// A channel the band cannot read gives no recommendation (0): the card
	// keeps the current channel instead of showing channel 0.
	plan := &ChannelPlan{Channel: 36, Width: 80, Recommended: 0, Reason: "no_data", Confidence: "low"}
	sug := suggestionFromPlan(plan, 36, "HE80")
	if sug.Channel != 36 || sug.Width != 80 || sug.Htmode != "HE80" {
		t.Fatalf("suggestion = %+v, want the current channel kept", sug)
	}
}

func TestSuggestionWidthFollowsThePlan(t *testing.T) {
	for _, width := range []int{20, 40, 80} {
		radio := WifiChanRadio{Band: "5g", Channel: 36, Width: width, Htmode: fmt.Sprintf("HE%d", width), ScanComplete: true}
		plan := buildChannelPlan(radio)
		if plan == nil {
			t.Fatalf("width %d: no plan", width)
		}
		sug := suggestionFromPlan(plan, radio.Channel, radio.Htmode)
		if sug.Width != width || sug.Htmode != radio.Htmode {
			t.Errorf("width %d: suggestion = %+v", width, sug)
		}
	}
}

func TestHtmodeWidth(t *testing.T) {
	if htmodeWidth("HE80") != 80 || htmodeWidth("VHT40") != 40 || htmodeWidth("") != 20 {
		t.Error("htmodeWidth mismatch")
	}
}

// A signal can drop in the middle of a scan and leave a key without a value
// ("freq:", "signal: "). Go's Field indexing would panic on that line.
func TestParseScanNeighborsToleratesEmptyFields(t *testing.T) {
	fixture := "BSS aa:bb:cc:dd:ee:ff(on wlan0)\n" +
		"\tfreq:\n" +
		"\tsignal: \n" +
		"\tchannel width: \n" +
		"\tSSID: test\n"

	// A panic here fails the test with a stack trace, which is the signal.
	got, ok := parseScanNeighbors(fixture)
	if ok || len(got) != 0 {
		t.Fatalf("an unusable BSS must be dropped, got %+v ok=%v", got, ok)
	}
}

// A well-formed block with an empty optional field must keep the values it
// does carry.
func TestParseScanNeighborsKeepsKnownValues(t *testing.T) {
	fixture := "BSS aa:bb:cc:dd:ee:ff(on wlan0)\n" +
		"\tfreq: 2412\n" +
		"\tsignal: \n" +
		"\tchannel width: \n" +
		"\tSSID: casa\n"

	got, ok := parseScanNeighbors(fixture)
	if !ok || len(got) != 1 {
		t.Fatalf("want one neighbour, got %+v ok=%v", got, ok)
	}
	if got[0].Channel != 1 || got[0].Width != 20 || got[0].SSID != "casa" {
		t.Fatalf("unexpected neighbour: %+v", got[0])
	}
}

// Newer iw prints "* channel width:" inside a BSS, so the real width of every
// neighbour was lost (#1671).
func TestParseScanNeighborsReadsStarredChannelWidth(t *testing.T) {
	fixture := "BSS aa:bb:cc:dd:ee:ff(on phy0-ap0)\n" +
		"\tfreq: 5180\n" +
		"\tsignal: -60.00 dBm\n" +
		"\t* channel width: 80 MHz (80 MHz offset)\n" +
		"\tSSID: vecino\n"
	got, ok := parseScanNeighbors(fixture)
	if !ok || len(got) != 1 || got[0].Width != 80 || got[0].Channel != 36 {
		t.Fatalf("got %+v ok=%v, want width 80 on channel 36", got, ok)
	}
}

// "BSS Load:" is an indented line inside the block; splitting on the bare
// text "BSS " cut the block in two (#1671).
func TestParseScanNeighborsDoesNotSplitOnBSSLoad(t *testing.T) {
	fixture := "BSS aa:bb:cc:dd:ee:01(on phy0-ap0)\n" +
		"\tfreq: 2412\n" +
		"\tsignal: -50.00 dBm\n" +
		"\tSSID: first\n" +
		"\tBSS Load:\n" +
		"\t\tstation count: 7\n" +
		"\t\tchannel utilisation: 40/255\n" +
		"\t* channel width: 40 MHz (40 MHz offset)\n" +
		"BSS aa:bb:cc:dd:ee:02(on phy0-ap0)\n" +
		"\tfreq: 2437\n" +
		"\tsignal: -70.00 dBm\n" +
		"\tSSID: second\n"
	got, ok := parseScanNeighbors(fixture)
	if !ok || len(got) != 2 {
		t.Fatalf("got %d neighbours (%+v), want 2", len(got), got)
	}
	if got[0].SSID != "first" || got[0].Channel != 1 || got[0].Width != 40 || got[1].SSID != "second" || got[1].Channel != 6 {
		t.Fatalf("parsed %+v", got)
	}
}

func TestFreqBand(t *testing.T) {
	cases := map[int]string{2412: "2g", 2484: "2g", 5180: "5g", 5895: "5g", 5955: "6g", 6135: "6g", 7115: "6g", 1000: ""}
	for freq, want := range cases {
		if got := freqBand(freq); got != want {
			t.Errorf("freqBand(%d) = %q, want %q", freq, got, want)
		}
	}
}
