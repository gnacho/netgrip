package modules

import (
	"bufio"
	"errors"
	"fmt"
	"log"
	"maps"
	"net"
	"net/netip"
	"os"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gnacho/netgrip/internal/executor"
	"github.com/gnacho/netgrip/internal/ubus"
)

// Outgoing VPN (#1512): the local networks reach the Internet through a
// WireGuard tunnel, and only through it.
//
// The block is plain firewall configuration. Everything that lets a local
// network out to the uplink is switched off, and one forwarding to the tunnel
// is added. There is nothing to keep running: a router that boots, loses the
// tunnel or loses this panel stays closed.
//
// The routing is closed as well (#1948): restarting the firewall leaves the
// router without rules for a moment, and what does not fit in the tunnel would
// take the uplink.
//
// The router itself keeps its own way out, because it needs it to reach the
// VPN server, set the clock and find login pages. That is why the tunnel has
// a routing table of its own, used only by what comes from the local networks.
//
// The owner may leave some firewall zones out of it (#1941). What is stored is
// the zones that go out directly, so a network that appears later is inside
// until somebody says otherwise. With any zone left out, dnsmasq goes on
// resolving as before for those, and the queries of the rest are sent to the
// DNS server of the VPN by the firewall.

const (
	vpnOutIface = ubus.VPNOutInterface
	vpnOutPeer  = vpnOutIface + "_peer"
	vpnOutTable = "1051"
	// The local networks first, then the Tailscale network, then the tunnel.
	// Opening for a login page goes before all of them.
	vpnOutPrioOpen    = "1040"
	vpnOutPrioLocal   = "1049"
	vpnOutPrioTailnet = "1050"
	vpnOutPrioOut     = "1051"
	vpnOutPrioBlock   = "1052"
	// tailscaled keeps its routes here and its own rules come after these.
	vpnOutTailnetTable = "52"
	// What goes out directly for a login page carries this mark.
	vpnOutOpenMark = "0x4000000"
	// What answers a connection that came in through a port forward carries
	// this one and goes back the way it came.
	vpnOutInboundMark = "0x8000000"
	vpnOutPrioInbound = "1045"

	// vpnOutMark is written on what the VPN switched off in the firewall, so
	// switching the VPN off gives back that and nothing else.
	vpnOutMark = "netgrip_vpnout"
	// The previous DNS settings are kept next to the ones in use, so a
	// restored config always carries both.
	vpnOutSavedPrefix = "netgrip_vpnout_"
	// The zones that go out directly, in the section of the tunnel.
	vpnOutDirect = "netgrip_direct"

	vpnOutDefaultDNS = "9.9.9.9"
	vpnOutOpenFor    = 5 * time.Minute
	// WireGuard renews the session every two minutes while there is traffic
	// and the keepalive makes sure there is.
	vpnOutAlive = 3 * time.Minute
)

// VPNOutProbe is the state the panel shows. No key ever leaves the router.
type VPNOutProbe struct {
	// Installed says the WireGuard packages are there.
	Installed  bool   `json:"installed"`
	Configured bool   `json:"configured"`
	Enabled    bool   `json:"enabled"`
	Connected  bool   `json:"connected"`
	Endpoint   string `json:"endpoint,omitempty"`
	Address    string `json:"address,omitempty"`
	DNS        string `json:"dns,omitempty"`
	IPv6       bool   `json:"ipv6"`
	Handshake  int64  `json:"handshake,omitempty"`
	RxBytes    int64  `json:"rx_bytes"`
	TxBytes    int64  `json:"tx_bytes"`
	// OpenUntil is when the direct way out for a login page closes.
	OpenUntil int64 `json:"open_until,omitempty"`
	// Networks are the ones that go out through the tunnel.
	Networks []string `json:"networks"`
	// Zones are the groups of networks the owner can send through the tunnel
	// or leave out. The firewall decides by zone, so the networks of one go
	// together.
	Zones []VPNOutZone `json:"zones"`
	// Outside lists what still goes around the tunnel, because it changed
	// after switching it on: a firewall zone, or "dns".
	Outside []string `json:"outside"`
	// FilterPaused says AdGuard Home handled the names before the VPN.
	FilterPaused bool `json:"filter_paused"`
	// Blocked is the code of what stops it from being switched on.
	Blocked string `json:"blocked,omitempty"`
}

// VPNOutZone is a firewall zone with Internet.
type VPNOutZone struct {
	Name     string   `json:"name"`
	Networks []string `json:"networks"`
	Direct   bool     `json:"direct"`
}

// ── The .conf file ─────────────────────────────────────────────────────────

// vpnOutConf is a WireGuard client file.
type vpnOutConf struct {
	PrivateKey, PublicKey, PresharedKey string
	Addresses                           []string
	DNS, MTU                            string
	Host, Port                          string
	Keepalive                           string
}

