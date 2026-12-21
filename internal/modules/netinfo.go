package modules

import (
	"encoding/json"
	"os"
	"strconv"
	"strings"

	"github.com/gnacho/netgrip/internal/ubus"
)

// IfaceCounters are the raw /proc/net/dev counters of one interface.
type IfaceCounters struct {
	Name    string `json:"name"`
	RxBytes int64  `json:"rx_bytes"`
	TxBytes int64  `json:"tx_bytes"`
}

// isWirelessNetdev reports whether a netdev belongs to a wireless phy.
func isWirelessNetdev(name string) bool {
	_, err := os.Stat("/sys/class/net/" + name + "/phy80211")
	return err == nil
}

// isPhysicalEthPort reports whether a netdev is a real ethernet port, asking
// the kernel instead of matching its name: port names are board-specific
// (lan1, wan2, sfp1, port3, enp2s0 on x86), so a fixed name pattern
// silently hides every port on a router that names them differently. A
// port qualifies when it is ARPHRD_ETHER (type 1), is not a virtual device
// (bridges, VLANs and tunnels live under /devices/virtual) and is not a
// wireless netdev.
func isPhysicalEthPort(name string) bool {
	data, err := os.ReadFile("/sys/class/net/" + name + "/type")
	if err != nil || strings.TrimSpace(string(data)) != "1" {
		return false
	}
	target, err := os.Readlink("/sys/class/net/" + name)
	if err != nil || strings.Contains(target, "/virtual/") {
		return false
	}
	return !isWirelessNetdev(name)
}

// NetDevCounters parses /proc/net/dev for the interfaces worth reporting:
// the physical ports, the LAN bridge and the wireless netdevs.
func NetDevCounters() []IfaceCounters {
	data, err := os.ReadFile("/proc/net/dev")
	if err != nil {
		return []IfaceCounters{}
	}
	bridge := LANBridge()
	var counters []IfaceCounters
	for _, line := range strings.Split(string(data), "\n") {
		parts := strings.SplitN(line, ":", 2)
		if len(parts) != 2 {
			continue
		}
		name := strings.TrimSpace(parts[0])
		if name != bridge && !isPhysicalEthPort(name) && !isWirelessNetdev(name) {
			continue
		}
		fields := strings.Fields(parts[1])
		if len(fields) < 9 {
			continue
		}
		rx, _ := strconv.ParseInt(fields[0], 10, 64)
		tx, _ := strconv.ParseInt(fields[8], 10, 64)
		counters = append(counters, IfaceCounters{Name: name, RxBytes: rx, TxBytes: tx})
	}
	if counters == nil {
		return []IfaceCounters{}
	}
	return counters
}

// EthDevice is one device learned on a port, with its name when it can
// be resolved (dnsmasq leases when the router runs DHCP).
type EthDevice struct {
	MAC  string `json:"mac"`
	Name string `json:"name,omitempty"`
}

// EthPort is one physical ethernet port with its link state and the
// devices the switch has learned on it.
type EthPort struct {
	Name string `json:"name"`
	Wan  bool   `json:"wan"`
	// BoardWan is the port the board declares as its WAN in /etc/board.json,
	// regardless of whether the link is up. Unlike Wan, which is only true
	// while the WAN interface is alive, BoardWan lets the Overview name the
	// WAN port even when it is down, instead of inventing an uplink out of a
	// LAN port that happens to have clients on it (#1319).
	BoardWan  bool        `json:"board_wan"`
	Up        bool        `json:"up"`
	SpeedMbps int         `json:"speed_mbps"`
	Devices   []EthDevice `json:"devices"`
	// RXBytes and TXBytes are the port counters read from /proc/net/dev in
	// the same pass: the panel polls this endpoint, and comparing two reads
	// is what lets the port LEDs blink with real traffic instead of looping
	// a decorative animation.
	RXBytes int64 `json:"rx_bytes"`
	TXBytes int64 `json:"tx_bytes"`
}

