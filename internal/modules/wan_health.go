package modules

import (
	"time"

	"github.com/gnacho/netgrip/internal/ubus"
)

// Health check of the uplink after a WAN change (#1330, third part).
//
// The confirm window cannot catch this one. It asks "can the operator still
// reach the panel", and a wrong PPPoE password, a static address on the wrong
// subnet or a VLAN tag the ISP does not expect leave the LAN untouched: the
// browser reconnects, the operator confirms, and the router keeps a
// configuration that has no internet behind it. The panel reported "applied"
// and was telling the truth about the part it was looking at.
//
// So the uplink is checked directly, and only against the state it was in
// before the change: a link that was already down cannot be made worse by
// failing to come up, and reverting there would undo the very change that was
// meant to fix it. That asymmetry is what keeps this from firing on the
// router being set up with no cable in the WAN port yet.
const (
	// wanHealthStep is how often the interface is asked. netifd answers from
	// its own state, so this is cheap, and a short step is what makes a fast
	// DHCP lease return the request quickly instead of sitting out the
	// whole window.
	wanHealthStep = 1 * time.Second
	// wanHealthWindowFast covers DHCP and static: the address is either
	// there within a few seconds or something is wrong.
	wanHealthWindowFast = 20 * time.Second
	// wanHealthWindowPPPoE covers PPPoE, where LCP, PAP/CHAP and IPCP all
	// have to finish and a slow BRAS takes its time. Measured on the ISP
	// this is developed against, a good session comes up in 6-12 s; the
	// window is wide enough that a slow one is not called dead.
	wanHealthWindowPPPoE = 45 * time.Second
)

// Seams for the test: the uplink read and the wait. Vars rather than
// parameters of ApplyWANConfig because the caller has no business choosing
// either one, and a 45 s window is not something a unit test can sit through.
var (
	wanStatusFn    = func() (*ubus.WanStatus, error) { return ubus.DefaultBackend.WanStatus() }
	wanHealthSleep = time.Sleep
)

// wanHealthWindow is how long the proto is given to come up.
func wanHealthWindow(proto string) time.Duration {
	if proto == "pppoe" {
		return wanHealthWindowPPPoE
	}
	return wanHealthWindowFast
}

// WANIsUp is the definition of a working uplink used by the check: netifd
// says the interface is up and it has an IPv4 address.
//
// The address is the part that matters. A PPPoE interface with the wrong
// password reports up while pppd retries, and a DHCP client is up with no
// lease, so "up" on its own would accept exactly the failures this is for.
// IPv6-only uplinks are out of scope here: the panel's WAN form configures an
// IPv4 proto, and an IPv4 check is what it can honestly verify.
func WANIsUp(st *ubus.WanStatus) bool {
	return st != nil && st.Present && st.Up && len(st.IPv4) > 0
}

// awaitWANUp polls until the uplink is up or the window runs out. The status
// func and the clock are parameters so the test does not need a router.
//
// It checks once before waiting: a change that keeps the session alive (a new
// MTU, a DNS server) is already up when this is called, and that case should
// not cost a second.
func awaitWANUp(status func() (*ubus.WanStatus, error), window, step time.Duration, sleep func(time.Duration)) bool {
	for waited := time.Duration(0); ; waited += step {
		if st, err := status(); err == nil && WANIsUp(st) {
			return true
		}
		if waited >= window {
			return false
		}
		sleep(step)
	}
}
