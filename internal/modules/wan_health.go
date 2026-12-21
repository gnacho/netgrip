package modules

import (
	"encoding/json"
	"time"

	"github.com/gnacho/netgrip/internal/ubus"
)

// Health of an uplink after a change, which is a different question from "did
// uci accept it". A wrong PPPoE password applies cleanly and leaves the WAN
// down, and the confirm window never notices because the operator is still
// connected over the LAN (#1330).
//
// Two signals, because either one alone lies:
//
//   - The interface is up with a layer-3 address. On its own this is not
//     enough: a static config with a wrong gateway comes up with an address
//     and routes nowhere.
//   - Something answers through it. On its own this is not enough either: a
//     stale route from the previous config can keep answering for a while
//     after the interface it belonged to went away.
type WANLink struct {
	// Up is what netifd says: the interface is up and has an address.
	Up bool `json:"up"`
	// Pending means netifd is still bringing it up. Not an answer yet, and
	// the reason the window has to be minutes and not seconds: PPPoE on a
	// cold link spends a long time here.
	Pending bool `json:"pending"`
	// Gateway is the next hop netifd installed, empty when there is none.
	Gateway string `json:"gateway,omitempty"`
	// Carries is the second signal: the gateway answered.
	Carries bool `json:"carries"`
}

// Healthy is both signals at once. Anything else is "not yet", never "broken":
// deciding something is broken is the caller's job, after its deadline.
func (l WANLink) Healthy() bool { return l.Up && l.Carries }

// wanStatus is the slice of `ubus call network.interface.<x> status` this
// needs. Declared narrow on purpose: the payload is large and the fields that
// matter here are few.
type wanStatus struct {
	Up      bool `json:"up"`
	Pending bool `json:"pending"`
	Route   []struct {
		Target  string `json:"target"`
		Mask    int    `json:"mask"`
		Nexthop string `json:"nexthop"`
	} `json:"route"`
	IPv4 []struct {
		Address string `json:"address"`
	} `json:"ipv4-address"`
}

// wanPing is the reachability probe, a var so tests do not need a network.
var wanPing = func(target string) bool {
	// One packet, one second. This runs inside a poll loop, so a slow probe
	// would be the thing that makes the loop miss its deadline.
	_, err := deadlineStdout(3*time.Second, "ping", "-c", "1", "-W", "1", target)
	return err == nil
}

// wanLinkStatus is the raw read, a var so tests can feed a payload.
var wanLinkStatus = func(iface string) ([]byte, error) {
	return deadlineOutput("ubus", "call", "network.interface."+iface, "status")
}

// ProbeWANLink reads both signals for one uplink. An empty iface means the
// active one, resolved the same way the rest of the panel resolves it - the
// section is not always called "wan".
func ProbeWANLink(iface string) WANLink {
	if iface == "" {
		iface = ubus.ActiveWANInterfaceName()
	}
	raw, err := wanLinkStatus(iface)
	if err != nil {
		return WANLink{}
	}
	var st wanStatus
	if err := json.Unmarshal(raw, &st); err != nil {
		return WANLink{}
	}
	link := WANLink{Up: st.Up && len(st.IPv4) > 0, Pending: st.Pending}
	link.Gateway = defaultNexthop(st)
	// No point pinging when netifd says there is nothing to ping through:
	// the answer would come from a leftover route and mean nothing.
	if link.Up && link.Gateway != "" {
		link.Carries = wanPing(link.Gateway)
	}
	return link
}

// defaultNexthop is the gateway of the default route, which is the only route
// that proves this interface is the way out. A route to the local subnet
// always exists and says nothing.
func defaultNexthop(st wanStatus) string {
	for _, r := range st.Route {
		if r.Mask == 0 && r.Nexthop != "" && (r.Target == "0.0.0.0" || r.Target == "::") {
			return r.Nexthop
		}
	}
	return ""
}
