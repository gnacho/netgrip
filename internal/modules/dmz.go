package modules

import (
	"fmt"
	"net"
	"regexp"
	"strings"

	"github.com/gnacho/netgrip/internal/executor"
)

// DMZ (#828): un equipo de la LAN al que va a parar todo el tráfico entrante
// que no case con una regla más concreta. Es lo que hacía dmz.cc en firmwares
// antiguos, que ya no está disponible; aquí se monta con firewall4 (una
// redirect y un forwarding de la zona wan a la dirección elegida).
//
// Peligroso por definición: el equipo deja de estar protegido por el router.
// Por eso el panel exige confirmación explícita, rechaza la propia dirección
// del router y muestra después la entrada como activa.
//
// Nombres fijos: así el panel encuentra y borra lo suyo sin tocar reglas
// ajenas, y un DMZ puesto a mano se detecta pero no se modifica.
const (
	dmzRedirect   = "netgrip_dmz_redirect"
	dmzForwarding = "netgrip_dmz_forwarding"
	// dmzMarker marca las secciones creadas por el panel.
	dmzMarker = "netgrip_dmz"
)

// DMZProbe is the read-only DMZ state.
type DMZProbe struct {
	Applicable bool `json:"applicable"`
	// Enabled: the panel's own sections are in place.
	Enabled bool `json:"enabled"`
	// Host: the address traffic is sent to, empty when there is no DMZ.
	Host string `json:"host,omitempty"`
	// Foreign: a DMZ configured outside the panel (other rule names).
	Foreign bool `json:"foreign"`
	// LanSubnet is what the host is validated against, for the UI to show.
	LanSubnet string `json:"lan_subnet,omitempty"`
	// Devices are the LAN hosts the UI can offer, so the user picks a name
	// instead of typing an address.
	Devices []DMZDevice `json:"devices,omitempty"`
}

// DMZDevice is one candidate host in the LAN.
type DMZDevice struct {
	IP   string `json:"ip"`
	Name string `json:"name,omitempty"`
	MAC  string `json:"mac,omitempty"`
}

var (
	reDMZAddr = regexp.MustCompile(`^(\d{1,3}\.){3}\d{1,3}$`)
)

// DMZApplicable reports whether the page makes sense: a router with a WAN
// zone and the firewall running. In AP mode there is no WAN to forward.
func DMZApplicable() bool {
	if !executor.ServiceEnabled("firewall") {
		return false
	}
	if ProbeMode().Mode != "router" {
		return false
	}
	_, ok := wanZoneName()
	return ok
}

// ProbeDMZ reads the state from `uci show firewall`.
func ProbeDMZ() *DMZProbe {
	p := &DMZProbe{Applicable: DMZApplicable(), LanSubnet: mgmtCIDR()}
	out, ok := uciShowCached("firewall")
	if !ok {
		return p
	}
	secs := parseUCIShow(out, "firewall")
	for name, sec := range secs {
		if sec.Type != "redirect" && sec.Type != "forwarding" {
			continue
		}
		if name == dmzRedirect || name == dmzForwarding {
			if name == dmzRedirect {
				p.Enabled = true
				p.Host = sec.Option("dest_ip")
			}
			continue
		}
		// A redirect from wan to a single LAN address with no ports is a DMZ
		// somebody else set up.
		if sec.Type == "redirect" &&
			sec.Option("src") == "wan" && sec.Option("dest") == "lan" &&
			sec.Option("dest_ip") != "" && sec.Option("dest_port") == "" &&
			sec.Option("src_dport") == "" {
			p.Foreign = true
			if p.Host == "" {
				p.Host = sec.Option("dest_ip")
			}
		}
	}
	if p.Applicable {
		p.Devices = dmzDevices()
	}
	return p
}

// dmzDevices lists the LAN hosts to choose from: the DHCP leases and the ARP
// table, the same sources the clients page uses. Names are best effort.
func dmzDevices() []DMZDevice {
	out := []DMZDevice{}
	seen := map[string]bool{}
	leases, _, err := leasesForClients()
	if err != nil {
		return out
	}
	for _, l := range leases {
		if l.IP == "" || seen[l.IP] {
			continue
		}
		seen[l.IP] = true
		out = append(out, DMZDevice{IP: l.IP, Name: l.Hostname, MAC: l.MAC})
	}
	return out
}

