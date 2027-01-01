package modules

import (
	"strings"
	"testing"
)

const allowedMAC = "aa:aa:aa:aa:aa:21"

// A network that only admits the devices on its list keeps that list whatever
// is blocked or unblocked in the panel.
func TestBlockingLeavesAnAllowListAlone(t *testing.T) {
	const otherMAC = "aa:aa:aa:aa:aa:22"
	const allowIface = "wireless.private=wifi-iface\nwireless.private.device='radio0'\nwireless.private.mode='ap'\n" +
		"wireless.private.ssid='Private'\nwireless.private.macfilter='allow'\nwireless.private.maclist='" + allowedMAC + "'\n"
	for name, tc := range map[string]struct {
		mac     string
		blocked bool
		refused bool
	}{
		"block one on the list":     {allowedMAC, true, true},
		"block one not on the list": {otherMAC, true, false},
		"unblock one on the list":   {allowedMAC, false, false},
	} {
		for how, run := range map[string]func(string, bool) error{
			"client": func(mac string, blocked bool) error {
				_, _, err := SetClientBlocked(mac, "wifi", "", blocked)
				return err
			},
			"parental": applyParentalWifi,
		} {
			t.Run(how+" "+name, func(t *testing.T) {
				e := newSuspendEnv(t)
				writeToolFile(t, e.conf, "wireless", suspendWireless+allowIface)

				if err := run(tc.mac, tc.blocked); (err != nil) != tc.refused {
					t.Fatalf("err = %v, want refused = %v", err, tc.refused)
				}

				got := e.read(e.conf, "wireless")
				if !strings.Contains(got, "wireless.private.macfilter='allow'") ||
					!strings.Contains(got, "wireless.private.maclist='"+allowedMAC+"'") {
					t.Errorf("the allow list changed:\n%s", got)
				}
				denied := strings.Contains(uciGet("wireless.wifi0.maclist"), tc.mac)
				if want := tc.blocked && !tc.refused; denied != want {
					t.Errorf("on the deny list of the other network = %v, want %v", denied, want)
				}
			})
		}
	}
}