// parseVPNOutConf reads the file a provider or another WireGuard server
// gives. Scripts (PostUp and the like) are ignored, never run.
func parseVPNOutConf(text string) (vpnOutConf, error) {
	c := vpnOutConf{Keepalive: "25"}
	allowed := []string{}
	section, peers := "", 0
	sc := bufio.NewScanner(strings.NewReader(strings.TrimPrefix(text, "\ufeff")))
	for sc.Scan() {
		line, _, _ := strings.Cut(sc.Text(), "#")
		if line = strings.TrimSpace(line); line == "" {
			continue
		}
		if strings.HasPrefix(line, "[") {
			if section = strings.ToLower(line); section == "[peer]" {
				peers++
			}
			continue
		}
		key, val, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key, val = strings.ToLower(strings.TrimSpace(key)), strings.TrimSpace(val)
		switch section + key {
		case "[interface]privatekey":
			c.PrivateKey = val
		case "[interface]address":
			for _, a := range splitGLList(val) {
				addr, err := parseVPNOutAddress(a)
				if err != nil {
					return c, fmt.Errorf("invalid address in the file: %s", a)
				}
				c.Addresses = append(c.Addresses, addr)
			}
		case "[interface]dns":
			// The list may also carry search domains.
			for _, d := range splitGLList(val) {
				if ip, err := netip.ParseAddr(d); err == nil && c.DNS == "" && ip.Is4() {
					c.DNS = ip.String()
				}
			}
		case "[interface]mtu":
			if n, err := strconv.Atoi(val); err == nil && n >= 576 && n <= 9000 {
				c.MTU = val
			}
		case "[peer]publickey":
			c.PublicKey = val
		case "[peer]presharedkey":
			c.PresharedKey = val
		case "[peer]allowedips":
			allowed = append(allowed, splitGLList(val)...)
		case "[peer]endpoint":
			host, port, err := net.SplitHostPort(val)
			n, perr := strconv.Atoi(port)
			if err != nil || perr != nil || !validHost(host) || !validTCPPort(n) {
				return c, fmt.Errorf("invalid server address in the file: %s", val)
			}
			c.Host, c.Port = host, port
		case "[peer]persistentkeepalive":
			if n, err := strconv.Atoi(val); err == nil && n > 0 && n <= 120 {
				c.Keepalive = val
			}
		}
	}
	switch {
	case !reWGPubkey.MatchString(c.PrivateKey):
		return c, fmt.Errorf("the file has no valid private key")
	case peers != 1:
		return c, fmt.Errorf("the file must have exactly one server, and it has %d", peers)
	case !reWGPubkey.MatchString(c.PublicKey):
		return c, fmt.Errorf("the file has no valid public key of the server")
	case c.PresharedKey != "" && !reWGPubkey.MatchString(c.PresharedKey):
		return c, fmt.Errorf("the preshared key of the file is not valid")
	case !slices.ContainsFunc(c.Addresses, func(a string) bool { return !strings.Contains(a, ":") }):
		return c, fmt.Errorf("the file has no IPv4 address")
	case c.Host == "":
		return c, fmt.Errorf("the file has no server address")
	case !slices.Contains(allowed, "0.0.0.0/0") && !(slices.Contains(allowed, "0.0.0.0/1") && slices.Contains(allowed, "128.0.0.0/1")):
		return c, fmt.Errorf("this file only reaches some networks. The VPN needs one that carries all the traffic (AllowedIPs = 0.0.0.0/0)")
	}
	if c.DNS == "" {
		c.DNS = vpnOutDefaultDNS
	}
	return c, nil
}

// parseVPNOutAddress accepts an address with or without its mask.
func parseVPNOutAddress(s string) (string, error) {
	if p, err := netip.ParsePrefix(s); err == nil {
		return p.String(), nil
	}
	a, err := netip.ParseAddr(s)
	if err != nil {
		return "", err
	}
	return netip.PrefixFrom(a, a.BitLen()).String(), nil
}

// vpnOutConfOps writes the tunnel, switched off.
func vpnOutConfOps(c vpnOutConf, network map[string]uciSection) []executor.Op {
	ops := vpnOutDeleteOps(network)
	set := func(key, val string) {
		if val != "" {
			ops = append(ops, executor.Op{Kind: "uci_set", Args: []string{"network." + key, val}})
		}
	}
	add := func(key, val string) {
		ops = append(ops, executor.Op{Kind: "uci_add_list", Args: []string{"network." + key, val}})
	}
	set(vpnOutIface, "interface")
	set(vpnOutIface+".proto", "wireguard")
	set(vpnOutIface+".disabled", "1")
	set(vpnOutIface+".private_key", c.PrivateKey)
	set(vpnOutIface+".mtu", c.MTU)
	set(vpnOutIface+".ip4table", vpnOutTable)
	set(vpnOutIface+".ip6table", vpnOutTable)
	// Not the "dns" option: netifd would give it to the router itself.
	set(vpnOutIface+".netgrip_dns", c.DNS)
	// A new file does not change who uses it.
	for _, z := range network[vpnOutIface].Options[vpnOutDirect] {
		add(vpnOutIface+"."+vpnOutDirect, z)
	}
	set(vpnOutPeer, "wireguard_"+vpnOutIface)
	set(vpnOutPeer+".public_key", c.PublicKey)
	set(vpnOutPeer+".preshared_key", c.PresharedKey)
	set(vpnOutPeer+".endpoint_host", c.Host)
	set(vpnOutPeer+".endpoint_port", c.Port)
	set(vpnOutPeer+".persistent_keepalive", c.Keepalive)
	set(vpnOutPeer+".route_allowed_ips", "1")
	add(vpnOutPeer+".allowed_ips", "0.0.0.0/0")
	v6 := false
	for _, a := range c.Addresses {
		add(vpnOutIface+".addresses", a)
		v6 = v6 || strings.Contains(a, ":")
	}
	// Without an address of its own IPv6 would vanish inside the tunnel.
	// Refused at the firewall, devices fall back to IPv4 at once.
	if v6 {
		add(vpnOutPeer+".allowed_ips", "::/0")
	}
	return ops
}

// ── What the VPN changes ───────────────────────────────────────────────────

// vpnOutState is the configuration the decisions are taken from.
type vpnOutState struct {
	network, firewall, dhcp map[string]uciSection
	uplink                  string // network that is the way out now
	nft                     string // content of vpnOutInboundFile
}

func readVPNOutState() vpnOutState {
	show := func(config string) map[string]uciSection {
		out, _ := uciExec("show", config)
		return parseUCIShow(string(out), config)
	}
	nft, err := os.ReadFile(vpnOutInboundFile)
	if err != nil && !os.IsNotExist(err) {
		log.Printf("vpnout: %v", err)
	}
	return vpnOutState{network: show("network"), firewall: show("firewall"), dhcp: show("dhcp"),
		uplink: ubus.ActiveWANInterfaceName(), nft: string(nft)}
}

// direct returns the zones the owner left out of the VPN.
func (s vpnOutState) direct() []string {
	return s.network[vpnOutIface].Options[vpnOutDirect]
}

// split says dnsmasq is not for the VPN alone, because it also resolves for
// zones that go out directly.
func (s vpnOutState) split() bool { return len(s.direct()) > 0 }

// withDirect returns the state with another choice of zones.
func (s vpnOutState) withDirect(zones []string) vpnOutState {
	tunnel := s.network[vpnOutIface]
	tunnel.Options = maps.Clone(tunnel.Options)
	tunnel.Options[vpnOutDirect] = zones
	s.network = maps.Clone(s.network)
	s.network[vpnOutIface] = tunnel
	return s
}

func (s vpnOutState) enabled() bool {
	_, ok := s.firewall[vpnOutIface]
	return ok
}

func (s vpnOutState) configured() bool {
	return s.network[vpnOutIface].Option("proto") == "wireguard"
}

// dnsmasq returns the section of the DNS server, which may have a name.
func (s vpnOutState) dnsmasq() (key string, section uciSection) {
	for _, name := range sortedKeys(s.dhcp) {
		if s.dhcp[name].Type == "dnsmasq" {
			return "dhcp." + name, s.dhcp[name]
		}
	}
	return "", uciSection{}
}