// The two inputs the WAN port resolution depends on, behind seams. Both read
// the kernel directly - ubus for the active interface, /sys/class/net for what
// counts as a port - which is why only linkParents and physicalParent had
// tests: the function that wires them together could not be exercised without
// a board, so the reported case (#1319) was only ever reasoned about.
var (
	activeWANDevice = ubus.ActiveWANDevice
	physicalEthPort = isPhysicalEthPort
)

// SetWANPortSeamsForTest swaps the active-device and physical-port lookups, so
// a board's topology can be described instead of being present.
func SetWANPortSeamsForTest(t testT, device func() string, physical func(string) bool) {
	t.Helper()
	oldDevice, oldPhysical := activeWANDevice, physicalEthPort
	activeWANDevice, physicalEthPort = device, physical
	t.Cleanup(func() { activeWANDevice, physicalEthPort = oldDevice, oldPhysical })
}

// wanPortBaseFrom resolves the physical port name that carries the active WAN
// uplink, so EthPorts can mark it dynamically instead of assuming the port is
// named "wan" (routers with more than one port, or where the physical WAN port
// has a different name - e.g. a PPPoE uplink wired to "lan1" while a cellular
// failover interface is named "wan" with no Ethernet port at all - both of
// which occur in the wild).
//
// It takes the `ip -o link` output so a caller that already has it does not pay
// for a second call, and reads it itself when given "".
//
// Three ways to reach the port, in the order they are cheap. The device may
// already be a port; a VLAN may be named after its parent (wan.20 -> wan); or
// the parent may be named something else entirely (wan.20@eth1), which is the
// case that left the uplink on no port at all until #1321 and only `ip -o link`
// can answer.
//
// What it returns when none of that resolves is the device name itself, not "".
// Deliberate, and worth stating because the old doc comment promised the
// opposite: a caller comparing it against port names finds no match either way,
// but a caller naming the uplink gets "wan.20" rather than a blank, and the
// Overview prefers the board declaration over both (#1322).
func wanPortBaseFrom(ipLink string) string {
	device := activeWANDevice()
	if device == "" {
		return ""
	}
	if physicalEthPort(device) {
		return device
	}
	if i := strings.LastIndexByte(device, '.'); i > 0 {
		if base := device[:i]; physicalEthPort(base) {
			return base
		}
	}
	if ipLink == "" {
		if out, err := deadlineOutput("ip", "-o", "link"); err == nil {
			ipLink = string(out)
		}
	}
	if p := physicalParent(device, linkParents(ipLink), physicalEthPort); p != "" {
		return p
	}
	return device
}

// linkParents maps a netdev to the one it rides on, read from the name@parent
// form of `ip -o link`. VLANs and other stacked devices name their parent
// there, which is the only place the real chain shows up when the names do
// not match (wan.20@eth1).
func linkParents(ipLink string) map[string]string {
	parents := map[string]string{}
	for _, line := range strings.Split(ipLink, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 {
			continue
		}
		n := strings.TrimSuffix(fields[1], ":")
		if i := strings.LastIndexByte(n, '@'); i > 0 {
			parents[n[:i]] = n[i+1:]
		}
	}
	return parents
}

// physicalParent walks up the parent chain until it reaches a physical port.
// The hop limit is there because the map comes from parsed output: a device
// that names itself as its parent would otherwise loop forever.
func physicalParent(device string, parents map[string]string, physical func(string) bool) string {
	for i := 0; i < 8; i++ {
		parent, ok := parents[device]
		if !ok || parent == "" || parent == device {
			return ""
		}
		if physical(parent) {
			return parent
		}
		device = parent
	}
	return ""
}

// wanPortName is wanPortBaseFrom with the conventional fallback, for callers
// that need a port to act on even when no WAN interface is currently up -
// an AP-mode router has none, and that is exactly when the mode switch
// needs to name the port.
func wanPortName() string {
	return wanPortNameFrom("")
}

// wanPortNameFrom is wanPortName for a caller that already read `ip -o link`.
func wanPortNameFrom(ipLink string) string {
	if p := wanPortBaseFrom(ipLink); p != "" {
		return p
	}
	return "wan"
}

