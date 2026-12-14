package modules

import (
	"net"
	"strings"
)

// What the uplink address actually is, and what that breaks (#1222).
//
// "The internet sees a different address than the router has" has two very
// different causes with different fixes:
//
//   - the address is one of the provider's own (100.64.0.0/10, RFC 6598):
//     the provider is doing the translation (CGNAT) and nothing on the
//     customer side changes it;
//   - the address is private (RFC 1918): there is another router in front on
//     this same LAN, so this router is the one doing double NAT, and the
//     fix is to remove one of the two (bridge it, or put it in the DMZ).
//
// The panel used to call both "CGNAT", which is wrong for the second case and
// sends the owner looking at their provider for something that is in their
// own living room. This says which one it is, and states the consequence
// instead of leaving it to be discovered when a port forward does not work.

// Exposure kinds. The UI owns the wording; the server only says what is true.
const (
	ExposurePublic  = "public"  // a public address, this router holds it
	ExposureCGNAT   = "cgnat"   // 100.64.0.0/10: the provider translates
	ExposurePrivate = "private" // RFC 1918: another router in front
	ExposureUnknown = "unknown" // no address to judge
)

// WanExposure is facts about the uplink address.
type WanExposure struct {
	Kind    string `json:"kind"`
	Address string `json:"address,omitempty"`
	// PublicAddress is what the internet reports, when that check ran.
	PublicAddress string `json:"public_address,omitempty"`
	// Mismatch is set when both are known and differ.
	Mismatch bool `json:"mismatch"`
	// InboundBlocked: no port forward and no VPN server on this router can be
	// reached from outside, because the router does not hold the public
	// address. True for cgnat and private, false when the address is public.
	InboundBlocked bool `json:"inbound_blocked"`
	// Ipv4DdnsUseless: a DDNS entry on IPv4 would publish an address this
	// router does not hold, so the name would point somewhere else.
	Ipv4DdnsUseless bool `json:"ipv4_ddns_useless"`
}

// ClassifyWanAddress says which kind of address an uplink holds. Pure, and
// deliberately explicit about the ranges instead of using IsPrivate alone,
// because the whole point is to tell RFC 1918 from RFC 6598.
func ClassifyWanAddress(addr string) string {
	ip := net.ParseIP(strings.TrimSpace(addr))
	if ip == nil || ip.To4() == nil {
		return ExposureUnknown
	}
	v4 := ip.To4()
	// 100.64.0.0/10 (RFC 6598): shared address space, the provider's NAT.
	if v4[0] == 100 && v4[1] >= 64 && v4[1] <= 127 {
		return ExposureCGNAT
	}
	// RFC 1918: private, which in a WAN slot means another router in front.
	if ip.IsPrivate() {
		return ExposurePrivate
	}
	// Link-local and loopback are not an uplink address at all.
	if ip.IsLinkLocalUnicast() || ip.IsLoopback() || ip.IsUnspecified() {
		return ExposureUnknown
	}
	return ExposurePublic
}

// AssessExposure builds the report from the uplink address and, when the
// outside check ran, the address the internet reports.
func AssessExposure(wanAddr, publicAddr string) WanExposure {
	wan := strings.TrimSpace(wanAddr)
	public := strings.TrimSpace(publicAddr)

	exp := WanExposure{Kind: ClassifyWanAddress(wan), Address: wan}
	if public != "" {
		exp.PublicAddress = public
	}
	if wan != "" && public != "" {
		exp.Mismatch = !strings.EqualFold(wan, public)
	}

	switch exp.Kind {
	case ExposureCGNAT, ExposurePrivate:
		// The router does not hold the public address, so nothing it forwards
		// can be reached from outside, whatever the outside check said.
		exp.InboundBlocked = true
		exp.Ipv4DdnsUseless = true
	case ExposurePublic:
		// A public uplink is reachable, unless the internet reports a
		// different address. That case is not named as CGNAT or double NAT
		// because from here it could be either (or a transparent proxy): the
		// report says "these differ" and nothing more.
		exp.Ipv4DdnsUseless = exp.Mismatch
	}
	return exp
}
