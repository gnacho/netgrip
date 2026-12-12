package modules

import (
	"fmt"
	"net"
	"strings"

	"github.com/gnacho/netgrip/internal/executor"
)

// Where a WireGuard peer goes through the tunnel, expressed as a mode instead
// of a raw allowed_ips list. The list on disk is the truth; the mode is how the
// operator thinks about it, and how the panel builds the list.
//
//   - full:  the peer sends everything (0.0.0.0/0, ::/0) through the router.
//   - lan:   only this router's LAN subnet is reachable through the tunnel.
//   - split: exactly the networks given, nothing implied.
//
// A peer here is a server peer: allowed_ips is what the server accepts from
// that key and routes back. The mode keeps the common cases one click and
// leaves the list editable for the rest.

const (
	wgRouteFull  = "full"
	wgRouteLAN   = "lan"
	wgRouteSplit = "split"
)

// wgRoutingOf reads the mode back from what is stored, so an edit shows the
// truth and not a remembered choice.
func wgRoutingOf(allowed []string, routeAll bool) string {
	if len(allowed) == 0 {
		return wgRouteSplit
	}
	hasV4, hasV6 := false, false
	for _, a := range allowed {
		switch strings.TrimSpace(a) {
		case "0.0.0.0/0":
			hasV4 = true
		case "::/0":
			hasV6 = true
		}
	}
	if hasV4 && hasV6 {
		return wgRouteFull
	}
	if !routeAll {
		// Traffic does not route back through the tunnel: the peer only
		// reaches what it is given, which is the split case by definition.
		return wgRouteSplit
	}
	// Routed, and not everything: a single private range is how LAN mode is
	// stored. Anything else is a custom split, because guessing "LAN" from a
	// private range that is not this router's would be a lie.
	if len(allowed) == 1 && isPrivateCIDR(allowed[0]) {
		return wgRouteLAN
	}
	return wgRouteSplit
}

// isPrivateCIDR reports whether the entry is an RFC1918 range.
func isPrivateCIDR(cidr string) bool {
	_, network, err := net.ParseCIDR(cidr)
	if err != nil || network.IP.To4() == nil {
		return false
	}
	ip := network.IP.To4()
	return ip[0] == 10 ||
		(ip[0] == 172 && ip[1] >= 16 && ip[1] <= 31) ||
		(ip[0] == 192 && ip[1] == 168)
}

// wgRoutingIPs builds the allowed_ips list for a mode. The LAN subnet is passed
// in: the module cannot guess it without reading UCI, and the caller already
// has the bridge address.
func wgRoutingIPs(mode, lanCIDR string) []string {
	switch mode {
	case wgRouteFull:
		return []string{"0.0.0.0/0", "::/0"}
	case wgRouteLAN:
		if lanCIDR == "" {
			return nil
		}
		return []string{lanCIDR}
	default:
		return nil
	}
}

// validWGRouting reports whether the mode is one of the three.
func validWGRouting(mode string) bool {
	return mode == wgRouteFull || mode == wgRouteLAN || mode == wgRouteSplit
}

// SetWGPeerRouting rewrites allowed_ips and route_allowed_ips for one peer.
// It is the edit path for an existing peer: the key stays, only where its
// traffic goes changes. Split needs the explicit networks.
func SetWGPeerRouting(pubkey, mode string, networks []string) (*WGProbe, bool, error) {
	if !validWGRouting(mode) {
		return ProbeWG(), false, fmt.Errorf("invalid routing mode %q", mode)
	}
	probe := ProbeWG()
	if probe.ManagedBy == wgManagedGL {
		return probe, false, wgGLManagedError
	}
	var target *WGPeer
	for i := range probe.Peers {
		if probe.Peers[i].PublicKey == pubkey {
			target = &probe.Peers[i]
			break
		}
	}
	if target == nil {
		return probe, false, fmt.Errorf("peer not found")
	}

	var ips []string
	switch mode {
	case wgRouteFull:
		ips = wgRoutingIPs(wgRouteFull, "")
	case wgRouteLAN:
		lan := lanCIDR()
		if lan == "" {
			return probe, false, fmt.Errorf("the LAN address could not be read")
		}
		ips = wgRoutingIPs(wgRouteLAN, lan)
	default:
		for _, n := range networks {
			if _, _, err := net.ParseCIDR(strings.TrimSpace(n)); err != nil {
				return probe, false, fmt.Errorf("invalid network %q", n)
			}
		}
		if len(networks) == 0 {
			return probe, false, fmt.Errorf("split routing needs at least one network")
		}
		ips = networks
	}

	snap, err := executor.Snapshot("network")
	if err != nil {
		return probe, false, err
	}
	base := "network." + target.Section
	ops := []executor.Op{
		{Kind: "uci_delete", Args: []string{base + ".allowed_ips"}},
		{Kind: "uci_set", Args: []string{base + ".route_allowed_ips", "1"}},
	}
	for _, ip := range ips {
		ops = append(ops, executor.Op{Kind: "uci_add_list", Args: []string{base + ".allowed_ips", ip}})
	}
	ops = append(ops, executor.Op{Kind: "uci_commit", Args: []string{"network"}})
	ops = append(ops, wgRestartIfaceOps()...)
	rolledBack, err := wgApply(ops, snap, "", func() bool { return true })
	return ProbeWG(), rolledBack, err
}

// lanCIDR is the router's LAN subnet in CIDR form, the one LAN-mode peers are
// allowed to reach.
func lanCIDR() string {
	return subnetCIDR(uciGet("network.lan.ipaddr"), uciGet("network.lan.netmask"))
}
