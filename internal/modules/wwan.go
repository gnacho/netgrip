package modules

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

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

// usbWanDrivers are the drivers a plain DHCP client handles: Android RNDIS,
// iPhone and USB-Ethernet (cdc_ether), NCM modems in their default mode, and
// the usual USB-Ethernet chipsets.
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
}

// WwanProbe is the whole view.
type WwanProbe struct {
	Interfaces []WwanInterface `json:"interfaces"`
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
		if state, err := os.ReadFile(filepath.Join(root, name, "operstate")); err == nil {
			iface.Up = strings.TrimSpace(string(state)) == "up"
		}
		if s, ok := usedBy[name]; ok {
			iface.Section = findSectionName(sections, s)
			iface.Managed = strings.HasPrefix(iface.Section, wwanSectionPrefix)
		}
		out = append(out, iface)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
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

// ProbeWwan reads the interfaces and the network config.
func ProbeWwan() WwanProbe {
	networkShow, _ := uciShowCached("network")
	return WwanProbe{Interfaces: wwanInterfaces(sysClassNet, networkShow)}
}

// wanZoneSection finds the firewall zone section facing the internet, which
// is where a new WAN interface has to be listed or it gets no NAT. Section
// key, not the zone's display name: they usually match, but only the key is
// usable in a uci_set.
func wanZoneSection() string {
	out, ok := uciShowCached("firewall")
	if !ok {
		return ""
	}
	for name, s := range parseUCIShow(out, "firewall") {
		if s.Type != "zone" {
			continue
		}
		if s.Option("name") == "wan" || s.Option("masq") == "1" {
			return name
		}
	}
	return ""
}

// wwanCreateOps writes a DHCP interface for the device and puts it in the wan
// zone. Metric 20 keeps a wired WAN ahead of the phone when both are up.
func wwanCreateOps(ifname, zoneSection string) []executor.Op {
	section := wwanSectionPrefix
	ops := []executor.Op{
		{Kind: "uci_set", Args: []string{"network." + section, "interface"}},
		{Kind: "uci_set", Args: []string{"network." + section + ".proto", "dhcp"}},
		{Kind: "uci_set", Args: []string{"network." + section + ".device", ifname}},
		{Kind: "uci_set", Args: []string{"network." + section + ".metric", "20"}},
		{Kind: "uci_commit", Args: []string{"network"}},
	}
	if zoneSection != "" {
		ops = append(ops,
			executor.Op{Kind: "uci_add_list", Args: []string{"firewall." + zoneSection + ".network", section}},
			executor.Op{Kind: "uci_commit", Args: []string{"firewall"}},
		)
	}
	ops = append(ops, executor.Op{Kind: "ifup", Args: []string{section}})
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
	if target == nil {
		return &probe, fmt.Errorf("%s is not a USB network interface", ifname)
	}
	if target.Modem {
		return &probe, fmt.Errorf("%s is a %s modem: it needs the %s protocol, which the panel does not configure yet", ifname, target.Driver, target.Proto)
	}
	if target.Section != "" {
		return &probe, fmt.Errorf("%s is already used by the %s interface", ifname, target.Section)
	}
	zone := wanZoneSection()
	if err := executor.Apply(wwanCreateOps(ifname, zone), nil); err != nil {
		return &probe, err
	}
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
	)
	return ops
}

// DeleteWwan removes the interface the panel created. Anything else is left
// alone: a hand-made section is not ours to delete.
func DeleteWwan(section string) (*WwanProbe, error) {
	if !strings.HasPrefix(section, wwanSectionPrefix) {
		return nil, fmt.Errorf("%s was not created by the panel", section)
	}
	if err := executor.Apply(wwanDeleteOps(section, wanZoneSection()), nil); err != nil {
		probe := ProbeWwan()
		return &probe, err
	}
	after := ProbeWwan()
	return &after, nil
}