func (s vpnOutState) dnsServer() string {
	return s.network[vpnOutIface].Option("netgrip_dns") + "@" + vpnOutIface
}

// zones maps the name of each firewall zone to its networks.
func (s vpnOutState) zones() map[string][]string {
	out := map[string][]string{}
	for _, z := range s.firewall {
		if z.Type == "zone" {
			out[z.Option("name")] = strings.Fields(strings.Join(z.Options["network"], " "))
		}
	}
	return out
}

// waysOut returns the firewall sections that take a local network around the
// tunnel, with the zone each one belongs to: what lets a zone out to the
// uplink, and what hands the DNS queries of the devices to another resolver.
// Sections the VPN already switched off are included when marked is set.
func (s vpnOutState) waysOut(marked bool) map[string]string {
	zones := s.zones()
	isUplink := func(zone string) bool {
		return zone == "wan" || slices.Contains(zones[zone], s.uplink)
	}
	out := map[string]string{}
	for name, f := range s.firewall {
		on := f.Option("enabled") != "0"
		if !on && !(marked && f.Option(vpnOutMark) != "") {
			continue
		}
		src, dest := f.Option("src"), f.Option("dest")
		if src == "" || src == vpnOutIface || (src != "*" && isUplink(src)) {
			continue
		}
		switch f.Type {
		case "forwarding":
			if dest == "*" || isUplink(dest) {
				out[name] = src
			}
		case "rule":
			if f.Option("target") == "ACCEPT" && (dest == "*" || isUplink(dest)) {
				out[name] = src
			}
		case "redirect":
			// One that brings the queries to this router is welcome.
			port := f.Option("dest_port")
			here := f.Option("dest_ip") == "" && (port == "" || port == "53")
			if slices.Contains(strings.Fields(f.Option("src_dport")), "53") && !here {
				out[name] = "dns"
			}
		}
	}
	return out
}

// closes returns the ways out that the VPN has to switch off: the ones of the
// zones inside it. One written for every zone is closed too. The redirects of
// DNS queries do not count when the firewall sends them to the VPN by itself.
func (s vpnOutState) closes(marked bool) map[string]string {
	out := s.waysOut(marked)
	maps.DeleteFunc(out, func(name, zone string) bool {
		if s.firewall[name].Type == "redirect" {
			return s.split()
		}
		return slices.Contains(s.direct(), zone)
	})
	return out
}

// candidates returns the zones that had a way out, with their networks.
func (s vpnOutState) candidates() []VPNOutZone {
	out := []VPNOutZone{}
	byZone := s.zones()
	ways := s.waysOut(true)
	for _, z := range sortedKeys(byZone) {
		if z == "wan" || z == vpnOutIface || slices.Contains(byZone[z], s.uplink) {
			continue
		}
		for name, zone := range ways {
			if s.firewall[name].Type == "forwarding" && (zone == z || zone == "*") {
				networks := append([]string{}, byZone[z]...)
				sort.Strings(networks)
				out = append(out, VPNOutZone{Name: z, Networks: networks, Direct: slices.Contains(s.direct(), z)})
				break
			}
		}
	}
	return out
}

// routed returns the zones and networks that go through the tunnel.
func (s vpnOutState) routed() (zones, networks []string) {
	for _, z := range s.candidates() {
		if !z.Direct {
			zones = append(zones, z.Name)
			networks = append(networks, z.Networks...)
		}
	}
	sort.Strings(networks)
	return zones, slices.Compact(networks)
}

// outside lists what goes around the tunnel while it is on.
func (s vpnOutState) outside() []string {
	out := []string{}
	for _, zone := range s.closes(false) {
		out = append(out, zone)
	}
	_, dns := s.dnsmasq()
	if s.split() {
		if _, networks := s.routed(); s.nft != s.nftRules() || slices.ContainsFunc(networks, s.nameless) {
			out = append(out, "dns")
		}
	} else if !slices.Contains(dns.Options["server"], s.dnsServer()) ||
		slices.ContainsFunc(dns.Options["server"], s.foreignDNS) || dns.Option("noresolv") != "1" {
		out = append(out, "dns")
	}
	// A new network of a known zone has no route into the tunnel. It is
	// closed, not outside, but switching on again is what fixes it.
	_, networks := s.routed()
	for _, n := range networks {
		if _, ok := s.network[vpnOutRule("out", n)]; !ok {
			out = append(out, n)
		}
	}
	sort.Strings(out)
	return slices.Compact(out)
}

// foreignDNS says a dnsmasq server is neither the VPN nor one for a single
// domain, which the owner set on purpose.
func (s vpnOutState) foreignDNS(server string) bool {
	return server != s.dnsServer() && !strings.HasPrefix(server, "/")
}

// blocked returns the code of what makes the VPN impossible here.
func (s vpnOutState) blocked() string {
	instances := 0
	for _, d := range s.dhcp {
		if d.Type == "dnsmasq" {
			instances++
		}
	}
	_, dns := s.dnsmasq()
	port := dns.Option("port")
	zones, networks := s.routed()
	switch {
	case len(zones) == 0:
		return "no_way_out" // an access point: the main router decides
	case s.split() && slices.Contains(slices.Collect(maps.Values(s.waysOut(true))), "*"):
		return "shared_rule" // closing it would also close the zones left out
	case s.split() && slices.ContainsFunc(networks, s.nameless):
		return "no_device"
	case !s.split() && (instances != 1 || (port != "" && port != "53")):
		return "dns" // the devices ask somebody else than this dnsmasq
	case executor.ServiceRunning("mwan3") && s.network != nil && fileExists("/etc/config/mwan3"):
		return "mwan3"
	case fileExists("/etc/config/pbr") && uciGet("pbr.config.enabled") == "1":
		return "pbr"
	}
	return ""
}

// incomplete says a network inside the VPN lacks a routing rule: it was
// switched on by a version that did not write it.
func (s vpnOutState) incomplete() bool {
	_, networks := s.routed()
	return slices.ContainsFunc(networks, func(n string) bool {
		return slices.ContainsFunc([]string{"block", "block6", "tailnet", "tailnet6"}, func(kind string) bool {
			_, ok := s.network[vpnOutRule(kind, n)]
			return !ok
		})
	})
}

func vpnOutRule(kind, network string) string {
	return vpnOutIface + "_" + kind + "_" + strings.ReplaceAll(network, "-", "_")
}

// vpnOutInboundFile is read by fw4 every time it builds the firewall.
var vpnOutInboundFile = "/etc/nftables.d/91-netgrip-vpnout-inbound.nft"

