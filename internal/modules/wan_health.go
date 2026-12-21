package modules

import (
	"time"

	"github.com/gnacho/netgrip/internal/ubus"
)

// Health of an uplink after a change, which is a different question from "did
// uci accept it". A wrong PPPoE password applies cleanly and leaves the WAN
// down, and the confirm window never notices because the operator is still
// connected over the LAN (#1330).
type WANLink struct {
	// Up is the definition of a working uplink used here: netifd says the
	// interface is present and up, AND it has an IPv4 address.
	//
	// The address is the part that does the work. A PPPoE interface with the
	// wrong password reports up while pppd retries, and a DHCP client is up
	// with no lease, so "up" on its own would accept exactly the failures
	// this exists to catch.
	Up bool `json:"up"`
	// Gateway is the next hop netifd installed, kept for the log: "up, via
	// 10.0.0.1" is a far more useful line than "up".
	Gateway string `json:"gateway,omitempty"`
}

// Healthy is deliberately just Up.
//
// It used to also require the default gateway to answer a ping, and that was
// wrong in the worst direction (#1368): plenty of ISP next hops drop ICMP, so
// on those lines the probe could never report healthy, the window reached its
// deadline and the router rolled back a WAN change that worked. A silent
// gateway is not evidence of a broken link. Reverting a working config is a
// worse failure than keeping a broken one, so the check only acts on evidence
// it can trust.
func (l WANLink) Healthy() bool { return l.Up }

// wanLinkStatus is the read, a var so tests do not need a router. It goes
// through the same backend as every other uplink read in the panel, which
// already resolves which interface the uplink is - the section is not always
// called "wan".
var wanLinkStatus = func() (*ubus.WanStatus, error) { return ubus.DefaultBackend.WanStatus() }

// ProbeWANLink reads the uplink state.
func ProbeWANLink() WANLink {
	st, err := wanLinkStatus()
	if err != nil || st == nil {
		// Not knowing must never read as healthy: the window would be kept
		// on no evidence at all.
		return WANLink{}
	}
	return WANLink{
		Up:      st.Present && st.Up && len(st.IPv4) > 0,
		Gateway: st.Gateway,
	}
}

// WANHealthWindow is how long a proto is given to come up.
//
// A flat window is wrong in both directions: three minutes is a long time to
// watch a countdown for a DHCP lease that either arrives at once or never,
// and thirty seconds calls a slow PPPoE session dead while it is still
// authenticating. Probing too early is not a theoretical worry - #819 rolled
// back healthy mode changes for exactly that reason.
func WANHealthWindow(proto string) time.Duration {
	if proto == "pppoe" {
		// LCP, PAP/CHAP and IPCP all have to finish, and a slow BRAS takes
		// its time. Measured against the ISP this is developed on, a good
		// session comes up in 6-12 s; the window is wide enough that a slow
		// one is not called dead.
		return 45 * time.Second
	}
	// DHCP and static: the address is either there within a few seconds or
	// something is wrong.
	return 20 * time.Second
}