// wanPhysicalPort is the port the WAN cable lands on, resolved from the board
// description first. The live uplink is not a stable source: in AP mode it
// resolves to the LAN bridge, so the mode probe ended up asking whether
// br-lan was a slave of itself and never saw the AP it had just applied
// (measured on a lab router, #819).
func wanPhysicalPort() string {
	if p := boardWanPort(readBoardJSON()); p != "" {
		return p
	}
	return wanPortName()
}

// boardWanPort is the pure half of wanPhysicalPort: OpenWrt writes the ports
// it found at first boot to /etc/board.json, so it keeps naming the WAN port
// after the running configuration stops declaring one.
func boardWanPort(data []byte) string {
	var board struct {
		Network struct {
			Wan struct {
				Device string   `json:"device"`
				Ports  []string `json:"ports"`
			} `json:"wan"`
		} `json:"network"`
	}
	if err := json.Unmarshal(data, &board); err != nil {
		return ""
	}
	if d := board.Network.Wan.Device; d != "" {
		return d
	}
	if len(board.Network.Wan.Ports) > 0 {
		return board.Network.Wan.Ports[0]
	}
	return ""
}

// wanPortFlags computes the two WAN marks of a physical port: wan is the
// active uplink (true only while the WAN interface is alive, wanActive), and
// board is the port the board declares as WAN in /etc/board.json, whatever the
// link state. Keeping them apart is what lets the Overview name a WAN port
// that is down instead of inventing an uplink from a LAN port with clients
// (#1319).
func wanPortFlags(base, wanBase, boardWan string, wanActive bool) (wan, board bool) {
	return base == wanBase && wanActive, boardWan != "" && base == boardWan
}

// readBoardJSON returns /etc/board.json, or nil when the board has none (x86,
// some vendor images).
func readBoardJSON() []byte {
	data, err := os.ReadFile("/etc/board.json")
	if err != nil {
		return nil
	}
	return data
}

// linkMasters returns the netdevs that are the master of a physical port:
// on DSA switches the user ports show up as lanX@<master>, where <master>
// is the SoC uplink rather than a user port, so EthPorts skips it.
//
// The master is only taken from an '@' link whose left side is itself a
// physical port. A VLAN riding on a user port (wan.20@wan on a PPPoE
// gateway) names that port too, and treating it as an uplink removed the
// WAN port from the chassis entirely (#609).
func linkMasters(ipLink string, physical func(string) bool) map[string]bool {
	masters := map[string]bool{}
	for _, line := range strings.Split(ipLink, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 {
			continue
		}
		n := strings.TrimSuffix(fields[1], ":")
		i := strings.LastIndexByte(n, '@')
		if i < 0 {
			continue
		}
		if physical(n[:i]) {
			masters[n[i+1:]] = true
		}
	}
	return masters
}

// EthPorts lists the physical ports with link state, speed and the
// devices learned on each (names resolved from DHCP leases when present).
// The link that only exists to carry a DSA port to the SoC is excluded
// (see linkMasters).
func EthPorts() []EthPort {
	out, err := deadlineOutput("ip", "-o", "link")
	if err != nil {
		return []EthPort{}
	}
	fdb := bridgeFdb()
	names := leaseNames()
	wanBase := wanPortNameFrom(string(out))
	boardWan := boardWanPort(readBoardJSON())
	wanActive := WanPortActive()
	netdev := map[string]IfaceCounters{}
	for _, c := range NetDevCounters() {
		netdev[c.Name] = c
	}

	masters := linkMasters(string(out), isPhysicalEthPort)

	var ports []EthPort
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 {
			continue
		}
		full := strings.TrimSuffix(fields[1], ":")
		base := full
		if i := strings.LastIndexByte(full, '@'); i >= 0 {
			base = full[:i]
		}
		if !isPhysicalEthPort(base) {
			continue
		}
		if masters[base] {
			continue // switch uplink, not a user port
		}
		port := EthPort{Name: base, Devices: []EthDevice{}}
		port.Wan, port.BoardWan = wanPortFlags(base, wanBase, boardWan, wanActive)
		if c, ok := netdev[base]; ok {
			port.RXBytes = c.RxBytes
			port.TXBytes = c.TxBytes
		}
		port.Up = strings.Contains(line, "LOWER_UP")
		if speed, err := os.ReadFile("/sys/class/net/" + base + "/speed"); err == nil {
			if mbps, err := strconv.Atoi(strings.TrimSpace(string(speed))); err == nil && mbps > 0 {
				port.SpeedMbps = mbps
			}
		}
		if macs, ok := fdb[base]; ok {
			for _, mac := range macs {
				port.Devices = append(port.Devices, EthDevice{MAC: mac, Name: names[mac]})
			}
		}
		ports = append(ports, port)
	}
	if ports == nil {
		return []EthPort{}
	}
	return ports
}