// vpnOutInboundRules marks the connections of the port forwards. Both
// directions, because the flow offload looks up the way back with the mark of
// the packet that came in. A device cannot use it to go out: what it starts is
// only redirected by rules that are off while the VPN is on.
const vpnOutInboundRules = `# Written by NetGrip: port forwards while the outgoing VPN is on.
chain netgrip_vpnout_inbound {
	type filter hook prerouting priority mangle; policy accept;
	ct status dnat meta mark set meta mark or ` + vpnOutInboundMark + `
}
`

// vpnOutInbound6Rules does the same for the IPv6 ports the owner opened, which
// are not redirected. Only for a VPN without IPv6: no device starts an IPv6
// connection then, so what it answers came from outside.
const vpnOutInbound6Rules = `chain netgrip_vpnout_inbound6 {
	type filter hook prerouting priority mangle; policy accept;
	meta nfproto ipv6 ct direction reply meta mark set meta mark or ` + vpnOutInboundMark + `
}
`

// devices returns the devices of a network, read from its configuration so the
// answer does not depend on what is up at the moment.
func (s vpnOutState) devices(network string) []string {
	for range 5 { // an alias ("@lan") points at another network
		dev := s.network[network].Option("device")
		alias, ok := strings.CutPrefix(dev, "@")
		if !ok {
			return []string{cmpOr(dev, network)}
		}
		network = alias
	}
	return nil
}

// nameless says the configuration does not name the device of a network: a
// Wi-Fi network without a bridge gets its name when the radio starts. The
// firewall could not take its DNS queries, and they would go to the provider.
func (s vpnOutState) nameless(network string) bool {
	sec := s.network[network]
	return sec.Option("proto") == "static" && sec.Option("device") == ""
}

// nftRules is the content of vpnOutInboundFile. With zones left out it also
// takes the DNS queries of the networks inside the VPN to its server, whoever
// they were for. This router would answer over IPv6 too, and would ask the
// provider: refused, devices use IPv4.
func (s vpnOutState) nftRules() string {
	inbound := vpnOutInboundRules
	if !s.ipv6() {
		inbound += vpnOutInbound6Rules
	}
	if !s.split() {
		return inbound
	}
	_, networks := s.routed()
	devs := []string{}
	for _, n := range networks {
		for _, dev := range s.devices(n) {
			if q := strconv.Quote(dev); reNetDev.MatchString(dev) && !slices.Contains(devs, q) {
				devs = append(devs, q)
			}
		}
	}
	if len(devs) == 0 {
		return inbound
	}
	dns, from := s.network[vpnOutIface].Option("netgrip_dns"), "iifname { "+strings.Join(devs, ", ")+" }"
	// A redirected query is not a port forward: marked, it would leave by the
	// uplink from its second packet on.
	// fw4 accepts anything redirected in a zone that has a port forward, so
	// without the tunnel it would also leave by the uplink. Seen in a VM.
	return strings.Replace(inbound, "ct status dnat ", "ct status dnat ct reply ip saddr != "+dns+" ", 1) +
		`chain netgrip_vpnout_dns {
	type nat hook prerouting priority dstnat - 5; policy accept;
	` + from + ` meta mark & ` + vpnOutOpenMark + ` == 0 meta nfproto ipv4 meta l4proto { tcp, udp } th dport 53 dnat ip to ` + dns + `
}
chain netgrip_vpnout_dns_out {
	type filter hook forward priority filter - 5; policy accept;
	` + from + ` meta mark & ` + vpnOutOpenMark + ` == 0 ct status dnat ct reply ip saddr ` + dns + ` oifname != "` + vpnOutIface + `" reject
}
chain netgrip_vpnout_dns6 {
	type filter hook input priority filter - 5; policy accept;
	` + from + ` meta nfproto ipv6 meta l4proto { tcp, udp } th dport 53 reject
}
`
}

var reNetDev = regexp.MustCompile(`^[A-Za-z0-9._-]{1,15}$`)

// vpnOutOnOps sends the networks inside the VPN into the tunnel and closes
// their other ways out. Running it again takes in what appeared since the last
// time, and gives back what is no longer inside.
func vpnOutOnOps(s vpnOutState) []executor.Op {
	ops := []executor.Op{}
	set := func(key, val string) {
		ops = append(ops, executor.Op{Kind: "uci_set", Args: []string{key, val}})
	}
	add := func(key, val string) {
		ops = append(ops, executor.Op{Kind: "uci_add_list", Args: []string{key, val}})
	}
	zones, networks := s.routed()

	keep := map[string]bool{}
	set("network."+vpnOutIface+".disabled", "0")
	for _, family := range []string{"rule", "rule6"} {
		suffix := strings.TrimPrefix(family, "rule")
		inbound := "network." + vpnOutIface + "_inbound" + suffix
		keep[inbound] = true
		set(inbound, family)
		set(inbound+".mark", vpnOutInboundMark+"/"+vpnOutInboundMark)
		set(inbound+".lookup", "main")
		set(inbound+".priority", vpnOutPrioInbound)
		for _, n := range networks {
			rule := func(kind, priority string) string {
				name := "network." + vpnOutRule(kind+suffix, n)
				keep[name] = true
				set(name, family)
				set(name+".in", n)
				set(name+".priority", priority)
				return name
			}
			// The local networks still see each other: the main table without
			// its default route.
			local := rule("local", vpnOutPrioLocal)
			set(local+".lookup", "main")
			set(local+".suppress_prefixlength", "0")
			// Without its default route too: an exit node puts one there, and
			// the Internet traffic would go around the VPN (#1950).
			tailnet := rule("tailnet", vpnOutPrioTailnet)
			set(tailnet+".lookup", vpnOutTailnetTable)
			set(tailnet+".suppress_prefixlength", "0")
			if suffix == "" || s.ipv6() {
				set(rule("out", vpnOutPrioOut)+".lookup", vpnOutTable)
			}
			set(rule("block", vpnOutPrioBlock)+".action", "unreachable")
		}
	}

	zone := "firewall." + vpnOutIface
	set(zone, "zone")
	for _, kv := range [][2]string{{"name", vpnOutIface}, {"network", vpnOutIface}, {"input", "REJECT"},
		{"output", "ACCEPT"}, {"forward", "REJECT"}, {"masq", "1"}, {"masq6", "1"}, {"mtu_fix", "1"}} {
		set(zone+"."+kv[0], kv[1])
	}
	for _, z := range zones {
		fwd := "firewall." + vpnOutRule("from", z)
		keep[fwd] = true
		set(fwd, "forwarding")
		set(fwd+".src", z)
		set(fwd+".dest", vpnOutIface)
	}
	for _, name := range sortedKeys(s.closes(false)) {
		// "1" was explicit, "default" was not written: it goes back the same.
		set("firewall."+name+"."+vpnOutMark, cmpOr(s.firewall[name].Option("enabled"), "default"))
		set("firewall."+name+".enabled", "0")
	}
	closed := s.closes(true)
	for _, name := range sortedKeys(s.firewall) {
		if _, ok := closed[name]; !ok {
			ops = append(ops, s.reopenOps(name)...)
		}
	}
	// Last, because deleting renumbers the sections without a name.
	for _, name := range sortedKeys(s.network) {
		if isVPNOutRule(name, s.network[name]) && !keep["network."+name] {
			ops = append(ops, executor.Op{Kind: "uci_delete", Args: []string{"network." + name}})
		}
	}
	for _, name := range sortedKeys(s.firewall) {
		if strings.HasPrefix(name, vpnOutIface+"_from_") && !keep["firewall."+name] {
			ops = append(ops, executor.Op{Kind: "uci_delete", Args: []string{"firewall." + name}})
		}
	}
	if s.split() {
		return append(ops, s.dnsOffOps()...)
	}

	dnsmasq0, dns := s.dnsmasq()
	servers := dns.Options["server"]
	if !slices.Contains(servers, s.dnsServer()) || slices.ContainsFunc(servers, s.foreignDNS) {
		for _, v := range servers {
			if s.foreignDNS(v) {
				// What was saved the first time stays.
				if !slices.Contains(dns.Options[vpnOutSavedPrefix+"server"], v) {
					add(dnsmasq0+"."+vpnOutSavedPrefix+"server", v)
				}
				ops = append(ops, executor.Op{Kind: "uci_del_list", Args: []string{dnsmasq0 + ".server", v}})
			}
		}
		if !slices.Contains(servers, s.dnsServer()) {
			add(dnsmasq0+".server", s.dnsServer())
		}
	}
	for opt, val := range map[string]string{"noresolv": "1", "localuse": "0"} {
		if dns.Option(vpnOutSavedPrefix+opt) == "" {
			set(dnsmasq0+"."+vpnOutSavedPrefix+opt, cmpOr(dns.Option(opt), "default"))
		}
		set(dnsmasq0+"."+opt, val)
	}
	return ops
}

