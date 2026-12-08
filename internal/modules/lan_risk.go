package modules

import (
	"fmt"
	"strconv"
	"strings"
)

// Assessing the lockout risk of a management change before applying it
// (#1158). The panel already arms a revert window and warns that the page
// will stop answering; what was missing is the concrete answer: does the
// browser leave the subnet, which URL opens the new address, does DHCP hand
// out addresses the new subnet cannot reach, and does the mask split the
// range. Pure functions so every rule is a table test.

// Warning codes. The UI owns the wording (i18n); the server only says what
// is true, never a sentence.
const (
	RiskAddressMoves  = "address_moves"       // the management address changes
	RiskLeavesSubnet  = "leaves_subnet"       // the browser is not in the next subnet
	RiskSameSubnet    = "same_subnet"         // the browser stays reachable at the new address
	RiskMaskChange    = "mask_change"         // the subnet mask changes
	RiskDhcpOutside   = "dhcp_outside"        // the DHCP pool spills out of the next subnet
	RiskApDhcp        = "ap_dhcp"             // AP mode: the LAN becomes a DHCP client
	RiskDnsmasqOff    = "dnsmasq_off"         // AP mode: no DHCP/DNS server on the LAN
	RiskFirewallOff   = "firewall_off"        // AP mode: no NAT or firewall
	RiskWanBecomesLan = "wan_becomes_lan"     // AP mode: the WAN port joins the LAN bridge
	RiskLanRestored   = "lan_static_restored" // router mode: the saved LAN address comes back
)

// LANRiskRequest carries the change and the context of the browser asking.
// BrowserHost is the Host header (host:port) and Scheme http/https; the URL
// of the new address is composed from them so the dialog can link to it.
type LANRiskRequest struct {
	PrevIP      string `json:"prev_ip"`
	PrevMask    string `json:"prev_mask"`
	NextIP      string `json:"next_ip"`
	NextMask    string `json:"next_mask"`
	PrevDHCP    bool   `json:"prev_dhcp"`
	NextDHCP    bool   `json:"next_dhcp"`
	Start       int    `json:"start"`
	End         int    `json:"end"`
	BrowserHost string `json:"browser_host"`
	Scheme      string `json:"scheme"`
	Port        string `json:"port"`
}

// LANRiskReport is facts only.
type LANRiskReport struct {
	AddressChanged    bool     `json:"address_changed"`
	MaskChanged       bool     `json:"mask_changed"`
	BothReachable     bool     `json:"both_reachable"`      // browser stays in the next subnet
	DHCPOutsideSubnet bool     `json:"dhcp_outside_subnet"` // the pool spills out of the next subnet
	DHCPDisabled      bool     `json:"dhcp_disabled"`
	NewURL            string   `json:"new_url,omitempty"`
	Warnings          []string `json:"warnings"`
}

// ipv4ToInt parses a dotted IPv4 into its 32-bit value.
func ipv4ToInt(s string) (uint32, bool) {
	parts := strings.Split(strings.TrimSpace(s), ".")
	if len(parts) != 4 {
		return 0, false
	}
	var out uint32
	for _, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 || n > 255 {
			return 0, false
		}
		out = out<<8 | uint32(n)
	}
	return out, true
}

// maskToBits accepts "24" and "255.255.255.0", the two forms the form sends.
func maskToBits(s string) (int, bool) {
	s = strings.TrimSpace(s)
	if n, err := strconv.Atoi(s); err == nil {
		if n < 0 || n > 32 {
			return 0, false
		}
		return n, true
	}
	v, ok := ipv4ToInt(s)
	if !ok {
		return 0, false
	}
	bits := 0
	for i := 31; i >= 0; i-- {
		if v&(1<<uint(i)) == 0 {
			break
		}
		bits++
	}
	return bits, true
}

func maskValue(bits int) uint32 {
	if bits <= 0 {
		return 0
	}
	if bits >= 32 {
		return 0xffffffff
	}
	return ^uint32(0) << uint(32-bits)
}

// inSubnet reports whether ip belongs to the network of netIP/mask.
func inSubnet(ip, netIP uint32, mask uint32) bool {
	return ip&mask == netIP&mask
}

// withLastOctet builds the address formed by netIP's first three octets and
// the given last one. DHCP start/end are a last octet in the panel's form.
func withLastOctet(ip uint32, octet int) uint32 {
	return ip&0xffffff00 | uint32(octet)
}

