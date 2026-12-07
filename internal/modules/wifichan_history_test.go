package modules

import (
	"os"
	"testing"
	"time"

	"github.com/gnacho/netgrip/internal/ubus"
)

func useTempChanHistory(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	old := wifiChanHistoryPath
	wifiChanHistoryPath = dir + "/wifichan-history.json"
	t.Cleanup(func() { wifiChanHistoryPath = old })
}

func TestRecordWifiChanMoveKeepsNewest(t *testing.T) {
	useTempChanHistory(t)
	for i := 0; i < wifiChanHistoryMax+5; i++ {
		if err := recordWifiChanMove(WifiChanMove{Radio: "radio0", ToChannel: 36 + i, Reason: "manual"}); err != nil {
			t.Fatal(err)
		}
	}
	moves := RecentWifiChanMoves()
	if len(moves) != wifiChanHistoryMax {
		t.Fatalf("history = %d entries, want %d", len(moves), wifiChanHistoryMax)
	}
	if moves[0].ToChannel != 36+wifiChanHistoryMax+4 {
		t.Fatalf("newest first expected, got %+v", moves[0])
	}
	if moves[0].At == 0 {
		t.Fatal("timestamp not filled")
	}
}

func TestWifiChanAutoCooldown(t *testing.T) {
	useTempChanHistory(t)
	now := time.Now()

	if allowed, _ := wifiChanAutoAllowed("radio0", now); !allowed {
		t.Fatal("no history must allow the first automatic move")
	}

	if err := recordWifiChanMove(WifiChanMove{Radio: "radio0", ToChannel: 100, Reason: "manual", At: now.Add(-time.Minute).Unix()}); err != nil {
		t.Fatal(err)
	}
	if allowed, last := wifiChanAutoAllowed("radio0", now); allowed {
		t.Fatalf("a move one minute ago must block the next one: %+v", last)
	}

	// A rolled back move does not hold: the radio is where it was.
	useTempChanHistory(t)
	if err := recordWifiChanMove(WifiChanMove{Radio: "radio0", ToChannel: 100, Reason: "auto", RolledBack: true, At: now.Add(-time.Minute).Unix()}); err != nil {
		t.Fatal(err)
	}
	if allowed, _ := wifiChanAutoAllowed("radio0", now); !allowed {
		t.Fatal("a rolled back move must not block the next attempt")
	}

	// Another radio is independent.
	useTempChanHistory(t)
	if err := recordWifiChanMove(WifiChanMove{Radio: "radio1", ToChannel: 44, Reason: "manual", At: now.Unix()}); err != nil {
		t.Fatal(err)
	}
	if allowed, _ := wifiChanAutoAllowed("radio0", now); !allowed {
		t.Fatal("radio0 must not be blocked by a move on radio1")
	}

	// Old enough: allowed again.
	useTempChanHistory(t)
	if err := recordWifiChanMove(WifiChanMove{Radio: "radio0", ToChannel: 100, Reason: "auto", At: now.Add(-wifiChanAutoCooldown - time.Minute).Unix()}); err != nil {
		t.Fatal(err)
	}
	if allowed, _ := wifiChanAutoAllowed("radio0", now); !allowed {
		t.Fatal("a move older than the cooldown must not block")
	}
}

func TestWifiChanHistorySurvivesGarbage(t *testing.T) {
	dir := t.TempDir()
	old := wifiChanHistoryPath
	wifiChanHistoryPath = dir + "/wifichan-history.json"
	t.Cleanup(func() { wifiChanHistoryPath = old })
	if err := os.WriteFile(wifiChanHistoryPath, []byte("not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := RecentWifiChanMoves(); len(got) != 0 {
		t.Fatalf("garbage history = %+v, want empty", got)
	}
	if err := recordWifiChanMove(WifiChanMove{Radio: "radio0", ToChannel: 6, Reason: "manual"}); err != nil {
		t.Fatalf("recording over garbage: %v", err)
	}
	if got := RecentWifiChanMoves(); len(got) != 1 {
		t.Fatalf("history = %+v, want one entry", got)
	}
}

func TestRecordWifiChanMoveKeepsActualChannel(t *testing.T) {
	useTempChanHistory(t)
	// Requested 100 (DFS), hostapd came up on 36: the history must say both,
	// otherwise "we moved to 100" is a lie.
	if err := recordWifiChanMove(WifiChanMove{Radio: "radio0", ToChannel: 100, ActualChannel: 36, Reason: "manual"}); err != nil {
		t.Fatal(err)
	}
	moves := RecentWifiChanMoves()
	if len(moves) != 1 {
		t.Fatalf("history = %d entries, want 1", len(moves))
	}
	if moves[0].ToChannel != 100 || moves[0].ActualChannel != 36 {
		t.Fatalf("move = %+v, want to 100 landed on 36", moves[0])
	}
}

func TestLandedChannel(t *testing.T) {
	cases := []struct {
		name string
		in   *ubus.WirelessRadio
		want int
	}{
		{"nil radio", nil, 0},
		{"empty channel", &ubus.WirelessRadio{Channel: ""}, 0},
		{"auto", &ubus.WirelessRadio{Channel: "auto"}, 0},
		{"zero", &ubus.WirelessRadio{Channel: "0"}, 0},
		{"channel", &ubus.WirelessRadio{Channel: "40"}, 40},
	}
	for _, c := range cases {
		if got := landedChannel(c.in); got != c.want {
			t.Errorf("%s: landedChannel = %d, want %d", c.name, got, c.want)
		}
	}
}
