package modules

import (
	"encoding/json"
	"fmt"
	"net"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gnacho/netgrip/internal/executor"
)

// VLANNetwork is one VLAN seen as a network: the switch membership plus the
// layer 3 pieces NetGrip creates for it (interface, DHCP, firewall zone).
// Managed means the full pattern is there. A VLAN that only exists in the
// bridge has no address and no DHCP, so it is listed but not editable as a
// network (#956).
type VLANNetwork struct {
	VID       int      `json:"vid"`
	Name      string   `json:"name"`
	Gateway   string   `json:"gateway"`
	Netmask   string   `json:"netmask"`
	DHCP      bool     `json:"dhcp"`
	DHCPStart int      `json:"dhcp_start"`
	DHCPLimit int      `json:"dhcp_limit"`
	Internet  bool     `json:"internet"`
	Ports     []string `json:"ports"`
	Trunks    []string `json:"trunks"`
	Managed   bool     `json:"managed"`
	Problem   string   `json:"problem,omitempty"`
}

const (
	vlanNetmaskDefault = "255.255.255.0"
	vlanNetmaskWide    = "255.255.0.0"
)

func uciShowPkg(pkg string) string {
	out, err := exec.Command("uci", "show", pkg).Output()
	if err != nil {
		return ""
	}
	return string(out)
}

