package modules

import (
	"fmt"
	"net"
	"net/netip"
	"strings"

	"github.com/gnacho/netgrip/internal/executor"
)

// Where a WireGuard client sends its traffic, expressed as a mode instead of a
// raw AllowedIPs list. The mode is how the operator thinks about it, and how
// the panel builds the client profile.
//
//   - full:  the client sends everything (0.0.0.0/0, ::/0) through the router.
//   - lan:   only this router's LAN subnet goes through the tunnel.
//   - split: exactly the networks given, nothing implied.
//
// The mode is a CLIENT-side concept and it belongs in the client profile. A
// peer section in UCI is a SERVER peer: its allowed_ips is the list of sources
// the server accepts from that key, and with route_allowed_ips it is also the
// list of networks the router routes INTO the tunnel. Writing 0.0.0.0/0 there
// made OpenWrt install the peer as the router's own default route, so the
// gateway lost its uplink the moment a "full" peer was added (#1318). A server
// peer only needs the client's tunnel address.
//
// Because every mode now stores the same allowed_ips (the tunnel address), the
// mode cannot be inferred back from it: it is stored next to the peer in
// netgrip_routing, with the split networks in netgrip_routing_nets. Peers
// written by older versions have neither, and for those the mode is still
// inferred from the list.

const (
	wgRouteFull  = "full"
	wgRouteLAN   = "lan"
	wgRouteSplit = "split"

	// wgRoutingOption and wgRoutingNetsOption are the UCI options that keep
	// the operator's choice, in the netgrip_ namespace already used by
	// netgrip_admin so a stock OpenWrt tool ignores them.
	wgRoutingOption     = "netgrip_routing"
	wgRoutingNetsOption = "netgrip_routing_nets"
)

// wgRoutingOf is the mode of a peer: the stored choice when there is one, and
// the inference from allowed_ips for peers written before the mode was stored.
func wgRoutingOf(stored string, allowed []string, routeAll bool) string {
	if validWGRouting(stored) {
		return stored
	}
	return wgRoutingInferred(allowed, routeAll)
}

