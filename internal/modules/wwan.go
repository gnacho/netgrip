package modules

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gnacho/netgrip/internal/executor"
)

// WAN over USB (#1102), first slice: phone tethering and USB Ethernet
// adapters, which need nothing beyond the kernel modules the image already
// ships or that Services installs. Cellular modems (qmi/mbim) are reported
// with what they need instead of being half-configured.
//
// Detection is sysfs, not `lsusb`: what matters is a network interface whose
// device sits on the USB bus, and that is /sys/class/net/<if>/device pointing
// into /usbN/. Verified on a real adapter (enp198s0f0u2 -> .../usb4/4-2).
var sysClassNet = "/sys/class/net"

// usbWanDrivers are the drivers a plain DHCP client handles: Android RNDIS
// (rndis_host) and NCM (cdc_ncm, which is what a Pixel 6 or newer uses),
// USB-Ethernet adapters (cdc_ether and the usual chipsets), and NCM modems in
// their default mode.
//
// The iPhone is not one of them, which the comment here used to claim: it
// tethers through ipheth and needs usbmuxd running to pair before any
// interface shows up. An unknown driver falls back to dhcp below, which is
// what ipheth wants, so the iPhone works once its driver and daemon are
// installed (the usbiphone catalog entry, #1567).
var usbWanDrivers = map[string]string{
	"rndis_host":     "dhcp",
	"cdc_ether":      "dhcp",
	"cdc_ncm":        "dhcp",
	"huawei_cdc_ncm": "dhcp",
	"r8152":          "dhcp",
	"ax88179_178a":   "dhcp",
	"cdc_subset":     "dhcp",
}

// modemDrivers need a protocol the panel does not configure yet. Named so the
// page can say what to install instead of offering a button that fails.
var modemDrivers = map[string]string{
	"qmi_wwan":   "qmi",
	"cdc_mbim":   "mbim",
	"option":     "ppp",
	"cdc_acm":    "ppp",
	"hso":        "ppp",
	"sierra":     "ppp",
	"sierra_net": "ppp",
}

// WwanInterface is one USB network interface and how the panel could use it.
type WwanInterface struct {
	Name   string `json:"name"`
	Driver string `json:"driver,omitempty"`
	// Proto is the network protocol that would work: dhcp for tethering,
	// qmi/mbim/ppp for a modem (reported, not offered).
	Proto string `json:"proto,omitempty"`
	// Modem is true when Proto is not dhcp: the panel does not configure it.
	Modem bool `json:"modem"`
	Up    bool `json:"up"`
	// Section is the network UCI section using this device, empty when none.
	Section string `json:"section,omitempty"`
	// Managed is true when that section is the one the panel created.
	Managed bool `json:"managed"`
	// Missing is true when the section is configured and the device is not
	// plugged in: it connects by itself when it comes back, and it can still
	// be removed.
	Missing bool `json:"missing,omitempty"`
}

// WwanProbe is the whole view.
type WwanProbe struct {
	Interfaces []WwanInterface `json:"interfaces"`
	// ControlDevices are the QMI control nodes (/dev/cdc-wdmN) present, and
	// QMI is whether uqmi is installed: a modem row is a dead end without
	// both, so the page says which one is missing.
	ControlDevices []string `json:"control_devices,omitempty"`
	QMI            bool     `json:"qmi"`
	MBIM           bool     `json:"mbim"`
	// PPP is whether comgt is installed, and Serials the tty devices a
	// serial modem exposes. A 3g interface dials over one of those.
	PPP     bool     `json:"ppp"`
	Serials []string `json:"serials,omitempty"`
	// SerialInterface is the 3g interface in the configuration, if any: it
	// does not show up in the interface list because PPP creates pppN, not a
	// USB net device.
	SerialInterface *SerialModem `json:"serial_interface,omitempty"`
}

// SerialModem is the PPP interface written by the panel (or found in UCI).
type SerialModem struct {
	Section string `json:"section"`
	Device  string `json:"device,omitempty"`
	APN     string `json:"apn,omitempty"`
	Managed bool   `json:"managed"`
}

// usbDevicePath returns the resolved device directory and whether it is on
// the USB bus.
func usbDevicePath(root, ifname string) (string, bool) {
	link := filepath.Join(root, ifname, "device")
	target, err := filepath.EvalSymlinks(link)
	if err != nil {
		return "", false
	}
	return target, strings.Contains(target, "/usb")
}