// SetDMZ points the DMZ at host ("" removes it). The previous sections are
// snapshotted and restored if the apply fails.
func SetDMZ(host string) (_ *DMZProbe, err error) {
	var undo undoLog
	defer undo.report(nil, &err)
	if !DMZApplicable() {
		return ProbeDMZ(), fmt.Errorf("the DMZ needs a router mode with a WAN zone and the firewall running")
	}
	host = strings.TrimSpace(host)
	if host != "" {
		ip := net.ParseIP(host)
		if ip == nil || !reDMZAddr.MatchString(host) {
			return ProbeDMZ(), fmt.Errorf("%q is not an IPv4 address", host)
		}
		routerIP := uciGet("network.lan.ipaddr")
		if host == routerIP {
			return ProbeDMZ(), fmt.Errorf("the router cannot be its own DMZ host")
		}
		if !sameSubnet(host, routerIP, uciGet("network.lan.netmask")) {
			return ProbeDMZ(), fmt.Errorf("%s is not in the router's LAN", host)
		}
	}

	snap, err := executor.Snapshot("firewall")
	if err != nil {
		return ProbeDMZ(), fmt.Errorf("snapshot firewall: %w", err)
	}
	rollback := func() { undo.restore("firewall", snap) }

	ops := dmzOps(host)
	if err := executor.Apply(ops, nil); err != nil {
		rollback()
		return ProbeDMZ(), err
	}
	InvalidateKey("firewall")
	_ = executor.Run(executor.Op{Kind: "initd", Args: []string{"firewall", "reload"}})
	return ProbeDMZ(), nil
}

// dmzOps builds the operations for a host or for removing the DMZ. Both
// panel sections are always recreated (delete then set) so a half-edited
// state cannot survive.
func dmzOps(host string) []executor.Op {
	ops := []executor.Op{
		{Kind: "uci_delete", Args: []string{"firewall." + dmzRedirect}},
		{Kind: "uci_delete", Args: []string{"firewall." + dmzForwarding}},
	}
	if host != "" {
		ops = append(ops,
			executor.Op{Kind: "uci_set", Args: []string{"firewall." + dmzRedirect, "redirect"}},
			executor.Op{Kind: "uci_set", Args: []string{"firewall." + dmzRedirect + ".name", "NetGrip DMZ"}},
			executor.Op{Kind: "uci_set", Args: []string{"firewall." + dmzRedirect + ".src", "wan"}},
			executor.Op{Kind: "uci_set", Args: []string{"firewall." + dmzRedirect + ".dest", "lan"}},
			executor.Op{Kind: "uci_set", Args: []string{"firewall." + dmzRedirect + ".dest_ip", host}},
			executor.Op{Kind: "uci_set", Args: []string{"firewall." + dmzRedirect + ".proto", "all"}},
			executor.Op{Kind: "uci_set", Args: []string{"firewall." + dmzRedirect + ".target", "DNAT"}},
			executor.Op{Kind: "uci_set", Args: []string{"firewall." + dmzRedirect + "." + dmzMarker, "1"}},
			// El forwarding de zona es lo que deja entrar el tráfico una vez
			// traducida la dirección; sin él la redirect no sirve de nada.
			executor.Op{Kind: "uci_set", Args: []string{"firewall." + dmzForwarding, "forwarding"}},
			executor.Op{Kind: "uci_set", Args: []string{"firewall." + dmzForwarding + ".src", "wan"}},
			executor.Op{Kind: "uci_set", Args: []string{"firewall." + dmzForwarding + ".dest", "lan"}},
			executor.Op{Kind: "uci_set", Args: []string{"firewall." + dmzForwarding + "." + dmzMarker, "1"}},
		)
	}
	return append(ops, executor.Op{Kind: "uci_commit", Args: []string{"firewall"}})
}

// sameSubnet reports whether ip belongs to the subnet of router/mask. An
// unresolvable mask means "cannot check", and the caller keeps going.
func sameSubnet(ip, router, mask string) bool {
	if router == "" || mask == "" {
		return true
	}
	ipNet := net.IPNet{IP: net.ParseIP(router).To4(), Mask: net.IPMask(net.ParseIP(mask).To4())}
	if ipNet.IP == nil || ipNet.Mask == nil {
		return true
	}
	return ipNet.Contains(net.ParseIP(ip))
}

// wanZoneName returns the firewall zone that faces the internet.
func wanZoneName() (string, bool) {
	out, ok := uciShowCached("firewall")
	if !ok {
		return "", false
	}
	for _, sec := range parseUCIShow(out, "firewall") {
		if sec.Type != "zone" {
			continue
		}
		name := sec.Option("name")
		if name == "" {
			continue
		}
		// The WAN zone is the one that masquerades or carries the wan
		// network; the name is what the rules use.
		if sec.Option("masq") == "1" || strings.Contains(sec.Option("network"), "wan") || name == "wan" {
			return name, true
		}
	}
	return "", false
}