// VLANInterfaceSection returns the interface bound to br-lan.<vid>, if any.
func VLANInterfaceSection(sections map[string]uciSection, bridge string, vid int) string {
	device := fmt.Sprintf("%s.%d", bridge, vid)
	names := []string{}
	for name, s := range sections {
		if s.Type == "interface" && s.Option("device") == device {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	if len(names) == 0 {
		return ""
	}
	return names[0]
}

// ProbeVLANNetworks lists every switch VLAN with its layer 3 state.
func ProbeVLANNetworks() []VLANNetwork {
	bridge := LANBridge()
	vprobe := ProbeVLANs()
	if vprobe == nil || !vprobe.Applicable {
		return []VLANNetwork{}
	}
	network := parseUCIShow(uciShowPkg("network"), "network")
	dhcpSecs := parseUCIShow(uciShowPkg("dhcp"), "dhcp")
	firewall := parseUCIShow(uciShowPkg("firewall"), "firewall")
	names := vlanNamesConfig()

	out := []VLANNetwork{}
	for _, v := range vprobe.VLANs {
		n := VLANNetwork{VID: v.VID, Ports: []string{}, Trunks: []string{}}
		for _, p := range v.Ports {
			if p.Tagged {
				n.Trunks = append(n.Trunks, p.Port)
			} else {
				n.Ports = append(n.Ports, p.Port)
			}
		}
		sort.Strings(n.Ports)
		sort.Strings(n.Trunks)
		n.Name = names[v.VID]

		iface := VLANInterfaceSection(network, bridge, v.VID)
		if iface == "" {
			n.Problem = "only tagged on the switch, no network"
			out = append(out, n)
			continue
		}
		n.Managed = true
		if sec, ok := network[iface]; ok {
			n.Gateway = sec.Option("ipaddr")
			n.Netmask = sec.Option("netmask")
		}
		if dhcpIface := vlanDHCPFor(dhcpSecs, iface); dhcpIface != "" {
			sec := dhcpSecs[dhcpIface]
			n.DHCP = sec.Option("ignore") != "1"
			n.DHCPStart = vlanUciInt(sec, "start")
			n.DHCPLimit = vlanUciInt(sec, "limit")
		}
		n.Internet = vlanHasInternet(firewall, iface)
		if n.Name == "" {
			n.Name = iface
		}
		out = append(out, n)
	}
	return out
}

// vlanUciInt reads a numeric option, 0 when unset.
func vlanUciInt(sec uciSection, name string) int {
	if n, err := strconv.Atoi(sec.Option(name)); err == nil {
		return n
	}
	return 0
}

func vlanDHCPFor(sections map[string]uciSection, iface string) string {
	names := []string{}
	for name, s := range sections {
		if s.Type == "dhcp" && s.Option("interface") == iface {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	if len(names) == 0 {
		return ""
	}
	return names[0]
}

// vlanZoneFor returns the firewall zone that carries the interface.
func vlanZoneFor(sections map[string]uciSection, iface string) string {
	names := []string{}
	for name, s := range sections {
		if s.Type != "zone" {
			continue
		}
		for _, n := range s.Options["network"] {
			if n == iface {
				names = append(names, name)
				break
			}
		}
	}
	sort.Strings(names)
	if len(names) == 0 {
		return ""
	}
	return names[0]
}

// vlanHasInternet reports whether a forwarding from the VLAN zone to the WAN
// zone exists.
func vlanHasInternet(sections map[string]uciSection, iface string) bool {
	zone := vlanZoneFor(sections, iface)
	if zone == "" {
		return false
	}
	zoneName := sections[zone].Option("name")
	wan := internetZone()
	for _, s := range sections {
		if s.Type == "forwarding" && s.Option("src") == zoneName && s.Option("dest") == wan {
			return true
		}
	}
	return false
}

// vlanNamesConfig reads the friendly names stored under netgrip.vlan_<vid>.
func vlanNamesConfig() map[int]string {
	out := map[int]string{}
	for _, s := range parseUCIShow(uciShowPkg("netgrip"), "netgrip") {
		if s.Type != "vlan" {
			continue
		}
		vid, err := strconv.Atoi(s.Option("vid"))
		if err != nil {
			continue
		}
		out[vid] = s.Option("name")
	}
	return out
}

// vlanNameSection builds the netgrip section id for a VLAN name.
func vlanNameSection(vid int) string {
	return fmt.Sprintf("netgrip.vlan_%d", vid)
}

// VLANCapabilities says what this node can do with VLAN networks. A router
// can build the whole network (interface, DHCP, firewall). A switch only
// tags ports, so the layer 3 fields are hidden and never written.
type VLANCapabilities struct {
	Kind     string `json:"kind"` // router | ap | switch
	Routing  bool   `json:"routing"`
	Writable bool   `json:"writable"`
	Reason   string `json:"reason,omitempty"`
}

// VLANCapabilitiesForThisNode derives the capabilities from the mode probe.
func VLANCapabilitiesForThisNode() VLANCapabilities {
	caps := VLANCapabilities{Kind: "switch"}
	if mode := ProbeMode(); mode != nil {
		if mode.Role != "" {
			caps.Kind = mode.Role
		} else if mode.Mode != "" {
			caps.Kind = mode.Mode
		}
	}
	caps.Routing = caps.Kind == "router"
	if p := ProbeVLANs(); p == nil || !p.Applicable {
		caps.Writable = false
		caps.Reason = "the switch does not expose bridge VLANs"
	} else {
		caps.Writable = true
	}
	return caps
}

// validateVLANNetwork checks everything that can be checked before writing.
// validateSwitchVLAN only checks what applies to a switch: id, name and
// ports. It has no address, DHCP or firewall.
func validateSwitchVLAN(n VLANNetwork) error {
	if n.VID < 2 || n.VID > 4094 {
		return fmt.Errorf("VLAN ID must be between 2 and 4094")
	}
	if strings.TrimSpace(n.Name) == "" || len(n.Name) > 32 || strings.ContainsAny(n.Name, "'\"\n\r") {
		return fmt.Errorf("invalid name")
	}
	if len(n.Ports) == 0 && len(n.Trunks) == 0 {
		return fmt.Errorf("pick at least one port")
	}
	seen := map[string]bool{}
	for _, p := range append(append([]string{}, n.Ports...), n.Trunks...) {
		if seen[p] {
			return fmt.Errorf("port %s is listed twice", p)
		}
		seen[p] = true
	}
	return nil
}

func validateVLANNetwork(n VLANNetwork) error {
	if n.VID < 2 || n.VID > 4094 {
		return fmt.Errorf("VLAN ID must be between 2 and 4094")
	}
	if strings.TrimSpace(n.Name) == "" || len(n.Name) > 32 || strings.ContainsAny(n.Name, "'\"\n\r") {
		return fmt.Errorf("invalid name")
	}
	if n.Netmask != vlanNetmaskDefault && n.Netmask != vlanNetmaskWide {
		return fmt.Errorf("netmask must be %s or %s", vlanNetmaskDefault, vlanNetmaskWide)
	}
	ip := net.ParseIP(n.Gateway).To4()
	if ip == nil {
		return fmt.Errorf("invalid gateway address")
	}
	mask := net.IPMask(net.ParseIP(n.Netmask).To4())
	subnet := &net.IPNet{IP: ip.Mask(mask), Mask: mask}
	if !subnet.Contains(ip) {
		return fmt.Errorf("gateway is outside its own subnet")
	}
	if n.DHCP {
		if n.DHCPStart < 2 || n.DHCPStart > 254 {
			return fmt.Errorf("DHCP start must be between 2 and 254")
		}
		if n.DHCPLimit < 1 || n.DHCPLimit > 200 {
			return fmt.Errorf("DHCP limit must be between 1 and 200")
		}
		lastHost := n.DHCPStart + n.DHCPLimit - 1
		if lastHost > 254 {
			return fmt.Errorf("DHCP range is outside the subnet")
		}
		first := net.IPv4(ip[0], ip[1], ip[2], byte(n.DHCPStart)).To4()
		last := net.IPv4(ip[0], ip[1], ip[2], byte(lastHost)).To4()
		if !subnet.Contains(first) || !subnet.Contains(last) {
			return fmt.Errorf("DHCP range is outside the subnet")
		}
	}
	if len(n.Ports) == 0 && len(n.Trunks) == 0 {
		return fmt.Errorf("pick at least one port")
	}
	seen := map[string]bool{}
	for _, p := range append(append([]string{}, n.Ports...), n.Trunks...) {
		if seen[p] {
			return fmt.Errorf("port %s is listed twice", p)
		}
		seen[p] = true
	}
	return nil
}

// vlanNetworkConflicts checks overlap with the LAN, the guest network and the
// other managed VLANs.
func vlanNetworkConflicts(n VLANNetwork) error {
	mask := net.IPMask(net.ParseIP(n.Netmask).To4())
	ip := net.ParseIP(n.Gateway).To4()
	candidate := &net.IPNet{IP: ip.Mask(mask), Mask: mask}

	network := parseUCIShow(uciShowPkg("network"), "network")
	for name, s := range network {
		if s.Type != "interface" || name == fmt.Sprintf("vlan%d", n.VID) {
			continue
		}
		addr := s.Option("ipaddr")
		nm := s.Option("netmask")
		if addr == "" || nm == "" {
			continue
		}
		existing := subnetCIDR(addr, nm)
		if existing == "" {
			continue
		}
		if overlap, _ := subnetOverlaps(candidate, existing); overlap {
			return fmt.Errorf("subnet %s overlaps with %q (%s)", candidate.String(), name, existing)
		}
	}
	return nil
}

// validateNetworkFor picks the checks that apply to this device.
func validateNetworkFor(caps VLANCapabilities, n VLANNetwork) error {
	if caps.Routing {
		return validateVLANNetwork(n)
	}
	return validateSwitchVLAN(n)
}

// subnetOverlaps reports whether a candidate network overlaps an existing
// CIDR string. Pure so the conflict check can be tested.
func subnetOverlaps(candidate *net.IPNet, existing string) (bool, error) {
	_, other, err := net.ParseCIDR(existing)
	if err != nil {
		return false, err
	}
	return other.Contains(candidate.IP) || candidate.Contains(other.IP), nil
}

// vlanNetworkPorts are the port names the switch actually exposes.
func vlanNetworkPorts() map[string]bool {
	out := map[string]bool{}
	if p := ProbeVLANs(); p != nil {
		for _, port := range p.Ports {
			out[port] = true
		}
	}
	return out
}

// vlanNetworkOps builds the interface, DHCP and firewall ops for a network.
func vlanNetworkOps(n VLANNetwork, iface string) []executor.Op {
	ops := []executor.Op{}
	set := func(key, value string) {
		ops = append(ops, executor.Op{Kind: "uci_set", Args: []string{key, value}})
	}
	zone := fmt.Sprintf("netgrip_vlan%d", n.VID)

	// Interface.
	set("network."+iface, "interface")
	set("network."+iface+".proto", "static")
	set("network."+iface+".device", fmt.Sprintf("%s.%d", LANBridge(), n.VID))
	set("network."+iface+".ipaddr", n.Gateway)
	set("network."+iface+".netmask", n.Netmask)

	// DHCP.
	dhcp := "dhcp_" + iface
	set("dhcp."+dhcp, "dhcp")
	set("dhcp."+dhcp+".interface", iface)
	if n.DHCP {
		set("dhcp."+dhcp+".start", strconv.Itoa(n.DHCPStart))
		set("dhcp."+dhcp+".limit", strconv.Itoa(n.DHCPLimit))
		set("dhcp."+dhcp+".leasetime", "12h")
		if uciSectionExists("dhcp." + dhcp + ".ignore") {
			ops = append(ops, executor.Op{Kind: "uci_delete", Args: []string{"dhcp." + dhcp + ".ignore"}})
		}
	} else {
		set("dhcp."+dhcp+".ignore", "1")
	}

	// Firewall zone. Clients may reach the router (DHCP/DNS); forwarding to
	// the LAN is rejected, and to the WAN only when internet is allowed.
	set("firewall."+zone, "zone")
	set("firewall."+zone+".name", "netgrip-vlan"+strconv.Itoa(n.VID))
	set("firewall."+zone+".input", "ACCEPT")
	set("firewall."+zone+".output", "ACCEPT")
	set("firewall."+zone+".forward", "REJECT")
	if uciSectionExists("firewall." + zone + ".network") {
		ops = append(ops, executor.Op{Kind: "uci_delete", Args: []string{"firewall." + zone + ".network"}})
	}
	ops = append(ops, executor.Op{Kind: "uci_add_list", Args: []string{"firewall." + zone + ".network", iface}})

	fwd := zone + "_fwd"
	if uciSectionExists("firewall." + fwd) {
		ops = append(ops, executor.Op{Kind: "uci_delete", Args: []string{"firewall." + fwd}})
	}
	if n.Internet {
		set("firewall."+fwd, "forwarding")
		set("firewall."+fwd+".src", "netgrip-vlan"+strconv.Itoa(n.VID))
		set("firewall."+fwd+".dest", internetZone())
	}

	// Friendly name, kept out of network/dhcp.
	set(vlanNameSection(n.VID), "vlan")
	set(vlanNameSection(n.VID)+".vid", strconv.Itoa(n.VID))
	set(vlanNameSection(n.VID)+".name", n.Name)

	ops = append(ops,
		executor.Op{Kind: "uci_commit", Args: []string{"network"}},
		executor.Op{Kind: "uci_commit", Args: []string{"dhcp"}},
		executor.Op{Kind: "uci_commit", Args: []string{"firewall"}},
		executor.Op{Kind: "uci_commit", Args: []string{"netgrip"}},
	)
	return ops
}

// SaveVLANNetwork creates or updates one VLAN network. Snapshots of network,
// dhcp and firewall are taken first; any failure restores all three.
func SaveVLANNetwork(n VLANNetwork) ([]VLANNetwork, bool, error) {
	caps := VLANCapabilitiesForThisNode()
	if !caps.Writable {
		return ProbeVLANNetworks(), false, fmt.Errorf("%s", caps.Reason)
	}
	if err := validateNetworkFor(caps, n); err != nil {
		return ProbeVLANNetworks(), false, err
	}
	bridge := LANBridge()
	networkShow := uciShowPkg("network")
	sections := parseUCIShow(networkShow, "network")
	if protectedVIDs(sections, bridge)[n.VID] {
		return ProbeVLANNetworks(), false, fmt.Errorf("VLAN %d carries this router's own LAN and cannot be edited here", n.VID)
	}
	if known := vlanNetworkPorts(); len(known) > 0 {
		for _, p := range append(append([]string{}, n.Ports...), n.Trunks...) {
			if !known[p] {
				return ProbeVLANNetworks(), false, fmt.Errorf("port %q does not exist on this switch", p)
			}
		}
	}
	if caps.Routing {
		if err := vlanNetworkConflicts(n); err != nil {
			return ProbeVLANNetworks(), false, err
		}
	}

	// Switch membership first, through the existing, tested path.
	members := make([]VLANPort, 0, len(n.Ports)+len(n.Trunks))
	for _, p := range n.Ports {
		members = append(members, VLANPort{Port: p, PVID: true})
	}
	for _, p := range n.Trunks {
		members = append(members, VLANPort{Port: p, Tagged: true})
	}
	if _, _, err := SetVLAN(VLANEdit{VID: n.VID, Ports: members}); err != nil {
		return ProbeVLANNetworks(), false, err
	}

	// A switch does not route: the switch membership is the whole network.
	if !caps.Routing {
		return ProbeVLANNetworks(), false, nil
	}

	snapNetwork, err := executor.Snapshot("network")
	if err != nil {
		return ProbeVLANNetworks(), false, err
	}
	snapDHCP, err := executor.Snapshot("dhcp")
	if err != nil {
		return ProbeVLANNetworks(), false, err
	}
	snapFirewall, err := executor.Snapshot("firewall")
	if err != nil {
		return ProbeVLANNetworks(), false, err
	}

	iface := VLANInterfaceSection(parseUCIShow(uciShowPkg("network"), "network"), bridge, n.VID)
	if iface == "" {
		iface = fmt.Sprintf("vlan%d", n.VID)
	}

	restore := func() {
		_ = executor.Restore("network", snapNetwork)
		_ = executor.Restore("dhcp", snapDHCP)
		_ = executor.Restore("firewall", snapFirewall)
		reloadNetworkStack()
	}

	if err := executor.Apply(vlanNetworkOps(n, iface), nil); err != nil {
		restore()
		return ProbeVLANNetworks(), true, err
	}
	reloadNetworkStack()

	if !vlanNetworkUp(iface) {
		restore()
		return ProbeVLANNetworks(), true, fmt.Errorf("the network did not come up; previous configuration restored")
	}
	return ProbeVLANNetworks(), false, nil
}

// DeleteVLANNetwork removes the layer 3 pieces and then the switch VLAN.
func DeleteVLANNetwork(vid int) ([]VLANNetwork, bool, error) {
	bridge := LANBridge()
	sections := parseUCIShow(uciShowPkg("network"), "network")
	if protectedVIDs(sections, bridge)[vid] {
		return ProbeVLANNetworks(), false, fmt.Errorf("VLAN %d carries this router's own LAN and cannot be deleted", vid)
	}
	iface := VLANInterfaceSection(sections, bridge, vid)
	if iface == "" {
		return ProbeVLANNetworks(), false, fmt.Errorf("VLAN %d has no network to delete", vid)
	}

	snapNetwork, err := executor.Snapshot("network")
	if err != nil {
		return ProbeVLANNetworks(), false, err
	}
	snapDHCP, err := executor.Snapshot("dhcp")
	if err != nil {
		return ProbeVLANNetworks(), false, err
	}
	snapFirewall, err := executor.Snapshot("firewall")
	if err != nil {
		return ProbeVLANNetworks(), false, err
	}
	restore := func() {
		_ = executor.Restore("network", snapNetwork)
		_ = executor.Restore("dhcp", snapDHCP)
		_ = executor.Restore("firewall", snapFirewall)
		reloadNetworkStack()
	}

	firewall := parseUCIShow(uciShowPkg("firewall"), "firewall")
	zone := vlanZoneFor(firewall, iface)
	ops := []executor.Op{}
	zoneName := ""
	if zone != "" {
		zoneName = firewall[zone].Option("name")
	}
	for name, f := range firewall {
		if f.Type == "forwarding" && zoneName != "" && (f.Option("src") == zoneName || f.Option("dest") == zoneName) {
			ops = append(ops, executor.Op{Kind: "uci_delete", Args: []string{"firewall." + name}})
		}
	}
	if zone != "" {
		ops = append(ops, executor.Op{Kind: "uci_delete", Args: []string{"firewall." + zone}})
	}
	dhcp := parseUCIShow(uciShowPkg("dhcp"), "dhcp")
	if d := vlanDHCPFor(dhcp, iface); d != "" {
		ops = append(ops, executor.Op{Kind: "uci_delete", Args: []string{"dhcp." + d}})
	}
	ops = append(ops, executor.Op{Kind: "uci_delete", Args: []string{"network." + iface}})
	for _, key := range []string{vlanNameSection(vid) + ".name", vlanNameSection(vid) + ".vid", vlanNameSection(vid)} {
		if uciSectionExists(key) {
			ops = append(ops, executor.Op{Kind: "uci_delete", Args: []string{key}})
		}
	}
	ops = append(ops,
		executor.Op{Kind: "uci_commit", Args: []string{"network"}},
		executor.Op{Kind: "uci_commit", Args: []string{"dhcp"}},
		executor.Op{Kind: "uci_commit", Args: []string{"firewall"}},
		executor.Op{Kind: "uci_commit", Args: []string{"netgrip"}},
	)
	if err := executor.Apply(ops, nil); err != nil {
		restore()
		return ProbeVLANNetworks(), true, err
	}
	// The interface is gone, so the switch VLAN can be removed safely.
	if _, _, err := DeleteVLAN(vid); err != nil {
		restore()
		return ProbeVLANNetworks(), true, err
	}
	reloadNetworkStack()
	return ProbeVLANNetworks(), false, nil
}

func reloadNetworkStack() {
	executor.Run(executor.Op{Kind: "initd", Args: []string{"network", "reload"}})
	executor.Run(executor.Op{Kind: "initd", Args: []string{"firewall", "reload"}})
	executor.Run(executor.Op{Kind: "initd", Args: []string{"dnsmasq", "restart"}})
}

// vlanNetworkUp asks ubus whether the interface came up.
func vlanNetworkUp(iface string) bool {
	for i := 0; i < 16; i++ {
		out, err := exec.Command("ubus", "call", "network.interface."+iface, "status").Output()
		if err == nil {
			var st struct {
				Up bool `json:"up"`
			}
			if json.Unmarshal(out, &st) == nil && st.Up {
				return true
			}
		}
		time.Sleep(500 * time.Millisecond)
	}
	return false
}
