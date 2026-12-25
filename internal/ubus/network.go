package ubus

import (
	"encoding/json"
	"math"
	"net"
	"net/netip"
	"strings"
)

// WanStatus is the state of the currently active WAN uplink. Present is
// false only when no WAN-shaped interface exists at all (pure access
// points).
type WanStatus struct {
	Present bool     `json:"present"`
	Up      bool     `json:"up"`
	Uptime  int64    `json:"uptime"`
	IPv4    []string `json:"ipv4"`
	IPv6    []string `json:"ipv6"`
	Gateway string   `json:"gateway,omitempty"`
	DNS     []string `json:"dns"`
}

type interfaceDump struct {
	Interface []interfaceStatus `json:"interface"`
}

type interfaceStatus struct {
	Interface string `json:"interface"`
	Up        bool   `json:"up"`
	Available bool   `json:"available"`
	Autostart bool   `json:"autostart"`
	Uptime    int64  `json:"uptime"`
	// Device is the physical device (a switch port, or null on a modem);
	// L3Device is what carries the traffic (pppoe-*, wwan0). They differ on
	// exactly the uplinks this matters for.
	Device   string `json:"device"`
	L3Device string `json:"l3_device"`
	Proto    string `json:"proto"`
	// Metric orders several default routes: the lowest one is the route the
	// kernel actually uses.
	Metric int `json:"metric"`
	// Dynamic marks an interface netifd created itself (the DHCP child of a
	// QMI uplink, the DHCPv6 side of a PPPoE one). It has no UCI section, so
	// nothing may be configured on it; its address and route belong to its
	// parent, which shares its L3Device.
	Dynamic bool `json:"dynamic"`
	IPv4    []struct {
		Address string `json:"address"`
		Mask    int    `json:"mask"`
	} `json:"ipv4-address"`
	IPv6 []struct {
		Address string `json:"address"`
		Mask    int    `json:"mask"`
	} `json:"ipv6-address"`
	Route []struct {
		Target  string `json:"target"`
		Mask    int    `json:"mask"`
		Nexthop string `json:"nexthop"`
		Metric  int    `json:"metric"`
	} `json:"route"`
	DNS []string `json:"dns-server"`
}

func (s interfaceStatus) defaultRouteFor(target string) (int, bool) {
	for _, r := range s.Route {
		if r.Target == target && r.Mask == 0 && r.Nexthop != "" {
			if r.Metric > 0 {
				return r.Metric, true
			}
			return s.Metric, true
		}
	}
	return math.MaxInt, false
}

// VPNOutInterface is the tunnel the local networks go out through (#1512). Its
// default route lives in a table of its own and netifd does not say so, but
// the router itself still goes out through the real uplink.
const VPNOutInterface = "vpnout"

func (s interfaceStatus) hasDefaultRoute() bool {
	if s.Interface == VPNOutInterface {
		return false
	}
	_, ok := s.defaultRouteFor("0.0.0.0")
	return ok
}

func (s interfaceStatus) defaultGateway() string {
	for _, r := range s.Route {
		if r.Target == "0.0.0.0" && r.Mask == 0 && r.Nexthop != "" {
			return r.Nexthop
		}
	}
	return ""
}

// defaultRouteMetric is the cost of this interface's default route: the
// route's own metric when it carries one, otherwise the interface metric.
// Lower wins, and an interface without a default route is not in the running
// at all, so it reports the largest value.
func (s interfaceStatus) defaultRouteMetric() int {
	m, _ := s.defaultRouteFor("0.0.0.0")
	return m
}

func isGlobalUnicastIPv6(addr string) bool {
	ip := net.ParseIP(strings.TrimSpace(addr))
	return ip != nil && ip.To4() == nil && ip.IsGlobalUnicast() && !ip.IsPrivate()
}

func (s interfaceStatus) globalIPv6() string {
	for _, a := range s.IPv6 {
		if isGlobalUnicastIPv6(a.Address) {
			return a.Address
		}
	}
	return ""
}