// readDriver reads DRIVER= from the interface's uevent.
func readDriver(devicePath string) string {
	data, err := os.ReadFile(filepath.Join(devicePath, "uevent"))
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(data), "\n") {
		if v, ok := strings.CutPrefix(line, "DRIVER="); ok {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// wwanSectionPrefix marks the sections the panel creates, so "Managed" never
// depends on guessing from the device name.
const wwanSectionPrefix = "wanusb"

// qmiSection and mbimSection are the ones the modem path writes. Kept apart
// from the prefix because each is a single interface, not one per adapter.
const (
	qmiSection  = "wwanqmi"
	mbimSection = "wwanmbim"
	pppSection  = "wwan3g"
)

// wwanManaged says whether the panel created this section, which is what
// decides if removing it is ours to offer.
func wwanManaged(section string) bool {
	return strings.HasPrefix(section, wwanSectionPrefix) || section == qmiSection || section == mbimSection || section == pppSection
}

// wwanInterfaces scans sysfs and pairs each USB interface with the network
// section that uses it, if any.
func wwanInterfaces(root string, networkShow string) []WwanInterface {
	entries, err := os.ReadDir(root)
	if err != nil {
		return []WwanInterface{}
	}
	sections := parseUCIShow(networkShow, "network")
	usedBy := map[string]uciSection{}
	for _, s := range sections {
		if s.Type != "interface" {
			continue
		}
		dev := s.Option("device")
		if dev == "" {
			dev = s.Option("ifname")
		}
		if dev != "" {
			usedBy[dev] = s
		}
	}
	out := []WwanInterface{}
	for _, entry := range entries {
		name := entry.Name()
		if name == "lo" {
			continue
		}
		device, ok := usbDevicePath(root, name)
		if !ok {
			continue
		}
		iface := WwanInterface{Name: name, Driver: readDriver(device)}
		if proto, ok := usbWanDrivers[iface.Driver]; ok {
			iface.Proto = proto
		} else if proto, ok := modemDrivers[iface.Driver]; ok {
			iface.Proto = proto
			iface.Modem = true
		} else {
			// An unknown USB net driver: DHCP is the only safe guess, and
			// the page says so by showing the driver.
			iface.Proto = "dhcp"
		}
		iface.Up = usbLinkUp(root, name)
		if s, ok := usedBy[name]; ok {
			iface.Section = findSectionName(sections, s)
			iface.Managed = wwanManaged(iface.Section)
		}
		out = append(out, iface)
	}
	for name, s := range sections {
		dev := s.Option("device")
		if s.Type != "interface" || !strings.HasPrefix(name, wwanSectionPrefix) || dev == "" {
			continue
		}
		if _, err := os.Stat(filepath.Join(root, dev)); err == nil {
			continue
		}
		out = append(out, WwanInterface{Name: dev, Proto: s.Option("proto"), Section: name, Managed: true, Missing: true})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// usbLinkUp reads the link state. cdc_ether and rndis_host report operstate
// "unknown" while they work, so for those the carrier decides.
func usbLinkUp(root, name string) bool {
	read := func(file string) string {
		data, err := os.ReadFile(filepath.Join(root, name, file))
		if err != nil {
			return ""
		}
		return strings.TrimSpace(string(data))
	}
	switch read("operstate") {
	case "up":
		return true
	case "unknown":
		return read("carrier") == "1"
	}
	return false
}

// findSectionName locates the key a parsed section came from.
func findSectionName(sections map[string]uciSection, want uciSection) string {
	for name, s := range sections {
		if s.Type == want.Type && s.Option("device") == want.Option("device") && s.Option("ifname") == want.Option("ifname") {
			return name
		}
	}
	return ""
}

// qmiControls lists the QMI control devices. A modem exposes one cdc-wdm
// node next to its network interface; without it no qmi protocol can run.
func qmiControls() []string {
	matches, _ := filepath.Glob("/dev/cdc-wdm*")
	out := make([]string, 0, len(matches))
	for _, m := range matches {
		if fi, err := os.Stat(m); err == nil && !fi.IsDir() {
			out = append(out, m)
		}
	}
	sort.Strings(out)
	return out
}

// qmiClientAvailable is a var so a test can answer it without the binary.
var qmiClientAvailable = uqmiAvailable

// uqmiAvailable reports whether the client the qmi protocol shells out to is
// installed. The protocol fails with a bare "not found" without it.
func uqmiAvailable() bool {
	for _, p := range []string{"/usr/bin/uqmi", "/usr/sbin/uqmi"} {
		if _, err := os.Stat(p); err == nil {
			return true
		}
	}
	return false
}

// umbimAvailable reports whether the MBIM client is installed. The package
// installs it in /sbin, not /usr/bin.
func umbimAvailable() bool {
	for _, p := range []string{"/sbin/umbim", "/usr/sbin/umbim", "/usr/bin/umbim"} {
		if _, err := os.Stat(p); err == nil {
			return true
		}
	}
	return false
}

// mbimClientAvailable is a var so a test can answer it without the binary.
var mbimClientAvailable = umbimAvailable

// invalidateNetworkCache drops the cached `uci show network`/`firewall`.
// Without it the probe that answers a write reads the state from before the
// write for up to two seconds, and the page shows the change as if it had
// not happened.
func invalidateNetworkCache() {
	InvalidateKey("ucishow|network")
	InvalidateKey("ucishow|firewall")
}

// modemUpWithin waits longer than the VLAN post-check: a cellular interface
// has to register on the network and negotiate a PDP/PDN context, which
// routinely takes more than the 8 seconds a VLAN needs. Rolling back a modem
// that would have connected in fifteen seconds is the failure to avoid.
func modemUpWithin(iface string) bool {
	deadline := time.Now().Add(45 * time.Second)
	for time.Now().Before(deadline) {
		if waitInterfaceUp(iface) {
			return true
		}
		// vlanNetworkUp already sleeps between its own attempts; one extra
		// pause here keeps the whole wait bounded without busy looping.
		time.Sleep(500 * time.Millisecond)
	}
	return false
}

// serialDevices lists the tty nodes a serial modem can appear on.
func serialDevices() []string {
	out := []string{}
	for _, pattern := range []string{"/dev/ttyUSB*", "/dev/ttyACM*"} {
		matches, _ := filepath.Glob(pattern)
		for _, m := range matches {
			if fi, err := os.Stat(m); err == nil && !fi.IsDir() {
				out = append(out, m)
			}
		}
	}
	sort.Strings(out)
	return out
}

// comgtAvailable reports whether the 3g chat client is installed.
func comgtAvailable() bool {
	for _, p := range []string{"/usr/bin/comgt", "/usr/bin/gcom", "/bin/comgt"} {
		if _, err := os.Stat(p); err == nil {
			return true
		}
	}
	return false
}

// comgtInstalled and serialNodes are seams for the tests.
var (
	comgtInstalled = comgtAvailable
	serialNodes    = serialDevices
)

// serialModemFrom finds a 3g interface section.
func serialModemFrom(sections map[string]uciSection) *SerialModem {
	for name, s := range sections {
		if s.Type != "interface" || s.Option("proto") != "3g" {
			continue
		}
		return &SerialModem{
			Section: name,
			Device:  s.Option("device"),
			APN:     s.Option("apn"),
			Managed: wwanManaged(name),
		}
	}
	return nil
}

// ProbeWwan reads the interfaces and the network config.
func ProbeWwan() WwanProbe {
	networkShow, _ := uciShowCached("network")
	return WwanProbe{
		SerialInterface: serialModemFrom(parseUCIShow(networkShow, "network")),
		Interfaces:      wwanInterfaces(sysClassNet, networkShow),
		ControlDevices:  qmiControls(),
		QMI:             qmiClientAvailable(),
		MBIM:            mbimClientAvailable(),
		PPP:             comgtInstalled(),
		Serials:         serialNodes(),
	}
}

// wanZoneSection finds the firewall zone section facing the internet, which
// is where a new WAN interface has to be listed or it gets no NAT. Section
// key, not the zone's display name: they usually match, but only the key is
// usable in a uci_set.
// wanZoneForNewUplink is the gate both create paths go through: it returns the
// zone a new uplink must join, or an error saying why there is none. Refusing
// is the right answer in both cases, because an interface outside every zone
// gets no NAT and no forwarding: the panel used to create it, bring it up and
// report it as the working uplink while nothing behind the router could reach
// the internet through it (#1568). The two reasons are kept apart because the
// remedies are opposite: one is "try again", the other is "your firewall has
// no wan zone".
func wanZoneForNewUplink(what string) (string, error) {
	zone, read := wanZoneSection()
	if !read {
		return "", fmt.Errorf("could not read the firewall configuration, so %s was not touched: the uplink would have had no NAT and the network behind the router would not reach the internet through it", what)
	}
	if zone == "" {
		return "", fmt.Errorf("the firewall has no wan zone and no masquerading zone, so %s was not touched: without one the uplink would carry no NAT and the network behind the router would not reach the internet through it. Create a wan zone, or add it to a zone by hand", what)
	}
	return zone, nil
}

// wanZoneSection returns the zone to put a new uplink in, and whether the
// firewall configuration could be read at all. Both used to collapse into an
// empty string, and they are opposite cases: a router with no wan zone and no
// masquerading one is not routing, which is rare, while `uci show firewall`
// failing is a deadline away (uciExec goes through deadlineOutput) and says
// nothing about whether the zone exists. Creating an uplink in no zone means
// no NAT and no forwarding, so the LAN does not reach the internet through it
// (#1568).
func wanZoneSection() (string, bool) {
	out, ok := uciShowCached("firewall")
	if !ok {
		return "", false
	}
	return wanZoneFrom(parseUCIShow(out, "firewall")), true
}

// wanZoneFrom prefers the zone called wan. Any other zone that masquerades
// (a VPN has one too) only counts when there is no wan, and always the same
// one: the sections come from a map.
func wanZoneFrom(sections map[string]uciSection) string {
	fallback := ""
	for name, s := range sections {
		if s.Type != "zone" {
			continue
		}
		if s.Option("name") == "wan" {
			return name
		}
		if s.Option("masq") == "1" && (fallback == "" || name < fallback) {
			fallback = name
		}
	}
	return fallback
}

// firewallReloadOp has to follow any change to the networks of a zone. The
// hotplug script only reloads for a network fw4 already knew about, and it
// answers from the ruleset it loaded last, so a new interface would get no
// NAT and no forwarding.
var firewallReloadOp = executor.Op{Kind: "initd", Args: []string{"firewall", "reload"}}

// wwanFreeSection returns the first section not bound to a plugged adapter,
// and the metric that goes with it.
func wwanFreeSection(interfaces []WwanInterface) (string, int) {
	taken := map[string]bool{}
	for _, i := range interfaces {
		if i.Section != "" && !i.Missing {
			taken[i.Section] = true
		}
	}
	section := wwanSectionPrefix
	for n := 2; taken[section]; n++ {
		section = wwanSectionPrefix + strconv.Itoa(n)
	}
	return section, 20 + len(taken)
}

// wwanCreateOps writes a DHCP interface for the device and puts it in the wan
// zone. Metric 20 keeps a wired WAN ahead of the phone when both are up.
// Kept tolerant of an empty zone on purpose: the callers refuse one now
// (#1568), and the tests build these ops directly to show what each case
// produces.
func wwanCreateOps(ifname, section string, metric int, zoneSection string) []executor.Op {
	ops := []executor.Op{
		{Kind: "uci_set", Args: []string{"network." + section, "interface"}},
		{Kind: "uci_set", Args: []string{"network." + section + ".proto", "dhcp"}},
		{Kind: "uci_set", Args: []string{"network." + section + ".device", ifname}},
		{Kind: "uci_set", Args: []string{"network." + section + ".metric", strconv.Itoa(metric)}},
		{Kind: "uci_commit", Args: []string{"network"}},
	}
	if zoneSection != "" {
		ops = append(ops,
			// Out first: the section may be in the list from an adapter that
			// is no longer plugged in.
			executor.Op{Kind: "uci_del_list", Args: []string{"firewall." + zoneSection + ".network", section}},
			executor.Op{Kind: "uci_add_list", Args: []string{"firewall." + zoneSection + ".network", section}},
			executor.Op{Kind: "uci_commit", Args: []string{"firewall"}},
		)
	}
	ops = append(ops, executor.Op{Kind: "ifup", Args: []string{section}}, firewallReloadOp)
	return ops
}

// CreateWwan brings up a USB interface as DHCP WAN.
func CreateWwan(ifname string) (*WwanProbe, error) {
	if ifname == "" {
		return nil, fmt.Errorf("an interface is required")
	}
	probe := ProbeWwan()
	var target *WwanInterface
	for i := range probe.Interfaces {
		if probe.Interfaces[i].Name == ifname {
			target = &probe.Interfaces[i]
			break
		}
	}
	if target == nil || target.Missing {
		return &probe, fmt.Errorf("%s is not a USB network interface", ifname)
	}
	if target.Modem {
		return &probe, fmt.Errorf("%s is a %s modem: it needs the %s protocol, which the panel does not configure yet", ifname, target.Driver, target.Proto)
	}
	if target.Section != "" {
		return &probe, fmt.Errorf("%s is already used by the %s interface", ifname, target.Section)
	}
	section, metric := wwanFreeSection(probe.Interfaces)
	zone, err := wanZoneForNewUplink(ifname)
	if err != nil {
		return &probe, err
	}
	if err := executor.Apply(wwanCreateOps(ifname, section, metric, zone), nil); err != nil {
		return &probe, err
	}
	invalidateNetworkCache()
	after := ProbeWwan()
	return &after, nil
}

// wwanDeleteOps removes the panel's section from the zone and from network.
func wwanDeleteOps(section, zoneSection string) []executor.Op {
	ops := []executor.Op{}
	if zoneSection != "" {
		ops = append(ops,
			executor.Op{Kind: "uci_del_list", Args: []string{"firewall." + zoneSection + ".network", section}},
			executor.Op{Kind: "uci_commit", Args: []string{"firewall"}},
		)
	}
	ops = append(ops,
		executor.Op{Kind: "ifdown", Args: []string{section}},
		executor.Op{Kind: "uci_delete", Args: []string{"network." + section}},
		executor.Op{Kind: "uci_commit", Args: []string{"network"}},
		firewallReloadOp,
	)
	return ops
}

// DeleteWwan removes the interface the panel created. Anything else is left
// alone: a hand-made section is not ours to delete.
func DeleteWwan(section string) (*WwanProbe, error) {
	if !wwanManaged(section) {
		return nil, fmt.Errorf("%s was not created by the panel", section)
	}
	// A failed read only costs a dead section name in the zone's network
	// list, which fw4 ignores, and refusing to remove the interface would be
	// the worse half of the trade.
	zone, read := wanZoneSection()
	if !read {
		log.Printf("wwan: removing %s without reading the firewall: its name may stay in the zone's network list", section)
	}
	if err := executor.Apply(wwanDeleteOps(section, zone), nil); err != nil {
		probe := ProbeWwan()
		return &probe, err
	}
	invalidateNetworkCache()
	after := ProbeWwan()
	return &after, nil
}

// ModemRequest is what the page sends to bring up a cellular modem. The
// options are the ones the qmi protocol reads (verified in
// package/network/utils/uqmi/files/lib/netifd/proto/qmi.sh): device, apn,
// username, password, auth, pdptype.
type ModemRequest struct {
	Iface string `json:"iface"`
	// Protocol selects the client and the proto: "qmi" (uqmi) or "mbim"
	// (umbim). Empty infers it from the interface driver.
	Protocol string `json:"protocol,omitempty"`
	APN      string `json:"apn"`
	Username string `json:"username,omitempty"`
	Password string `json:"password,omitempty"`
	Auth     string `json:"auth,omitempty"`
	PDNType  string `json:"pdntype,omitempty"`
	// AllowRoaming is MBIM-only; qmi handles it through modes.
	AllowRoaming bool   `json:"allow_roaming,omitempty"`
	Control      string `json:"control,omitempty"`
	// Serial is the tty device of a PPP modem (/dev/ttyUSB0). Setting it
	// selects the 3g protocol, where Iface is not used: PPP creates its own
	// interface.
	Serial  string `json:"serial,omitempty"`
	Pincode string `json:"pincode,omitempty"`
	Service string `json:"service,omitempty"`
}

// modemProtocol normalises the request's protocol: driver based when empty,
// and only the two the panel actually configures.
func modemProtocol(req ModemRequest, driver string) (string, error) {
	if req.Serial != "" && (req.Protocol == "" || req.Protocol == "3g") {
		return "3g", nil
	}
	proto := req.Protocol
	if proto == "" {
		switch driver {
		case "cdc_mbim":
			proto = "mbim"
		default:
			proto = "qmi"
		}
	}
	switch proto {
	case "qmi", "mbim", "3g":
		return proto, nil
	}
	return "", fmt.Errorf("unknown modem protocol %q: qmi, mbim or 3g", proto)
}

// rePincode is the SIM PIN the chat script would send: 4 to 8 digits.
var rePincode = regexp.MustCompile(`^[0-9]{4,8}$`)

var reAPN = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9._-]{0,62}[A-Za-z0-9])?$`)

// ValidateModemRequest refuses what the modem would reject minutes later, or
// what would end up as an unexpected shell argument.
func ValidateModemRequest(req ModemRequest, controls []string) error {
	proto, err := modemProtocol(req, "")
	if err != nil {
		return err
	}
	if proto == "3g" {
		if req.Iface != "" {
			return fmt.Errorf("a 3g modem is dialled over its serial device; leave iface empty")
		}
		if req.Serial == "" {
			return fmt.Errorf("a serial device is required")
		}
		if len(controls) > 0 {
			// Not an error: the device may also expose a cdc-wdm node. The
			// serial path ignores it, and saying so would only confuse.
			_ = controls
		}
	} else if req.Iface == "" {
		return fmt.Errorf("an interface is required")
	}
	if req.APN == "" {
		return fmt.Errorf("an APN is required (the operator's data APN)")
	}
	if !reAPN.MatchString(req.APN) {
		return fmt.Errorf("%q does not look like an APN: letters, digits, dots, dashes and underscores", req.APN)
	}
	switch req.Auth {
	case "", "none", "pap", "chap", "both":
	default:
		return fmt.Errorf("auth must be pap, chap, both or none (got %q)", req.Auth)
	}
	switch req.PDNType {
	case "", "ipv4", "ipv6", "ipv4v6":
	default:
		return fmt.Errorf("pdntype must be ipv4, ipv6 or ipv4v6 (got %q)", req.PDNType)
	}
	if req.Pincode != "" && !rePincode.MatchString(req.Pincode) {
		return fmt.Errorf("a PIN is 4 to 8 digits")
	}
	if proto == "3g" {
		switch req.Service {
		case "", "umts", "gprs", "cdma", "evdo", "umts_only", "gprs_only":
		default:
			return fmt.Errorf("service must be umts, gprs, cdma, evdo, umts_only or gprs_only (got %q)", req.Service)
		}
		return nil
	}
	if len(controls) == 0 {
		return fmt.Errorf("there is no /dev/cdc-wdmN control device: the modem is not in QMI mode")
	}
	if req.Control != "" {
		found := false
		for _, c := range controls {
			if c == req.Control {
				found = true
			}
		}
		if !found {
			return fmt.Errorf("%s is not a control device on this router", req.Control)
		}
	}
	return nil
}

// modemCreateOps writes a qmi or mbim interface bound to the control device.
func modemCreateOps(req ModemRequest, proto, section, control, zone string) []executor.Op {
	device := control
	if proto == "3g" {
		device = req.Serial
	}
	ops := []executor.Op{
		{Kind: "uci_set", Args: []string{"network." + section, "interface"}},
		{Kind: "uci_set", Args: []string{"network." + section + ".proto", proto}},
		{Kind: "uci_set", Args: []string{"network." + section + ".device", device}},
		{Kind: "uci_set", Args: []string{"network." + section + ".apn", req.APN}},
		{Kind: "uci_set", Args: []string{"network." + section + ".metric", "20"}},
	}
	if proto == "3g" {
		if req.Service != "" {
			ops = append(ops, executor.Op{Kind: "uci_set", Args: []string{"network." + section + ".service", req.Service}})
		}
		if req.Pincode != "" {
			ops = append(ops, executor.Op{Kind: "uci_set", Args: []string{"network." + section + ".pincode", req.Pincode}})
		}
	}
	if req.Username != "" {
		ops = append(ops, executor.Op{Kind: "uci_set", Args: []string{"network." + section + ".username", req.Username}})
	}
	if req.Password != "" {
		ops = append(ops, executor.Op{Kind: "uci_set", Args: []string{"network." + section + ".password", req.Password}})
	}
	if req.Auth != "" {
		ops = append(ops, executor.Op{Kind: "uci_set", Args: []string{"network." + section + ".auth", req.Auth}})
	}
	if req.PDNType != "" {
		ops = append(ops, executor.Op{Kind: "uci_set", Args: []string{"network." + section + ".pdptype", req.PDNType}})
	}
	if proto == "mbim" && req.AllowRoaming {
		ops = append(ops, executor.Op{Kind: "uci_set", Args: []string{"network." + section + ".allow_roaming", "1"}})
	}
	ops = append(ops, executor.Op{Kind: "uci_commit", Args: []string{"network"}})
	if zone != "" {
		ops = append(ops,
			executor.Op{Kind: "uci_del_list", Args: []string{"firewall." + zone + ".network", section}},
			executor.Op{Kind: "uci_add_list", Args: []string{"firewall." + zone + ".network", section}},
			executor.Op{Kind: "uci_commit", Args: []string{"firewall"}},
		)
	}
	if !protoRegistered(proto) {
		// The client was installed after boot, which is the usual case: ifup
		// alone would leave the interface without a protocol for good.
		ops = append(ops, executor.Op{Kind: "initd", Args: []string{"network", "restart"}}, firewallReloadOp)
		return ops
	}
	ops = append(ops, executor.Op{Kind: "ifup", Args: []string{section}}, firewallReloadOp)
	return ops
}

// CreateModem brings a QMI modem up as WAN, with the snapshot/rollback the
// rest of the network writes use: an interface that never connects is
// restored instead of left half-configured.
func CreateModem(req ModemRequest) (_ *WwanProbe, rolledBack bool, err error) {
	var undo undoLog
	defer undo.report(&rolledBack, &err)
	probe := ProbeWwan()
	if err := ValidateModemRequest(req, probe.ControlDevices); err != nil {
		return &probe, false, err
	}

	var proto, section, control string
	if req.Serial != "" {
		// Serial (3g) path: no USB network interface involved, PPP creates
		// its own. The device just has to exist.
		proto = "3g"
		section = pppSection
		control = req.Serial
		if !probe.PPP {
			// kmod-usb-serial alone creates no /dev/ttyUSB* for a modem: the
			// driver that does is option, which pulls usb-serial-wwan and
			// usb-serial behind it (#1565).
			return &probe, false, fmt.Errorf("comgt is not installed (install comgt and kmod-usb-serial-option)")
		}
		// Only a serial port the probe found (#1484): the value becomes the
		// PPP device and receives AT commands as root, so any other path
		// is refused, the same way Control is checked against the probe.
		if !slices.Contains(probe.Serials, req.Serial) {
			return &probe, false, fmt.Errorf("%s is not a serial port on this router", req.Serial)
		}
		if _, err := os.Stat(req.Serial); err != nil {
			return &probe, false, fmt.Errorf("%s does not exist", req.Serial)
		}
	} else {
		var target *WwanInterface
		for i := range probe.Interfaces {
			if probe.Interfaces[i].Name == req.Iface {
				target = &probe.Interfaces[i]
				break
			}
		}
		if target == nil {
			return &probe, false, fmt.Errorf("%s is not a USB network interface", req.Iface)
		}
		inferred, err := modemProtocol(req, target.Driver)
		if err != nil {
			return &probe, false, err
		}
		proto = inferred
		switch proto {
		case "qmi":
			if !probe.QMI {
				return &probe, false, fmt.Errorf("uqmi is not installed (install uqmi and kmod-usb-net-qmi-wwan)")
			}
			section = qmiSection
		case "mbim":
			if !probe.MBIM {
				return &probe, false, fmt.Errorf("umbim is not installed (install umbim and kmod-usb-net-cdc-mbim)")
			}
			section = mbimSection
		}
		if target.Section != "" {
			return &probe, false, fmt.Errorf("%s is already used by the %s interface", req.Iface, target.Section)
		}
		control = req.Control
		if control == "" {
			control = probe.ControlDevices[0]
		}
	}

	snapNetwork, err := executor.Snapshot("network")
	if err != nil {
		return &probe, false, err
	}
	snapFirewall, err := executor.Snapshot("firewall")
	if err != nil {
		return &probe, false, err
	}
	restore := func() {
		undo.restore("network", snapNetwork)
		undo.restore("firewall", snapFirewall)
		undo.reloaded(reloadNetworkStack())
	}
	zone, err := wanZoneForNewUplink("the modem")
	if err != nil {
		return &probe, false, err
	}
	if err := executor.Apply(modemCreateOps(req, proto, section, control, zone), nil); err != nil {
		restore()
		return &probe, true, err
	}
	invalidateNetworkCache()
	if !modemUpWithin(section) {
		restore()
		return &probe, true, fmt.Errorf("the modem did not connect: check the APN, the SIM PIN and the signal; previous configuration restored")
	}
	after := ProbeWwan()
	return &after, false, nil
}