// wgRoutingInferred guesses the mode from what is on disk. It is only right
// for peers written by the versions that encoded the mode in allowed_ips.
func wgRoutingInferred(allowed []string, routeAll bool) string {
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

// wgClientNetworks builds the AllowedIPs of the CLIENT profile for a mode. The
// LAN subnet is passed in: the module cannot guess it without reading UCI, and
// the caller already has the bridge address.
func wgClientNetworks(mode, lanCIDR string, networks []string) []string {
	switch mode {
	case wgRouteFull:
		return []string{"0.0.0.0/0", "::/0"}
	case wgRouteLAN:
		if lanCIDR == "" {
			return nil
		}
		return []string{lanCIDR}
	case wgRouteSplit:
		var out []string
		for _, n := range networks {
			if n = strings.TrimSpace(n); n != "" {
				out = append(out, n)
			}
		}
		return out
	default:
		return nil
	}
}

// wgClientAllowedIPs renders the AllowedIPs line of a client profile for a
// stored mode. LAN mode reads the subnet here because the profile is built
// long after the peer was created and the LAN may have moved since.
func wgClientAllowedIPs(mode string, networks []string) string {
	lan := ""
	if mode == wgRouteLAN {
		lan = lanCIDR()
	}
	nets := wgClientNetworks(mode, lan, networks)
	if len(nets) == 0 {
		return ""
	}
	return strings.Join(nets, ", ")
}

// wgIsDefaultRoute reports whether an allowed_ips entry is a default route.
// Those belong in the client profile, never in a server peer: OpenWrt turns
// them into the router's own default route (#1318).
func wgIsDefaultRoute(cidr string) bool {
	switch strings.TrimSpace(cidr) {
	case "0.0.0.0/0", "::/0":
		return true
	}
	return false
}

// wgHasDefaultRoute reports whether a list carries a default route.
func wgHasDefaultRoute(ips []string) bool {
	for _, ip := range ips {
		if wgIsDefaultRoute(ip) {
			return true
		}
	}
	return false
}

// wgTunnelAddress is the address the client holds inside the tunnel: the first
// single-host entry of a server peer's allowed_ips. Peers written by older
// versions in "full" mode have 0.0.0.0/0 there and no tunnel address at all,
// which is why this returns "" instead of guessing: the caller assigns a fresh
// one from the interface subnet.
func wgTunnelAddress(allowed []string) string {
	for _, a := range allowed {
		a = strings.TrimSpace(a)
		if wgIsDefaultRoute(a) {
			continue
		}
		if strings.HasSuffix(a, "/32") || strings.HasSuffix(a, "/128") {
			return a
		}
	}
	// Written by hand or by LuCI without the /32, or with the mask of the
	// tunnel: it still names the one address the client holds.
	for _, a := range allowed {
		if p, ok := wgHostEntry(a); ok && !p.Addr().IsUnspecified() {
			return netip.PrefixFrom(p.Addr(), 32).String()
		}
		if ip, err := netip.ParseAddr(strings.TrimSpace(a)); err == nil && ip.Is6() && !ip.IsUnspecified() {
			return netip.PrefixFrom(ip, 128).String()
		}
	}
	return ""
}

// validWGRouting reports whether the mode is one of the three.
func validWGRouting(mode string) bool {
	return mode == wgRouteFull || mode == wgRouteLAN || mode == wgRouteSplit
}

// SetWGPeerRouting changes where a peer's traffic goes. It is the edit path for
// an existing peer: the key stays, only the mode changes. Split needs the
// explicit networks. The server peer keeps its tunnel address in allowed_ips
// whatever the mode is; what changes is the client profile the panel hands out.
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

	switch mode {
	case wgRouteLAN:
		if lanCIDR() == "" {
			return probe, false, fmt.Errorf("the LAN address could not be read")
		}
	case wgRouteSplit:
		for _, n := range networks {
			if _, _, err := net.ParseCIDR(strings.TrimSpace(n)); err != nil {
				return probe, false, fmt.Errorf("invalid network %q", n)
			}
		}
		if len(networks) == 0 {
			return probe, false, fmt.Errorf("split routing needs at least one network")
		}
	}

	// A peer written in the old "full" mode has 0.0.0.0/0 where its tunnel
	// address should be, so it gets a fresh one from the interface subnet.
	address := wgTunnelAddress(target.AllowedIPs)
	if address == "" {
		// The peer's own entries do not count as taken: it may already hold
		// the address, written without the /32 wgTunnelAddress looks for.
		others := *probe
		others.Peers = nil
		for _, p := range probe.Peers {
			if p.Section != target.Section {
				others.Peers = append(others.Peers, p)
			}
		}
		var err error
		if address, err = nextWGAddress(&others); err != nil {
			return probe, false, err
		}
	}
	ips := []string{address}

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
	ops = append(ops, wgRoutingModeOps(base, mode, networks)...)
	ops = append(ops, executor.Op{Kind: "uci_commit", Args: []string{"network"}})
	ops = append(ops, wgRestartIfaceOps()...)
	rolledBack, err := wgApply(ops, snap, "", func() bool { return true })
	return ProbeWG(), rolledBack, err
}

// wgRoutingModeOps stores the operator's choice next to the peer. The split
// networks are rewritten from scratch (uci_delete first) so switching away
// from split does not leave the old list behind, which would come back the
// next time the peer was set to split again.
func wgRoutingModeOps(base, mode string, networks []string) []executor.Op {
	ops := []executor.Op{
		{Kind: "uci_delete", Args: []string{base + "." + wgRoutingNetsOption}},
		{Kind: "uci_set", Args: []string{base + "." + wgRoutingOption, mode}},
	}
	if mode != wgRouteSplit {
		return ops
	}
	for _, n := range networks {
		if n = strings.TrimSpace(n); n != "" {
			ops = append(ops, executor.Op{Kind: "uci_add_list", Args: []string{base + "." + wgRoutingNetsOption, n}})
		}
	}
	return ops
}

// lanCIDR is the router's LAN subnet in CIDR form, the one LAN-mode peers are
// allowed to reach.
func lanCIDR() string {
	return subnetCIDR(uciGet("network.lan.ipaddr"), uciGet("network.lan.netmask"))
}