// pickWanInterface picks the interface that best represents "the WAN".
// Multi-WAN routers name their interfaces arbitrarily (e.g. a PPPoE
// uplink named "isp" with a QMI failover still named "wan"), so this
// prefers whichever interface is actually up with a default route over
// assuming the name "wan". Falls back to an interface literally named
// "wan" when none currently qualifies, so a normal single-WAN router
// still reports "down" (rather than "absent") while its one uplink is
// disconnected. Returns ok=false when no WAN-shaped interface exists.
//
// With two uplinks connected at once there are two default routes, and the
// one the kernel uses is the one with the lowest metric — not whichever the
// dump happens to list first. Ties keep dump order, so a single-uplink
// router answers exactly as it always did.
//
// The winner is then resolved to its non-dynamic parent: on a modem uplink
// the address and the route belong to a netifd-created child that has no UCI
// section of its own, and callers use this name to read and write
// network.<name>.
func pickWanInterface(ifaces []interfaceStatus) (iface interfaceStatus, ok bool) {
	return pickWanInterfacePreferring(ifaces, "")
}

// ActiveUplinkResolver, when set, names the uplink a policy manager is
// steering traffic through. Under mwan3 the kernel's routes are left alone
// and traffic is directed by marks instead, so the route table still points
// at whichever uplink has the lowest metric while the traffic — and the
// public address the world sees — goes somewhere else entirely. The modules
// layer fills this in; nothing in this package knows what mwan3 is.
var ActiveUplinkResolver func() string

func preferredUplink() string {
	if ActiveUplinkResolver == nil {
		return ""
	}
	return ActiveUplinkResolver()
}

// pickWanInterfacePreferring is pickWanInterface with an answer supplied
// from outside. A named uplink wins over the route table whenever it exists
// and is up; everything else falls through to the metric comparison.
func pickWanInterfacePreferring(ifaces []interfaceStatus, preferred string) (iface interfaceStatus, ok bool) {
	if preferred != "" {
		for _, i := range ifaces {
			if i.Interface == preferred {
				return withChildFacts(i, ifaces), true
			}
		}
	}
	best, bestMetric, found := interfaceStatus{}, math.MaxInt, false
	for _, i := range ifaces {
		if !i.Up || !i.hasDefaultRoute() {
			continue
		}
		if m := i.defaultRouteMetric(); !found || m < bestMetric {
			best, bestMetric, found = i, m, true
		}
	}
	if found {
		return parentOf(best, ifaces), true
	}
	for _, i := range ifaces {
		if i.Interface == "wan" {
			return i, true
		}
	}
	return interfaceStatus{}, false
}

// withChildFacts gives a parent interface whatever its runtime children
// hold: a modem uplink keeps its address, route and DNS on a child that has
// no configuration of its own.
func withChildFacts(parent interfaceStatus, ifaces []interfaceStatus) interfaceStatus {
	if parent.Dynamic || parent.L3Device == "" {
		return parent
	}
	for _, c := range ifaces {
		if !c.Dynamic || c.L3Device != parent.L3Device {
			continue
		}
		if len(parent.IPv4) == 0 {
			parent.IPv4 = c.IPv4
		}
		if len(parent.Route) == 0 {
			parent.Route = c.Route
		}
		if len(parent.DNS) == 0 {
			parent.DNS = c.DNS
		}
		if parent.Uptime == 0 {
			parent.Uptime = c.Uptime
		}
	}
	return parent
}

// parentOf maps a netifd-created child back to the interface that owns it,
// matched on the L3 device they share, and merges what the child knows (its
// address, route and DNS) into the parent, which has none of its own. A
// non-dynamic interface is its own parent.
func parentOf(child interfaceStatus, ifaces []interfaceStatus) interfaceStatus {
	if !child.Dynamic || child.L3Device == "" {
		return child
	}
	for _, p := range ifaces {
		if p.Dynamic || p.Interface == child.Interface || p.L3Device != child.L3Device {
			continue
		}
		return withChildFacts(p, ifaces)
	}
	return child
}

func buildWanStatus(raw []byte) (*WanStatus, error) {
	return buildWanStatusPreferring(raw, "")
}

