package modules

import (
	"os"
	"strings"

	"github.com/gnacho/netgrip/internal/ubus"
)

// Does this WiFi change cut the link of the browser that is asking for it?
// (#1226)
//
// Renaming the network you are connected to, changing its key or turning off
// the radio you are on, drops every client on it, including the panel tab
// that is about to press Save. NetGrip already arms a 120 s revert window for
// a change that leaves nobody able to confirm it, so the change is not lost;
// what was missing is saying so before the button is pressed, instead of
// after the page goes blank.
//
// The answer is grounded, not guessed: the panel resolves which WiFi network
// the request is coming from (IP from ARP, then that MAC in the hostapd
// client lists) and compares it against the sections the edit would write. If
// it cannot place the browser on WiFi, it says so rather than assuming.

// Reasons a change cuts the asking browser's link. The UI owns the wording.
const (
	WifiImpactSSID     = "ssid_changes"     // the SSID this browser is associated to changes
	WifiImpactSecurity = "security_changes" // key or encryption of that network changes
	WifiImpactDisabled = "network_disabled" // that network stops being emitted
)

// WifiImpactRequest is the edit being prepared plus who is asking. ClientIP
// is filled by the server from the connection, never taken from the body.
type WifiImpactRequest struct {
	// Sections the edit would write.
	Sections []string `json:"sections"`
	// NextSSID is the SSID the edit would set, when it changes the name.
	NextSSID string `json:"next_ssid,omitempty"`
	// SecurityChanges is set when the key or the encryption changes.
	SecurityChanges bool `json:"security_changes,omitempty"`
	// Disables is set when the edit stops the network being emitted.
	Disables bool `json:"disables,omitempty"`

	// ClientIP is the address the request came from, filled server side.
	ClientIP string `json:"client_ip,omitempty"`
}

// WifiImpactReport is facts only; no sentences.
type WifiImpactReport struct {
	// OnWifi is true when the browser was placed on a WiFi network this
	// router serves. False means "could not prove it", not "on Ethernet".
	OnWifi bool `json:"on_wifi"`
	// Section and SSID identify that network when OnWifi is true.
	Section string `json:"section,omitempty"`
	SSID    string `json:"ssid,omitempty"`
	// CutsLink is true when this edit drops the browser's own association.
	CutsLink bool     `json:"cuts_link"`
	Reasons  []string `json:"reasons"`
}

// WifiAssociation is one WiFi network and the MACs associated to it, which is
// all the assessment needs from the wireless status.
type WifiAssociation struct {
	Section string
	SSID    string
	MACs    []string
}

// AssessWifiImpact decides whether the edit drops the browser's own link.
// Pure: the caller resolves the client's MAC and the live associations.
func AssessWifiImpact(req WifiImpactRequest, clientMAC string, assocs []WifiAssociation) WifiImpactReport {
	rep := WifiImpactReport{Reasons: []string{}}
	if clientMAC == "" {
		return rep
	}
	mac := strings.ToLower(clientMAC)

	var mine *WifiAssociation
	for i := range assocs {
		for _, m := range assocs[i].MACs {
			if strings.EqualFold(m, mac) {
				mine = &assocs[i]
				break
			}
		}
		if mine != nil {
			break
		}
	}
	if mine == nil {
		return rep
	}

	rep.OnWifi = true
	rep.Section = mine.Section
	rep.SSID = mine.SSID

	// Only a change to the network the browser is on can cut it. Editing a
	// different SSID, or the guest network, leaves this association alone.
	edits := false
	for _, s := range req.Sections {
		if s == mine.Section {
			edits = true
			break
		}
	}
	if !edits {
		return rep
	}

	if req.Disables {
		rep.Reasons = append(rep.Reasons, WifiImpactDisabled)
	}
	// A different name means the client cannot rejoin with the profile it has;
	// it has to be told the new name. Unchanged name (empty NextSSID) is not a
	// reason on its own.
	if req.NextSSID != "" && req.NextSSID != mine.SSID {
		rep.Reasons = append(rep.Reasons, WifiImpactSSID)
	}
	if req.SecurityChanges {
		rep.Reasons = append(rep.Reasons, WifiImpactSecurity)
	}
	rep.CutsLink = len(rep.Reasons) > 0
	return rep
}

// wifiAssociations flattens the wireless status into section/SSID/MACs.
// Pure, so the assessment is testable without a router.
func wifiAssociations(radios []ubus.WirelessRadio) []WifiAssociation {
	out := []WifiAssociation{}
	for _, r := range radios {
		for _, iface := range r.Interfaces {
			assoc := WifiAssociation{Section: iface.RFaceName, SSID: iface.SSID, MACs: []string{}}
			for _, c := range iface.Clients {
				if c.MAC != "" {
					assoc.MACs = append(assoc.MACs, strings.ToLower(c.MAC))
				}
			}
			out = append(out, assoc)
		}
	}
	return out
}

// arpFile is the seam the tests swap; production reads /proc/net/arp.
var arpFile = "/proc/net/arp"

// clientMACForIP resolves the MAC behind an address from the neighbour table.
// Only used to find the browser's own association; a miss is reported as a
// miss, not filled with a guess.
func clientMACForIP(ip string) string {
	ip = strings.TrimSpace(ip)
	if ip == "" {
		return ""
	}
	data, err := os.ReadFile(arpFile)
	if err != nil {
		return ""
	}
	return arpMACForIP(string(data), ip)
}

// ProbeWifiImpact is the read-only probe behind POST /api/wifi/assess.
func ProbeWifiImpact(req WifiImpactRequest) WifiImpactReport {
	if req.Sections == nil {
		req.Sections = []string{}
	}
	mac := clientMACForIP(req.ClientIP)
	if mac == "" {
		return WifiImpactReport{Reasons: []string{}}
	}
	radios, err := ubus.GetWirelessStatus()
	if err != nil {
		return WifiImpactReport{Reasons: []string{}}
	}
	return AssessWifiImpact(req, mac, wifiAssociations(radios))
}