func isVPNOutRule(name string, sec uciSection) bool {
	return (sec.Type == "rule" || sec.Type == "rule6") && strings.HasPrefix(name, vpnOutIface+"_")
}

// vpnOutRestoreOps puts an option back as it was before the VPN.
func vpnOutRestoreOps(key, saved string) executor.Op {
	if saved == "default" {
		return executor.Op{Kind: "uci_delete", Args: []string{key}}
	}
	return executor.Op{Kind: "uci_set", Args: []string{key, saved}}
}

// reopenOps gives back a firewall section the VPN switched off.
func (s vpnOutState) reopenOps(name string) []executor.Op {
	was := s.firewall[name].Option(vpnOutMark)
	if was == "" {
		return nil
	}
	return []executor.Op{vpnOutRestoreOps("firewall."+name+".enabled", was),
		{Kind: "uci_delete", Args: []string{"firewall." + name + "." + vpnOutMark}}}
}

// vpnOutOffOps gives back every way out as it was.
func vpnOutOffOps(s vpnOutState) []executor.Op {
	ops := []executor.Op{}
	del := func(key string) { ops = append(ops, executor.Op{Kind: "uci_delete", Args: []string{key}}) }
	if s.configured() {
		ops = append(ops, executor.Op{Kind: "uci_set", Args: []string{"network." + vpnOutIface + ".disabled", "1"}})
	}
	for _, name := range sortedKeys(s.network) {
		if isVPNOutRule(name, s.network[name]) {
			del("network." + name)
		}
	}
	for _, name := range sortedKeys(s.firewall) {
		if name == vpnOutIface || strings.HasPrefix(name, vpnOutIface+"_from_") {
			del("firewall." + name)
		} else {
			ops = append(ops, s.reopenOps(name)...)
		}
	}
	return append(ops, s.dnsOffOps()...)
}

// dnsOffOps gives dnsmasq back the servers it had before the VPN.
func (s vpnOutState) dnsOffOps() []executor.Op {
	ops := []executor.Op{}
	del := func(key string) { ops = append(ops, executor.Op{Kind: "uci_delete", Args: []string{key}}) }
	dnsmasq0, dns := s.dnsmasq()
	for _, v := range dns.Options["server"] {
		if strings.HasSuffix(v, "@"+vpnOutIface) {
			ops = append(ops, executor.Op{Kind: "uci_del_list", Args: []string{dnsmasq0 + ".server", v}})
		}
	}
	if saved := dns.Options[vpnOutSavedPrefix+"server"]; len(saved) > 0 {
		for _, v := range saved {
			if !slices.Contains(dns.Options["server"], v) {
				ops = append(ops, executor.Op{Kind: "uci_add_list", Args: []string{dnsmasq0 + ".server", v}})
			}
		}
		del(dnsmasq0 + "." + vpnOutSavedPrefix + "server")
	}
	for _, opt := range []string{"noresolv", "localuse"} {
		if saved := dns.Option(vpnOutSavedPrefix + opt); saved != "" {
			ops = append(ops, vpnOutRestoreOps(dnsmasq0+"."+opt, saved))
			del(dnsmasq0 + "." + vpnOutSavedPrefix + opt)
		}
	}
	return ops
}

// vpnOutDeleteOps removes the tunnel. The rest goes with switching it off.
func vpnOutDeleteOps(network map[string]uciSection) []executor.Op {
	ops := []executor.Op{}
	for _, name := range sortedKeys(network) {
		if name == vpnOutIface || network[name].Type == "wireguard_"+vpnOutIface {
			ops = append(ops, executor.Op{Kind: "uci_delete", Args: []string{"network." + name}})
		}
	}
	return ops
}