func buildWanStatusPreferring(raw []byte, preferred string) (*WanStatus, error) {
	var dump interfaceDump
	if err := json.Unmarshal(raw, &dump); err != nil {
		return nil, err
	}
	iface, ok := pickWanInterfacePreferring(dump.Interface, preferred)
	_, ipv6Addr, hasIPv6 := pickWanIPv6Interface(dump.Interface, preferred)
	if !ok {
		return &WanStatus{Present: false, IPv4: []string{}, IPv6: []string{}, DNS: []string{}}, nil
	}
	status := &WanStatus{
		Present: true,
		Up:      iface.Up,
		Uptime:  iface.Uptime,
		IPv4:    []string{},
		IPv6:    []string{},
		Gateway: iface.defaultGateway(),
		DNS:     iface.DNS,
	}
	for _, a := range iface.IPv4 {
		status.IPv4 = append(status.IPv4, a.Address)
	}
	if hasIPv6 && ipv6Addr != "" {
		status.IPv6 = append(status.IPv6, ipv6Addr)
	}
	if status.DNS == nil {
		status.DNS = []string{}
	}
	return status, nil
}

// InterfaceState is one entry of the interface dump, flattened for callers
// that need to look at every interface rather than just "the WAN" — which is
// what deciding between several uplinks requires.
type InterfaceState struct {
	Name            string   `json:"name"`
	Proto           string   `json:"proto"`
	Device          string   `json:"device"`
	L3Device        string   `json:"l3Device"`
	Up              bool     `json:"up"`
	Available       bool     `json:"available"`
	Dynamic         bool     `json:"dynamic"`
	Metric          int      `json:"metric"`
	RouteMetric     int      `json:"routeMetric"`
	HasDefaultRoute bool     `json:"hasDefaultRoute"`
	Gateway         string   `json:"gateway,omitempty"`
	IPv4            []string `json:"ipv4"`
	DNS             []string `json:"dns"`
	Uptime          int64    `json:"uptime"`
}

// ParseInterfaceDump flattens a `network.interface dump` payload. Pure, so
// the uplink rules can be tested against real payloads without a router.
func ParseInterfaceDump(raw []byte) ([]InterfaceState, error) {
	var dump interfaceDump
	if err := json.Unmarshal(raw, &dump); err != nil {
		return nil, err
	}
	out := make([]InterfaceState, 0, len(dump.Interface))
	for _, i := range dump.Interface {
		s := InterfaceState{
			Name:            i.Interface,
			Proto:           i.Proto,
			Device:          i.Device,
			L3Device:        i.L3Device,
			Up:              i.Up,
			Available:       i.Available,
			Dynamic:         i.Dynamic,
			Metric:          i.Metric,
			HasDefaultRoute: i.hasDefaultRoute(),
			Gateway:         i.defaultGateway(),
			IPv4:            []string{},
			DNS:             i.DNS,
			Uptime:          i.Uptime,
		}
		if s.HasDefaultRoute {
			s.RouteMetric = i.defaultRouteMetric()
		}
		for _, a := range i.IPv4 {
			s.IPv4 = append(s.IPv4, a.Address)
		}
		if s.DNS == nil {
			s.DNS = []string{}
		}
		out = append(out, s)
	}
	return out, nil
}

// DumpInterfaces lists every network interface with the fields the uplink
// rules need. Returns an empty slice when ubus is unreachable, the same way
// GetWanStatus reports "no WAN" rather than failing.
func DumpInterfaces() ([]InterfaceState, error) {
	raw, err := Call("network.interface", "dump")
	if err != nil {
		return []InterfaceState{}, err
	}
	return ParseInterfaceDump(raw)
}

func GetWanStatus() (*WanStatus, error) {
	raw, err := Call("network.interface", "dump")
	if err != nil {
		return &WanStatus{Present: false, IPv4: []string{}, IPv6: []string{}, DNS: []string{}}, nil
	}
	return buildWanStatusPreferring(raw, preferredUplink())
}

