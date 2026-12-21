package modules

import (
	"strings"

	"github.com/gnacho/netgrip/internal/ubus"
)

// Network group a wifi-iface section belongs to (#1230). Guest and IoT
// networks are named sections this very panel created (guestSection,
// iotSection), so classifying by the section prefix is exact, not a guess
// on the SSID text: a guest or IoT client must cluster apart on the map
// even when it shares the AP and the radio with the main LAN.
const (
	TopologyGroupMain  = "main"
	TopologyGroupGuest = "guest"
	TopologyGroupIoT   = "iot"
)

// TopologyWifiClient is one wireless station associated to a network.
type TopologyWifiClient struct {
	MAC    string `json:"mac"`
	Name   string `json:"name,omitempty"`
	IP     string `json:"ip,omitempty"`
	Signal int    `json:"signal,omitempty"`
	// Kind is the device type the user assigned to this MAC (phone, laptop,
	// tv...), empty when none: the panel falls back to guessing from the name
	// for the icon, same rule the clients table already uses.
	Kind string `json:"kind,omitempty"`
}

// TopologyWifiNetwork is one SSID this node broadcasts, on one radio. A
// network with band steering across two radios shows up as two entries on
// purpose: the map draws a 2.4 GHz uplink and a 5 GHz uplink as different
// links, not one generic "wifi" line.
type TopologyWifiNetwork struct {
	SSID string `json:"ssid"`
	// Band is 2g, 5g, 6g, or "unknown" when the driver does not say: never
	// guessed, so the map can draw a band-less network without lying.
	Band    string               `json:"band" tsenum:"2g|5g|6g|unknown"`
	Group   string               `json:"group" tsenum:"main|guest|iot"`
	Clients []TopologyWifiClient `json:"clients"`
}

// TopologyPortDevice is one MAC the bridge FDB learned on a physical port.
type TopologyPortDevice struct {
	MAC  string `json:"mac"`
	Name string `json:"name,omitempty"`
	IP   string `json:"ip,omitempty"`
	Kind string `json:"kind,omitempty"`
}

// TopologyPort is one physical LAN port with the wired devices the switch
// has learned on it. The WAN port is excluded on purpose: it leads to the
// ISP, not to a LAN client, so it has nothing to hang from the map.
type TopologyPort struct {
	Name    string               `json:"name"`
	Up      bool                 `json:"up"`
	Devices []TopologyPortDevice `json:"devices"`
}

// TopologyNode is this router/AP's own slice of the fleet-wide map: its
// ports and its wireless networks, nothing resolved about any other fleet
// member. FleetTopology (fleet_topology.go) is what merges every node's
// answer, the same way every other fleet feature (usteer preflight, fleet
// wifi templates) fetches one node at a time and never guesses about a peer
// it has not asked.
type TopologyNode struct {
	Role  string                `json:"role" tsenum:"router|ap|switch"`
	Ports []TopologyPort        `json:"ports"`
	Wifi  []TopologyWifiNetwork `json:"wifi"`
}

// normBand narrows the band a radio reports to the four values the map knows
// how to draw. OpenWrt reports 2g/5g/6g; anything else (an old driver, an
// empty config section) becomes "unknown" instead of being folded into a
// band it may not be, which would colour it wrong.
func normBand(band string) string {
	switch strings.ToLower(strings.TrimSpace(band)) {
	case "2g", "2.4g", "2.4ghz":
		return "2g"
	case "5g", "5ghz":
		return "5g"
	case "6g", "6ghz":
		return "6g"
	default:
		return "unknown"
	}
}

// topologyIdentity is the name and address of one MAC, gathered once per
// request: a name without an address makes a client list hard to match
// against the clients table, and both come from reads this panel already
// does for that table.
type topologyIdentity struct {
	name string
	ip   string
	kind string
}

// topologyIdentities resolves name, address and device type for the MACs a
// map request will draw. Leases come first (they carry the name the user
// recognises) and the ARP table fills the ones without a lease.
func topologyIdentities() map[string]topologyIdentity {
	out := map[string]topologyIdentity{}
	meta := clientMeta()
	leases, _, _ := leasesForClients()
	for _, l := range leases {
		mac := strings.ToLower(l.MAC)
		id := out[mac]
		id.name = l.Hostname
		id.ip = l.IP
		out[mac] = id
	}
	for mac, ip := range localArp() {
		id := out[mac]
		if id.ip == "" {
			id.ip = ip
			out[mac] = id
		}
	}
	// A name the user typed on the Clients page beats the DHCP hostname,
	// which is whatever the device decided to call itself (#1425). The MAC
	// may have no lease at all, so metadata also creates entries.
	for rawMAC, m := range meta {
		mac := strings.ToLower(rawMAC)
		id := out[mac]
		if m.Name != "" {
			id.name = m.Name
		}
		id.kind = m.DeviceType
		out[mac] = id
	}
	return out
}

// classifyWifiSection groups a wifi-iface UCI section by the kind of
// network it is.
func classifyWifiSection(section string) string {
	switch {
	case strings.HasPrefix(section, guestSection):
		return TopologyGroupGuest
	case strings.HasPrefix(section, iotSection):
		return TopologyGroupIoT
	default:
		return TopologyGroupMain
	}
}

// ProbeTopology reads this node's own ports and wireless networks.
func ProbeTopology() TopologyNode {
	return TopologyNode{
		Role:  ProbeMode().Role,
		Ports: topologyPorts(),
		Wifi:  topologyWifi(),
	}
}

// topologyPorts reuses EthPorts (link state + FDB already read there) and
// drops the WAN port, which is not part of the LAN map.
func topologyPorts() []TopologyPort {
	ids := topologyIdentities()
	ports := EthPorts()
	out := make([]TopologyPort, 0, len(ports))
	for _, p := range ports {
		if p.Wan {
			continue
		}
		devices := make([]TopologyPortDevice, 0, len(p.Devices))
		for _, d := range p.Devices {
			mac := strings.ToLower(d.MAC)
			id := ids[mac]
			name := d.Name
			if name == "" {
				name = id.name
			}
			devices = append(devices, TopologyPortDevice{
				MAC:  mac,
				Name: name,
				IP:   id.ip,
				Kind: id.kind,
			})
		}
		out = append(out, TopologyPort{Name: p.Name, Up: p.Up, Devices: devices})
	}
	return out
}

// topologyWifi lists every AP interface this node has enabled, one entry
// per radio even for the same SSID, with its associated stations.
func topologyWifi() []TopologyWifiNetwork {
	ids := topologyIdentities()
	radios, _ := ubus.DefaultBackend.WirelessStatus()
	out := []TopologyWifiNetwork{}
	for _, radio := range radios {
		for _, iface := range radio.Interfaces {
			if iface.Disabled {
				continue
			}
			net := TopologyWifiNetwork{
				SSID:    iface.SSID,
				Band:    normBand(radio.Band),
				Group:   classifyWifiSection(iface.RFaceName),
				Clients: []TopologyWifiClient{},
			}
			for _, wc := range iface.Clients {
				mac := strings.ToLower(wc.MAC)
				id := ids[mac]
				net.Clients = append(net.Clients, TopologyWifiClient{
					MAC:    mac,
					Name:   id.name,
					IP:     id.ip,
					Signal: wc.Signal,
					Kind:   id.kind,
				})
			}
			out = append(out, net)
		}
	}
	return out
}
