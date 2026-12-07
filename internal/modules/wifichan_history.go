package modules

import (
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/gnacho/netgrip/internal/ubus"
)

// Channel choice history (#1110). The card can suggest a channel and the
// panel can apply it, but nothing recorded what moved or why: when a radio
// changed at 3 am, the only trace was a journal line nobody kept.
//
// The history is small on purpose: the last moves, enough to answer "what did
// we change lately and did it stick", in one file under /etc/netgrip so it
// survives a reboot and a sysupgrade.
var wifiChanHistoryPath = "/etc/netgrip/wifichan-history.json"

const (
	wifiChanHistoryMax = 20
	// wifiChanAutoCooldown is how long an automatic move waits after the
	// previous one on the same radio: two suggestions in a row would restart
	// the radio twice, and every restart drops every client.
	wifiChanAutoCooldown = 10 * time.Minute
)

// WifiChanMove is one applied channel change.
type WifiChanMove struct {
	Radio string `json:"radio"`
	// From* is what the radio was on before the change; zero when the panel
	// could not read it (a stopped radio, a driver that refuses iw).
	FromChannel int `json:"from_channel,omitempty"`
	FromWidth   int `json:"from_width,omitempty"`
	ToChannel   int `json:"to_channel"`
	ToWidth     int `json:"to_width,omitempty"`
	// Reason is "manual" (the user pressed apply) or "auto" (a scheduled or
	// suggested change).
	Reason string `json:"reason"`
	// ActualChannel is the channel the radio reports once the healthcheck
	// passed. It differs from ToChannel when the driver refused the request
	// (a DFS channel radar blocked, a regulatory limit) and hostapd came up
	// somewhere else: the change "worked" but not where we asked.
	ActualChannel int `json:"actual_channel,omitempty"`
	// RolledBack is true when the healthcheck failed and the previous config
	// was restored: the move that did not stick is the interesting one.
	RolledBack bool  `json:"rolled_back"`
	At         int64 `json:"at"`
}

func loadWifiChanHistory() []WifiChanMove {
	data, err := os.ReadFile(wifiChanHistoryPath)
	if err != nil {
		return nil
	}
	var moves []WifiChanMove
	if err := json.Unmarshal(data, &moves); err != nil {
		return nil
	}
	return moves
}

// recordWifiChanMove appends one move and keeps the file at wifiChanHistoryMax.
func recordWifiChanMove(m WifiChanMove) error {
	if m.At == 0 {
		m.At = time.Now().Unix()
	}
	moves := append(loadWifiChanHistory(), m)
	if len(moves) > wifiChanHistoryMax {
		moves = moves[len(moves)-wifiChanHistoryMax:]
	}
	data, err := json.MarshalIndent(moves, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(wifiChanHistoryPath, data)
}

// RecentWifiChanMoves returns the history, newest first.
func RecentWifiChanMoves() []WifiChanMove {
	moves := loadWifiChanHistory()
	out := make([]WifiChanMove, 0, len(moves))
	for i := len(moves) - 1; i >= 0; i-- {
		out = append(out, moves[i])
	}
	return out
}

// lastWifiChanMove returns the newest move for a radio.
func lastWifiChanMove(radio string) (WifiChanMove, bool) {
	moves := loadWifiChanHistory()
	for i := len(moves) - 1; i >= 0; i-- {
		if moves[i].Radio == radio {
			return moves[i], true
		}
	}
	return WifiChanMove{}, false
}

// wifiChanAutoAllowed reports whether an automatic change may run now. A
// failed (rolled back) move does not hold the next attempt: the radio is
// where it was, so trying again is not a double restart.
func wifiChanAutoAllowed(radio string, now time.Time) (bool, WifiChanMove) {
	last, ok := lastWifiChanMove(radio)
	if !ok || last.RolledBack {
		return true, last
	}
	if now.Sub(time.Unix(last.At, 0)) < wifiChanAutoCooldown {
		return false, last
	}
	return true, last
}

// ApplyWifiChanAuto is the path a scheduled or suggested change must use: it
// honours the cooldown unless forced. The manual apply from the card keeps
// calling ApplyWifiChan, which is what the user asked for.
func ApplyWifiChanAuto(radio string, channel, width int, force bool) (*ubus.WirelessRadio, bool, error) {
	if !force {
		if allowed, last := wifiChanAutoAllowed(radio, time.Now()); !allowed {
			return nil, false, fmt.Errorf("%s moved to channel %d %s ago; wait %s or force it",
				radio, last.ToChannel, time.Since(time.Unix(last.At, 0)).Round(time.Minute), wifiChanAutoCooldown)
		}
	}
	return applyWifiChan(radio, channel, width, "auto")
}