// UplinkOverlap returns the network of this router that uses the same addresses
// as the uplink, and the range of the uplink. With both in one range the
// router looks for the outside on the wrong side, and nothing loads while the
// link looks fine.
func UplinkOverlap() (network, addrs string, found bool) {
	raw, err := Call("network.interface", "dump")
	if err != nil {
		return "", "", false
	}
	return uplinkOverlap(raw, preferredUplink())
}

func uplinkOverlap(raw []byte, preferred string) (network, addrs string, found bool) {
	var dump interfaceDump
	if json.Unmarshal(raw, &dump) != nil {
		return "", "", false
	}
	wan, ok := pickWanInterfacePreferring(dump.Interface, preferred)
	if !ok {
		return "", "", false
	}
	for _, other := range dump.Interface {
		// A second uplink behind the same box shares its range on purpose, and
		// so does an alias on the same device.
		if other.Interface == wan.Interface || other.Interface == "loopback" ||
			other.hasDefaultRoute() || other.L3Device == wan.L3Device {
			continue
		}
		for _, a := range wan.ranges() {
			for _, b := range other.ranges() {
				if a.Overlaps(b) {
					return other.Interface, a.String(), true
				}
			}
		}
	}
	return "", "", false
}

// ranges lists the IPv4 ranges of an interface. A single address (PPPoE, a
// VPN) is not a range.
func (s interfaceStatus) ranges() []netip.Prefix {
	var out []netip.Prefix
	for _, a := range s.IPv4 {
		addr, err := netip.ParseAddr(a.Address)
		if err != nil || a.Mask < 1 || a.Mask > 30 {
			continue
		}
		out = append(out, netip.PrefixFrom(addr, a.Mask).Masked())
	}
	return out
}

// activeWANInterface runs the same dump+pick GetWanStatus uses, for callers
// that need more than the status view (config editors, port mapping).
func activeWANInterface() (interfaceStatus, bool) {
	raw, err := Call("network.interface", "dump")
	if err != nil {
		return interfaceStatus{}, false
	}
	var dump interfaceDump
	if err := json.Unmarshal(raw, &dump); err != nil {
		return interfaceStatus{}, false
	}
	return pickWanInterfacePreferring(dump.Interface, preferredUplink())
}

// ActiveWANInterfaceName returns the UCI section name (network.<name>) of
// whichever interface GetWanStatus currently reports as "the WAN" - so
// config editors read/write the same interface the status view shows,
// instead of assuming the name "wan" regardless of which uplink is actually
// active (#325: a QMI failover interface literally named "wan" next to an
// active PPPoE uplink named "isp" led the WAN settings form to show/edit
// the down failover's proto while the status card showed the active
// uplink's IP). Falls back to "wan" when nothing can be determined, so
// callers always get a usable section name.
func ActiveWANInterfaceName() string {
	if iface, ok := activeWANInterface(); ok && iface.Interface != "" {
		return iface.Interface
	}
	return "wan"
}

// ActiveWANL3Device returns the layer-3 device traffic actually leaves
// through on the active uplink ("pppoe-isp", "wwan0"), which is the one to
// attach shaping or counters to. ActiveWANDevice gives the physical port
// underneath it instead, and on a PPPoE or modem uplink the two differ.
func ActiveWANL3Device() string {
	iface, ok := activeWANInterface()
	if !ok {
		return ""
	}
	if iface.L3Device != "" {
		return iface.L3Device
	}
	return iface.Device
}

// ActiveWANDevice returns the raw device (e.g. "lan1", "eth1.7",
// "/dev/cdc-wdm0") backing whichever interface is currently "the WAN", or
// "" when it can't be determined. Used to find which physical switch port
// (if any) carries the internet connection, instead of assuming it's
// whichever port happens to be named "wan" (on some boards the active
// uplink is PPPoE over a port named "lan1", while the port literally named
// "wan" is a cellular failover with no Ethernet port of its own).
func ActiveWANDevice() string {
	iface, ok := activeWANInterface()
	if !ok {
		return ""
	}
	return iface.Device
}