func (s vpnOutState) ipv6() bool {
	return slices.ContainsFunc(s.network[vpnOutIface].Options["addresses"], func(a string) bool { return strings.Contains(a, ":") })
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// ── Applying it ────────────────────────────────────────────────────────────

var vpnOutConfigs = []string{"network", "firewall", "dhcp"}

func vpnOutCommitOps() []executor.Op {
	ops := []executor.Op{}
	for _, c := range vpnOutConfigs {
		ops = append(ops, executor.Op{Kind: "uci_commit", Args: []string{c}})
	}
	return ops
}

// vpnOutReloadOps puts the committed configuration to work. dnsmasq is
// stopped before writing, because it points resolv.conf at the right place
// while stopping and reads the old settings to do it.
func vpnOutReloadOps() []executor.Op {
	network := "reload"
	if !protoRegistered("wireguard") {
		// netifd only learns a protocol installed after it started this way.
		network = "restart"
	}
	return []executor.Op{
		{Kind: "initd", Args: []string{"firewall", "reload"}},
		{Kind: "initd", Args: []string{"network", network}},
		{Kind: "initd", Args: []string{"dnsmasq", "start"}},
	}
}

// flushConnections forgets the open connections. One that started before the
// change is already accepted and would go on around the tunnel.
func flushConnections() {
	if err := os.WriteFile("/proc/net/nf_conntrack", []byte("f\n"), 0); err != nil {
		log.Printf("vpnout: could not drop the open connections: %v", err)
	}
}

// vpnOutMu keeps two changes from interleaving.
var vpnOutMu sync.Mutex

// applyVPNOut writes and applies the change, and puts the three configs back
// if it fails or check says it does not work.
func applyVPNOut(ops []executor.Op, check func() error) (rolledBack bool, err error) {
	saved := map[string]string{}
	for _, c := range vpnOutConfigs {
		snap, err := executor.Snapshot(c)
		if err != nil {
			return false, err
		}
		saved[c] = snap
	}
	defer func() {
		for _, c := range vpnOutConfigs {
			InvalidateKey("ucishow|" + c)
		}
	}()
	stop := executor.Op{Kind: "initd", Args: []string{"dnsmasq", "stop"}}
	all := append([]executor.Op{stop}, ops...)
	err = executor.Apply(append(append(all, vpnOutCommitOps()...), vpnOutReloadOps()...), nil)
	if err == nil {
		flushConnections()
		if check == nil {
			return false, nil
		}
		if err = check(); err == nil {
			return false, nil
		}
	}
	err = errors.Join(err, executor.Run(stop))
	for _, c := range vpnOutConfigs {
		err = errors.Join(err, executor.Restore(c, saved[c]))
	}
	for _, op := range vpnOutReloadOps() {
		err = errors.Join(err, executor.Run(op))
	}
	flushConnections()
	return true, err
}

// ImportVPNOut saves a .conf. It changes nothing until it is switched on.
func ImportVPNOut(text string) (*VPNOutProbe, error) {
	vpnOutMu.Lock()
	defer vpnOutMu.Unlock()
	s := readVPNOutState()
	if s.enabled() {
		return ProbeVPNOut(), fmt.Errorf("switch the VPN off before changing its file")
	}
	conf, err := parseVPNOutConf(text)
	if err != nil {
		return ProbeVPNOut(), err
	}
	ops := append(vpnOutConfOps(conf, s.network), executor.Op{Kind: "uci_commit", Args: []string{"network"}})
	err = executor.Apply(ops, []executor.Op{{Kind: "uci_revert", Args: []string{"network"}}})
	InvalidateKey("ucishow|network")
	return ProbeVPNOut(), err
}

// DeleteVPNOut forgets the file.
func DeleteVPNOut() (*VPNOutProbe, error) {
	vpnOutMu.Lock()
	defer vpnOutMu.Unlock()
	s := readVPNOutState()
	if s.enabled() {
		return ProbeVPNOut(), fmt.Errorf("switch the VPN off before deleting it")
	}
	ops := append(vpnOutDeleteOps(s.network), executor.Op{Kind: "uci_commit", Args: []string{"network"}})
	err := executor.Apply(ops, nil)
	InvalidateKey("ucishow|network")
	return ProbeVPNOut(), err
}

// SetVPNOutEnabled switches the VPN. If the server does not answer when it is
// switched on for the first time, everything goes back: a wrong file must not
// leave the house without Internet.
func SetVPNOutEnabled(enable bool) (*VPNOutProbe, bool, error) {
	vpnOutMu.Lock()
	defer vpnOutMu.Unlock()
	s := readVPNOutState()
	if !enable {
		closeVPNOut(false)
		rolledBack, err := applyVPNOut(vpnOutOffOps(s), nil)
		if !rolledBack {
			err = errors.Join(err, syncNftFile(vpnOutInboundFile, "", nftFileCheck, nftFileReload))
		}
		return ProbeVPNOut(), rolledBack, err
	}
	if !s.configured() {
		return ProbeVPNOut(), false, fmt.Errorf("there is no VPN file yet")
	}
	if why := s.blocked(); why != "" && !s.enabled() {
		return ProbeVPNOut(), false, fmt.Errorf("the VPN cannot be switched on here: %s", vpnOutBlockedText[why])
	}
	if !toolAvailable("wg") {
		if err := executor.Run(executor.Op{Kind: "pkg_add", Args: []string{"wireguard-tools", "kmod-wireguard"}}); err != nil {
			return ProbeVPNOut(), false, fmt.Errorf("install the WireGuard packages: %w", err)
		}
	}
	// Before the rest, which reloads the firewall. On its own it does nothing.
	loaded := func() error { return nil }
	if err := syncNftFile(vpnOutInboundFile, s.nftRules(), nftFileCheck, loaded); err != nil {
		return ProbeVPNOut(), false, err
	}
	check := waitVPNOut
	if s.enabled() {
		check = nil // closing a gap, the tunnel may be down right now
	}
	rolledBack, err := applyVPNOut(vpnOutOnOps(s), check)
	if rolledBack && !s.enabled() {
		err = errors.Join(err, syncNftFile(vpnOutInboundFile, "", nftFileCheck, nftFileReload))
	}
	return ProbeVPNOut(), rolledBack, err
}

// SetVPNOutDirect chooses the zones that go out directly. The rest use the VPN.
func SetVPNOutDirect(zones []string) (*VPNOutProbe, bool, error) {
	vpnOutMu.Lock()
	defer vpnOutMu.Unlock()
	s := readVPNOutState()
	if !s.configured() {
		return ProbeVPNOut(), false, fmt.Errorf("there is no VPN file yet")
	}
	next, err := s.choose(zones)
	if err != nil {
		return ProbeVPNOut(), false, err
	}
	key := "network." + vpnOutIface + "." + vpnOutDirect
	ops := []executor.Op{}
	if s.split() {
		ops = append(ops, executor.Op{Kind: "uci_delete", Args: []string{key}})
	}
	for _, z := range next.direct() {
		ops = append(ops, executor.Op{Kind: "uci_add_list", Args: []string{key, z}})
	}
	if !s.enabled() {
		err := executor.Apply(append(ops, executor.Op{Kind: "uci_commit", Args: []string{"network"}}),
			[]executor.Op{{Kind: "uci_revert", Args: []string{"network"}}})
		InvalidateKey("ucishow|network")
		return ProbeVPNOut(), false, err
	}
	if why := next.blocked(); why != "" {
		return ProbeVPNOut(), false, fmt.Errorf("the VPN cannot work like that here: %s", vpnOutBlockedText[why])
	}
	closeVPNOut(false)
	loaded := func() error { return nil }
	if err := syncNftFile(vpnOutInboundFile, next.nftRules(), nftFileCheck, loaded); err != nil {
		// A file that does not load is removed, and the one in use is needed.
		return ProbeVPNOut(), false, errors.Join(err, syncNftFile(vpnOutInboundFile, s.nft, nftFileCheck, nftFileReload))
	}
	rolledBack, err := applyVPNOut(append(ops, vpnOutOnOps(next)...), nil)
	if rolledBack {
		err = errors.Join(err, syncNftFile(vpnOutInboundFile, s.nft, nftFileCheck, nftFileReload))
	}
	return ProbeVPNOut(), rolledBack, err
}

// choose returns the state with these zones left out, if that makes sense.
func (s vpnOutState) choose(zones []string) (vpnOutState, error) {
	direct, all := []string{}, s.candidates()
	for _, z := range all {
		if slices.Contains(zones, z.Name) {
			direct = append(direct, z.Name)
		}
	}
	for _, z := range zones {
		if !slices.Contains(direct, z) {
			return s, fmt.Errorf("there is no network group called %q with Internet", z)
		}
	}
	if len(direct) > 0 && len(direct) == len(all) {
		return s, fmt.Errorf("leave at least one network in the VPN, or switch it off")
	}
	return s.withDirect(direct), nil
}

// vpnOutOwnsDNS says dnsmasq asks only the VPN.
func vpnOutOwnsDNS() bool {
	s := readVPNOutState()
	return s.enabled() && !s.split()
}

func vpnOutEnabled() bool { return uciGet("firewall."+vpnOutIface) != "" }

// KeepVPNOutClosed closes the ways out that a change made in the panel has
// just opened, if the VPN is on.
func KeepVPNOutClosed() {
	if !vpnOutEnabled() {
		return
	}
	vpnOutMu.Lock()
	defer vpnOutMu.Unlock()
	for _, c := range vpnOutConfigs {
		InvalidateKey("ucishow|" + c)
	}
	s := readVPNOutState()
	gaps := s.outside()
	if len(gaps) == 0 {
		return
	}
	log.Printf("vpnout: closing what the last change left outside the VPN: %s", strings.Join(gaps, ", "))
	applyVPNOutAgain(s)
}

// applyVPNOutAgain writes what is missing of a VPN that is already on.
func applyVPNOutAgain(s vpnOutState) {
	loaded := func() error { return nil }
	if err := syncNftFile(vpnOutInboundFile, s.nftRules(), nftFileCheck, loaded); err != nil {
		log.Printf("vpnout: %v", err)
	}
	if _, err := applyVPNOut(vpnOutOnOps(s), nil); err != nil {
		log.Printf("vpnout: %v", err)
	}
}

var vpnOutBlockedText = map[string]string{
	"no_way_out":  "no local network goes out through this router",
	"dns":         "the devices do not use the DNS server of this router",
	"mwan3":       "mwan3 already decides the way out",
	"pbr":         "pbr already decides the way out",
	"no_device":   "a network in the VPN has no device, give it a bridge",
	"shared_rule": "a firewall rule lets every network out at once",
}

// waitVPNOut waits for the VPN server to answer.
func waitVPNOut() error {
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(time.Second) {
		if h, _, _ := vpnOutPeerStats(); h > 0 {
			return nil
		}
	}
	return fmt.Errorf("the VPN server did not answer, so the VPN stays off. Check that the file is still valid")
}

// vpnOutPeerStats reads the last handshake (0: none) and the traffic.
func vpnOutPeerStats() (handshake, rx, tx int64) {
	out, err := deadlineOutput("wg", "show", vpnOutIface, "dump")
	if err != nil {
		return 0, 0, 0
	}
	return parseVPNOutDump(string(out))
}

// parseVPNOutDump reads `wg show <if> dump`: a line for the interface, then
// one per peer (key, psk, endpoint, allowed ips, handshake, rx, tx, keepalive).
func parseVPNOutDump(out string) (handshake, rx, tx int64) {
	for i, line := range strings.Split(strings.TrimSpace(out), "\n") {
		if f := strings.Split(line, "\t"); i > 0 && len(f) >= 7 {
			handshake, _ = strconv.ParseInt(f[4], 10, 64)
			rx, _ = strconv.ParseInt(f[5], 10, 64)
			tx, _ = strconv.ParseInt(f[6], 10, 64)
		}
	}
	return handshake, rx, tx
}

// ProbeVPNOut reads the state.
func ProbeVPNOut() *VPNOutProbe {
	s := readVPNOutState()
	p := &VPNOutProbe{Installed: toolAvailable("wg"), Configured: s.configured(), Enabled: s.enabled(),
		Zones: s.candidates(), Outside: []string{}}
	_, p.Networks = s.routed()
	if p.Networks == nil {
		p.Networks = []string{}
	}
	if !p.Enabled {
		p.Blocked = s.blocked()
	}
	if p.Configured {
		iface, peer := s.network[vpnOutIface], s.network[vpnOutPeer]
		p.Endpoint = net.JoinHostPort(peer.Option("endpoint_host"), peer.Option("endpoint_port"))
		p.Address = iface.Option("addresses")
		p.DNS = iface.Option("netgrip_dns")
		p.IPv6 = s.ipv6()
	}
	if p.Enabled {
		p.Handshake, p.RxBytes, p.TxBytes = vpnOutPeerStats()
		p.Connected = p.Handshake > 0 && time.Since(time.Unix(p.Handshake, 0)) < vpnOutAlive
		p.Outside = s.outside()
		_, dns := s.dnsmasq()
		p.FilterPaused = len(adGuardForwarders(dns.Options[vpnOutSavedPrefix+"server"])) > 0
		vpnOutOpen.Lock()
		if time.Now().Before(vpnOutOpen.until) && vpnOutOpenInKernel() {
			p.OpenUntil = vpnOutOpen.until.Unix()
		}
		vpnOutOpen.Unlock()
	}
	return p
}

// ── Login pages ────────────────────────────────────────────────────────────

var vpnOutOpen struct {
	sync.Mutex
	until time.Time
	timer *time.Timer
}

// vpnOutOpenRules lets the devices out directly for a while. The kernel ends
// it by itself when the entries of the set expire, also for the connections
// that are already open, so it closes even if this process is gone. A reload
// of the firewall (the tunnel coming up does one) or a reboot closes it early,
// and without the mark the traffic takes the tunnel again.
func vpnOutOpenRules(uplink, dns string, local []string, d time.Duration) string {
	q := func(devs []string, suffix string) string {
		out := make([]string, len(devs))
		for i, dev := range devs {
			out[i] = strconv.Quote(dev) + suffix
		}
		return strings.Join(out, ", ")
	}
	timeout := fmt.Sprintf(" timeout %ds", int(d.Seconds()))
	rules := []string{
		"add set inet fw4 ng_open { type ifname; flags timeout; }",
		"flush set inet fw4 ng_open",
		"add element inet fw4 ng_open { " + q(local, timeout) + " }",
		// Only towards the uplink: a guest network must not reach the others.
		"insert rule inet fw4 forward iifname @ng_open oifname " + strconv.Quote(uplink) + " accept",
		"insert rule inet fw4 forward iifname { " + q(local, "") + " } iifname != @ng_open oifname " + strconv.Quote(uplink) + " reject",
		"insert rule inet fw4 mangle_prerouting iifname @ng_open meta mark set meta mark or " + vpnOutOpenMark,
		"insert rule inet fw4 dstnat iifname @ng_open meta nfproto ipv4 meta l4proto { tcp, udp } th dport 53 dnat ip to " + dns,
	}
	return strings.Join(rules, "\n") + "\n"
}

// OpenVPNOut lets the devices go around the tunnel for five minutes, so
// somebody can accept a login page. open=false ends it early.
func OpenVPNOut(open bool) (*VPNOutProbe, error) {
	vpnOutMu.Lock()
	defer vpnOutMu.Unlock()
	s := readVPNOutState()
	if !s.enabled() {
		return ProbeVPNOut(), fmt.Errorf("the VPN is off")
	}
	closeVPNOut(true)
	if !open {
		return ProbeVPNOut(), nil
	}
	_, networks := s.routed()
	states, err := ubus.DumpInterfaces()
	if err != nil {
		return ProbeVPNOut(), err
	}
	uplink := ubus.ActiveWANL3Device()
	local := []string{}
	for _, i := range states {
		if slices.Contains(networks, i.Name) && i.Up && i.L3Device != "" && !slices.Contains(local, i.L3Device) {
			local = append(local, i.L3Device)
		}
	}
	wan, err := ubus.GetWanStatus()
	if err != nil || !wan.Up || uplink == "" || len(local) == 0 {
		return ProbeVPNOut(), fmt.Errorf("there is no connection to open")
	}
	dns := wan.Gateway
	for _, d := range wan.DNS {
		if ip, err := netip.ParseAddr(d); err == nil && ip.Is4() {
			dns = d
			break
		}
	}
	if _, err := netip.ParseAddr(dns); err != nil {
		return ProbeVPNOut(), fmt.Errorf("the network does not say which DNS server to use")
	}
	if out, err := deadlineCombined(deadlineAction, "ip", "rule", "add", "fwmark", vpnOutOpenMark+"/"+vpnOutOpenMark,
		"lookup", "main", "priority", vpnOutPrioOpen); err != nil {
		return ProbeVPNOut(), fmt.Errorf("ip rule: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	const file = "/tmp/netgrip-vpnout-open.nft"
	err = writeFileAtomic(file, []byte(vpnOutOpenRules(uplink, dns, local, vpnOutOpenFor)))
	if err == nil {
		var out []byte
		if out, err = deadlineCombined(deadlineAction, "nft", "-f", file); err != nil {
			err = fmt.Errorf("nft: %w (%s)", err, strings.TrimSpace(string(out)))
		}
	}
	if err != nil {
		closeVPNOut(true)
		return ProbeVPNOut(), err
	}
	log.Printf("vpnout: the devices may go out directly for %s", vpnOutOpenFor)
	flushConnections()
	vpnOutOpen.Lock()
	vpnOutOpen.until = time.Now().Add(vpnOutOpenFor)
	vpnOutOpen.timer = time.AfterFunc(vpnOutOpenFor, func() {
		vpnOutMu.Lock()
		defer vpnOutMu.Unlock()
		closeVPNOut(true)
	})
	vpnOutOpen.Unlock()
	return ProbeVPNOut(), nil
}

// vpnOutOpenInKernel says the opening survived the reloads of the firewall.
func vpnOutOpenInKernel() bool {
	out, err := deadlineOutput("nft", "list", "chain", "inet", "fw4", "mangle_prerouting")
	return err == nil && strings.Contains(string(out), "@ng_open")
}

// closeVPNOut removes what OpenVPNOut added. The rules live only in the
// running firewall, so reloading it is enough.
func closeVPNOut(reload bool) {
	vpnOutOpen.Lock()
	defer vpnOutOpen.Unlock()
	if vpnOutOpen.timer != nil {
		vpnOutOpen.timer.Stop()
		vpnOutOpen.timer = nil
	}
	vpnOutOpen.until = time.Time{}
	_, err := deadlineCombined(deadlineAction, "ip", "rule", "del", "priority", vpnOutPrioOpen)
	if err != nil || !reload { // no rule, nothing was open
		return
	}
	if err := executor.Run(executor.Op{Kind: "initd", Args: []string{"firewall", "reload"}}); err != nil {
		log.Printf("vpnout: closing the direct way out: %v", err)
	}
	flushConnections()
	log.Printf("vpnout: the devices go out only through the VPN again")
}

// CloseVPNOutAtBoot ends an opening whose timer died with the last process.
func CloseVPNOutAtBoot() {
	vpnOutMu.Lock()
	defer vpnOutMu.Unlock()
	if vpnOutEnabled() {
		closeVPNOut(true)
	}
}

// CompleteVPNOutAtBoot writes the routing rules missing from a VPN that an
// older version switched on. It runs once after the update, later there is nothing missing.
func CompleteVPNOutAtBoot() {
	vpnOutMu.Lock()
	defer vpnOutMu.Unlock()
	if !vpnOutEnabled() {
		return
	}
	s := readVPNOutState()
	if !s.incomplete() {
		return
	}
	log.Printf("vpnout: adding the routing rules an older version did not write")
	applyVPNOutAgain(s)
}