// AssessLANRisk answers the four questions that make a LAN change risky.
func AssessLANRisk(r LANRiskRequest) LANRiskReport {
	report := LANRiskReport{Warnings: []string{}}

	prev, prevOK := ipv4ToInt(r.PrevIP)
	next, nextOK := ipv4ToInt(r.NextIP)
	prevBits, prevMaskOK := maskToBits(r.PrevMask)
	nextBits, nextMaskOK := maskToBits(r.NextMask)

	report.AddressChanged = r.PrevIP != "" && r.NextIP != "" && strings.TrimSpace(r.PrevIP) != strings.TrimSpace(r.NextIP)
	report.MaskChanged = prevBits != nextBits || !prevMaskOK || !nextMaskOK

	// The management address is the browser host when it is an IPv4 (the
	// usual case: you opened the panel by its address). Otherwise fall back
	// to the current LAN address, which is what the router was serving.
	mgmt := prev
	host := r.BrowserHost
	if h, _, ok := strings.Cut(host, ":"); ok {
		host = h
	}
	if v, ok := ipv4ToInt(host); ok {
		mgmt = v
	}

	if nextOK && nextMaskOK {
		mask := maskValue(nextBits)
		report.BothReachable = inSubnet(mgmt, next, mask)
	}
	if report.AddressChanged && nextOK {
		if report.BothReachable {
			report.Warnings = append(report.Warnings, RiskSameSubnet)
		} else {
			report.Warnings = append(report.Warnings, RiskLeavesSubnet)
		}
		report.NewURL = composeURL(r.Scheme, r.NextIP, r.Port)
	}
	if report.AddressChanged {
		report.Warnings = append(report.Warnings, RiskAddressMoves)
	}
	if report.MaskChanged && prevOK && nextOK {
		report.Warnings = append(report.Warnings, RiskMaskChange)
	}

	// A disabled DHCP server hands nothing out: the range is irrelevant, and
	// saying it is out of subnet would be noise.
	if !r.NextDHCP {
		report.DHCPDisabled = true
	} else if nextOK && nextMaskOK {
		mask := maskValue(nextBits)
		startAddr := withLastOctet(next, r.Start)
		endAddr := withLastOctet(next, r.End)
		if !inSubnet(startAddr, next, mask) || !inSubnet(endAddr, next, mask) {
			report.DHCPOutsideSubnet = true
			report.Warnings = append(report.Warnings, RiskDhcpOutside)
		}
	}

	return report
}

// composeURL builds the panel URL at the new address, keeping the port and
// scheme the browser is using.
func composeURL(scheme, ip, port string) string {
	if scheme == "" {
		scheme = "http"
	}
	if port == "" {
		return fmt.Sprintf("%s://%s", scheme, ip)
	}
	return fmt.Sprintf("%s://%s:%s", scheme, ip, port)
}

// ModeRiskRequest describes a router/AP switch.
type ModeRiskRequest struct {
	From    string `json:"from"` // router | ap
	To      string `json:"to"`
	LanIP   string `json:"lan_ip"` // saved static address, restored in router mode
	LanMask string `json:"lan_mask"`
	Port    string `json:"port"`
	Scheme  string `json:"scheme"`
}

// ModeRiskReport is the mode counterpart: what moves when the role flips.
type ModeRiskReport struct {
	NewURL   string   `json:"new_url,omitempty"`
	Warnings []string `json:"warnings"`
}

// AssessModeRisk states what an AP conversion does to management, without
// applying anything. In AP mode the LAN becomes a DHCP client of the upstream
// router, so the panel address is not known in advance and no URL can be
// promised. In router mode the saved static address comes back.
func AssessModeRisk(r ModeRiskRequest) ModeRiskReport {
	report := ModeRiskReport{Warnings: []string{}}
	if r.From == r.To {
		return report
	}
	if r.To == "ap" {
		report.Warnings = append(report.Warnings,
			RiskApDhcp, RiskDnsmasqOff, RiskFirewallOff, RiskWanBecomesLan)
		return report
	}
	// Back to router: the static LAN address is restored, so the panel is
	// back where it was saved.
	report.Warnings = append(report.Warnings, RiskLanRestored)
	if r.LanIP != "" {
		report.NewURL = composeURL(r.Scheme, r.LanIP, r.Port)
	}
	return report
}