// leaseNames maps MAC -> hostname from the dnsmasq leases file (empty on
// routers without dnsmasq, like dumb APs).
func leaseNames() map[string]string {
	leases, err := ubusLeases()
	if err != nil {
		return map[string]string{}
	}
	names := map[string]string{}
	for _, l := range leases {
		if l.Hostname != "" && l.Hostname != "*" {
			names[strings.ToLower(l.MAC)] = l.Hostname
		}
	}
	return names
}

func ubusLeases() ([]ubus.Lease, error) {
	return ubus.ReadLeases("/tmp/dhcp.leases")
}

// bridgeFdb returns the learned MACs grouped by port name, via
// `brctl showmacs` against the configured LAN bridge, falling back to the
// conventional names (br-lan, then br0 as used by GLuON) when the config
// resolves to something that isn't up. The port numbers in showmacs are
// the low byte of the kernel
// port_id, resolved via /sys/class/net/<bridge>/brif/<dev>/port_id
// (verified on an ipq807x DSA switch: brctl show order is NOT the port
// order).
func bridgeFdb() map[string][]string {
	for _, bridge := range []string{LANBridge(), "br-lan", "br0"} {
		if bridge == "" {
			continue
		}
		if fdb := fdbFromBrctl(bridge); fdb != nil {
			return fdb
		}
	}
	return map[string][]string{}
}

func fdbFromBrctl(bridge string) map[string][]string {
	// port number (low byte of port_id) -> interface name
	brifDir := "/sys/class/net/" + bridge + "/brif"
	entries, err := os.ReadDir(brifDir)
	if err != nil {
		return nil
	}
	portNames := map[int]string{}
	for _, e := range entries {
		data, err := os.ReadFile(brifDir + "/" + e.Name() + "/port_id")
		if err != nil {
			continue
		}
		id, err := strconv.ParseInt(strings.TrimSpace(string(data)), 0, 64)
		if err != nil {
			continue
		}
		portNames[int(id&0xff)] = e.Name()
	}

	out, err := deadlineOutput("brctl", "showmacs", bridge)
	if err != nil {
		return nil
	}
	return parseBrctlShowmacs(string(out), portNames)
}

// parseBrctlShowmacs groups the learned MACs by port name. Under VLAN
// filtering the bridge keeps one FDB entry per (port, VLAN, MAC) and brctl
// prints no VLAN column, so a trunked device shows up once per VLAN it
// carries - a switch on seven VLANs appeared seven times in the client
// list. Each port keeps one entry per MAC; a MAC learned on two different
// ports is still reported on both, which is what loop detection looks for.
func parseBrctlShowmacs(out string, portNames map[int]string) map[string][]string {
	fdb := map[string][]string{}
	seen := map[string]bool{}
	for _, line := range strings.Split(out, "\n")[1:] {
		fields := strings.Fields(line)
		if len(fields) < 3 || fields[2] == "yes" {
			continue
		}
		portNo, err := strconv.Atoi(fields[0])
		if err != nil {
			continue
		}
		name, ok := portNames[portNo]
		if !ok {
			continue
		}
		key := name + "\x00" + fields[1]
		if seen[key] {
			continue
		}
		seen[key] = true
		fdb[name] = append(fdb[name], fields[1])
	}
	return fdb
}