// pickWanIPv6Interface resolves the active IPv6 uplink name and global IPv6
// address from a `network.interface dump` slice using the same default-route
// and metric rules as IPv4 pickWanInterfacePreferring. It skips LAN/loopback
// interfaces so delegated LAN prefixes are never mistaken for the WAN address.
func pickWanIPv6Interface(ifaces []interfaceStatus, preferred string) (ifaceName, ip string, ok bool) {
	isLAN := func(name string) bool {
		return name == "loopback" || name == "lan" || strings.HasPrefix(name, "lan_") || name == "guest"
	}

	l3Of := func(s interfaceStatus) string {
		if s.L3Device != "" {
			return s.L3Device
		}
		return s.Device
	}

	// 1. If a preferred uplink is specified (e.g. policy routing), look for an
	// up IPv6 interface on it or sharing its L3 device.
	if preferred != "" {
		var prefL3 string
		for _, i := range ifaces {
			if i.Interface == preferred {
				prefL3 = l3Of(i)
				break
			}
		}
		bestName, bestIP, bestMetric, found := "", "", math.MaxInt, false
		for _, i := range ifaces {
			if !i.Up || isLAN(i.Interface) {
				continue
			}
			matchesPref := i.Interface == preferred || (prefL3 != "" && l3Of(i) == prefL3) || i.Device == "@"+preferred
			if !matchesPref {
				continue
			}
			gip := i.globalIPv6()
			if gip == "" {
				continue
			}
			m, _ := i.defaultRouteFor("::")
			if !found || m < bestMetric {
				bestName, bestIP, bestMetric, found = i.Interface, gip, m, true
			}
		}
		if found {
			return bestName, bestIP, true
		}
	}

	// 2. Pick whichever up non-LAN interface carries the lowest-metric IPv6
	// default route ("::/0") and a global unicast IPv6 address.
	bestName, bestIP, bestMetric, found := "", "", math.MaxInt, false
	for _, i := range ifaces {
		if !i.Up || isLAN(i.Interface) {
			continue
		}
		m, ok := i.defaultRouteFor("::")
		if !ok {
			continue
		}
		gip := i.globalIPv6()
		if gip == "" {
			continue
		}
		if !found || m < bestMetric {
			bestName, bestIP, bestMetric, found = i.Interface, gip, m, true
		}
	}
	if found {
		return bestName, bestIP, true
	}

	// 3. Fallback: an up non-LAN interface with a global IPv6 address (e.g.
	// dhcpv6 alias without an explicit "::/0" route entry in ubus).
	for _, i := range ifaces {
		if !i.Up || isLAN(i.Interface) {
			continue
		}
		if gip := i.globalIPv6(); gip != "" {
			return i.Interface, gip, true
		}
	}

	// 4. Down fallback: match the conventional "wan6" section (mirroring IPv4's
	// "wan" fallback) or any configured dhcpv6 uplink.
	for _, i := range ifaces {
		if i.Interface == "wan6" {
			return i.Interface, "", true
		}
	}
	for _, i := range ifaces {
		if !isLAN(i.Interface) && i.Proto == "dhcpv6" {
			return i.Interface, "", true
		}
	}
	return "", "", false
}

// ActiveWANIPv6 returns the interface name and global unicast IPv6 address of
// the active IPv6 WAN uplink (e.g. "wan6" or a DHCPv6 alias interface).
func ActiveWANIPv6() (iface string, ip string) {
	raw, err := Call("network.interface", "dump")
	if err != nil {
		return "", ""
	}
	var dump interfaceDump
	if err := json.Unmarshal(raw, &dump); err != nil {
		return "", ""
	}
	name, addr, ok := pickWanIPv6Interface(dump.Interface, preferredUplink())
	if !ok {
		return "", ""
	}
	return name, addr
}

// ActiveWANIPv6InterfaceName returns the active IPv6 WAN interface name when
// present, or "" if none was found in ubus.
func ActiveWANIPv6InterfaceName() string {
	name, _ := ActiveWANIPv6()
	return name
}
