package modules

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gnacho/netgrip/internal/executor"
)

// fakeSysNet builds a /sys/class/net tree with one USB interface and one PCI
// one, which is the decision the scanner has to get right.
func fakeSysNet(t *testing.T, usbDriver string, up bool) string {
	t.Helper()
	sys := t.TempDir()
	netRoot := filepath.Join(sys, "class", "net")
	if err := os.MkdirAll(netRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	usbDev := filepath.Join(sys, "devices", "usb1", "1-1")
	pciDev := filepath.Join(sys, "devices", "pci0000:00", "0000:00:1f.6")
	for _, d := range []string{usbDev, pciDev} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(usbDev, "uevent"), []byte("DEVTYPE=usb_interface\nDRIVER="+usbDriver+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pciDev, "uevent"), []byte("DRIVER=e1000e\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for name, target := range map[string]string{
		"usb0":   "../../../devices/usb1/1-1",
		"enp1s0": "../../../devices/pci0000:00/0000:00:1f.6",
	} {
		dir := filepath.Join(netRoot, name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, filepath.Join(dir, "device")); err != nil {
			t.Fatal(err)
		}
		state := "down"
		if up {
			state = "up"
		}
		if err := os.WriteFile(filepath.Join(dir, "operstate"), []byte(state+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return netRoot
}

const networkShow = `network.lan=interface
network.lan.device='br-lan'
network.wan=interface
network.wan.device='eth0'
network.wanusb=interface
network.wanusb.proto='dhcp'
network.wanusb.device='usb0'
network.wanusb.metric='20'
`

func TestWwanInterfacesFindsUSBOnly(t *testing.T) {
	root := fakeSysNet(t, "rndis_host", true)
	ifaces := wwanInterfaces(root, "")
	if len(ifaces) != 1 {
		t.Fatalf("interfaces = %+v, want only the USB one", ifaces)
	}
	got := ifaces[0]
	if got.Name != "usb0" || got.Driver != "rndis_host" || got.Proto != "dhcp" || got.Modem || !got.Up {
		t.Fatalf("iface = %+v", got)
	}
	if got.Section != "" || got.Managed {
		t.Fatalf("unused interface marked as used: %+v", got)
	}
}

func TestWwanInterfacesMarksManagedSection(t *testing.T) {
	root := fakeSysNet(t, "cdc_ether", false)
	ifaces := wwanInterfaces(root, networkShow)
	if len(ifaces) != 1 {
		t.Fatalf("interfaces = %+v", ifaces)
	}
	if ifaces[0].Section != "wanusb" || !ifaces[0].Managed {
		t.Fatalf("section = %q managed = %v", ifaces[0].Section, ifaces[0].Managed)
	}
}

func TestWwanInterfacesModemIsReportedNotOffered(t *testing.T) {
	root := fakeSysNet(t, "qmi_wwan", true)
	ifaces := wwanInterfaces(root, "")
	if len(ifaces) != 1 {
		t.Fatalf("interfaces = %+v", ifaces)
	}
	if !ifaces[0].Modem || ifaces[0].Proto != "qmi" {
		t.Fatalf("modem = %+v, want qmi reported as modem", ifaces[0])
	}
}

func TestWwanCreateOps(t *testing.T) {
	ops := wwanCreateOps("usb0", "wanusb", 20, "wan")
	sets := map[string]string{}
	for _, op := range ops {
		if op.Kind == "uci_set" && len(op.Args) == 2 {
			sets[op.Args[0]] = op.Args[1]
		}
	}
	want := map[string]string{
		"network.wanusb":        "interface",
		"network.wanusb.proto":  "dhcp",
		"network.wanusb.device": "usb0",
		"network.wanusb.metric": "20",
	}
	for k, v := range want {
		if sets[k] != v {
			t.Errorf("%s = %q, want %q", k, sets[k], v)
		}
	}
	if !hasOpArg(ops, "uci_add_list", "firewall.wan.network") {
		t.Fatalf("the interface is not put in the wan zone: %+v", ops)
	}
	if !hasOpArg(ops, "ifup", "wanusb") {
		t.Fatalf("the interface is not brought up: %+v", ops)
	}
}

func TestWwanDeleteRefusesForeignSection(t *testing.T) {
	if _, err := DeleteWwan("wan"); err == nil {
		t.Fatal("deleting a section the panel did not create must fail")
	}
}

func TestWwanDeleteOpsOrder(t *testing.T) {
	ops := wwanDeleteOps("wanusb", "wan")
	kinds := []string{}
	for _, op := range ops {
		kinds = append(kinds, op.Kind)
	}
	got := strings.Join(kinds, ",")
	if !strings.Contains(got, "uci_del_list") || !strings.Contains(got, "ifdown") || !strings.Contains(got, "uci_delete") {
		t.Fatalf("ops = %s", got)
	}
	// The interface is stopped before its section disappears.
	if strings.Index(got, "ifdown") > strings.Index(got, "uci_delete") {
		t.Fatalf("ifdown must run before uci_delete: %s", got)
	}
}

func TestValidateModemRequest(t *testing.T) {
	controls := []string{"/dev/cdc-wdm0"}
	good := ModemRequest{Iface: "wwan0", APN: "internet.provider", Auth: "pap", PDNType: "ipv4v6", Control: "/dev/cdc-wdm0"}
	if err := ValidateModemRequest(good, controls); err != nil {
		t.Fatalf("valid request rejected: %v", err)
	}
	bad := []ModemRequest{
		{Iface: "wwan0"},                                            // no APN
		{Iface: "", APN: "internet"},                                // no iface
		{Iface: "wwan0", APN: "in ternet"},                          // space
		{Iface: "wwan0", APN: "internet", Auth: "mschap"},           // bad auth
		{Iface: "wwan0", APN: "internet", PDNType: "5g"},            // bad pdntype
		{Iface: "wwan0", APN: "internet", Control: "/dev/cdc-wdm9"}, // unknown control
	}
	for _, req := range bad {
		if err := ValidateModemRequest(req, controls); err == nil {
			t.Errorf("request accepted: %+v", req)
		}
	}
	if err := ValidateModemRequest(good, nil); err == nil {
		t.Fatal("a request without control devices must fail")
	}
}

func TestModemCreateOps(t *testing.T) {
	full := modemCreateOps(ModemRequest{
		Iface: "wwan0", APN: "internet", Username: "u", Password: "p", Auth: "chap", PDNType: "ipv4",
	}, "qmi", "wwanqmi", "/dev/cdc-wdm0", "wan")
	sets := map[string]string{}
	for _, op := range full {
		if op.Kind == "uci_set" && len(op.Args) == 2 {
			sets[op.Args[0]] = op.Args[1]
		}
	}
	want := map[string]string{
		"network.wwanqmi.proto":    "qmi",
		"network.wwanqmi.device":   "/dev/cdc-wdm0",
		"network.wwanqmi.apn":      "internet",
		"network.wwanqmi.username": "u",
		"network.wwanqmi.password": "p",
		"network.wwanqmi.auth":     "chap",
		"network.wwanqmi.pdptype":  "ipv4",
		"network.wwanqmi.metric":   "20",
	}
	for k, v := range want {
		if sets[k] != v {
			t.Errorf("%s = %q, want %q", k, sets[k], v)
		}
	}
	if !hasOpArg(full, "uci_add_list", "firewall.wan.network") || !hasOpArg(full, "ifup", "wwanqmi") {
		t.Fatalf("ops = %+v", full)
	}

	// The optional options are absent when the page sends nothing.
	minimal := modemCreateOps(ModemRequest{Iface: "wwan0", APN: "internet"}, "qmi", "wwanqmi", "/dev/cdc-wdm0", "wan")
	for _, op := range minimal {
		if op.Kind != "uci_set" || len(op.Args) != 2 {
			continue
		}
		switch op.Args[0] {
		case "network.wwanqmi.username", "network.wwanqmi.password", "network.wwanqmi.auth", "network.wwanqmi.pdptype":
			t.Fatalf("empty option written: %s", op.Args[0])
		}
	}
}

func TestCreateModemWithoutUqmi(t *testing.T) {
	old := qmiClientAvailable
	qmiClientAvailable = func() bool { return false }
	t.Cleanup(func() { qmiClientAvailable = old })
	if _, _, err := CreateModem(ModemRequest{Iface: "wwan0", APN: "internet"}); err == nil {
		t.Fatal("creating a modem without uqmi must fail")
	}
}

func TestWwanManagedSections(t *testing.T) {
	for _, section := range []string{"wanusb", "wanusb2", "wwanqmi"} {
		if !wwanManaged(section) {
			t.Errorf("%s should count as managed", section)
		}
	}
	for _, section := range []string{"wan", "wwan", "lan", "wwanusb_hand"} {
		if wwanManaged(section) {
			t.Errorf("%s should not count as managed", section)
		}
	}
}

func TestQmiInterfaceIsOfferedForRemoval(t *testing.T) {
	root := fakeSysNet(t, "qmi_wwan", true)
	show := "network.wwanqmi=interface\nnetwork.wwanqmi.proto='qmi'\nnetwork.wwanqmi.device='usb0'\n"
	ifaces := wwanInterfaces(root, show)
	if len(ifaces) != 1 {
		t.Fatalf("interfaces = %+v", ifaces)
	}
	if ifaces[0].Section != "wwanqmi" || !ifaces[0].Managed {
		t.Fatalf("modem interface = %+v, want it managed", ifaces[0])
	}
}

func TestModemCreateOpsMBIM(t *testing.T) {
	ops := modemCreateOps(ModemRequest{
		Iface: "wwan0", APN: "internet", AllowRoaming: true,
	}, "mbim", "wwanmbim", "/dev/cdc-wdm0", "wan")
	sets := map[string]string{}
	for _, op := range ops {
		if op.Kind == "uci_set" && len(op.Args) == 2 {
			sets[op.Args[0]] = op.Args[1]
		}
	}
	if sets["network.wwanmbim.proto"] != "mbim" || sets["network.wwanmbim.allow_roaming"] != "1" {
		t.Fatalf("mbim sets = %+v", sets)
	}
	// allow_roaming is MBIM-only: a qmi write with the same request must not
	// carry an option the qmi protocol does not read.
	qmi := modemCreateOps(ModemRequest{Iface: "wwan0", APN: "internet", AllowRoaming: true}, "qmi", "wwanqmi", "/dev/cdc-wdm0", "wan")
	for _, op := range qmi {
		if op.Kind == "uci_set" && len(op.Args) == 2 && op.Args[0] == "network.wwanqmi.allow_roaming" {
			t.Fatal("allow_roaming written for qmi")
		}
	}
}

func TestModemProtocol(t *testing.T) {
	cases := map[string]string{"cdc_mbim": "mbim", "qmi_wwan": "qmi", "option": "qmi"}
	for driver, want := range cases {
		if got, err := modemProtocol(ModemRequest{}, driver); err != nil || got != want {
			t.Errorf("driver %s -> %q, %v; want %q", driver, got, err, want)
		}
	}
	if _, err := modemProtocol(ModemRequest{Protocol: "ncm"}, "qmi_wwan"); err == nil {
		t.Fatal("unknown protocol accepted")
	}
}

func TestCreateModemWithoutUmbim(t *testing.T) {
	old := mbimClientAvailable
	mbimClientAvailable = func() bool { return false }
	t.Cleanup(func() { mbimClientAvailable = old })
	// The driver decides mbim; the gate must refuse before writing.
	root := fakeSysNet(t, "cdc_mbim", true)
	oldRoot := sysClassNet
	sysClassNet = root
	t.Cleanup(func() { sysClassNet = oldRoot })
	oldQMI := qmiClientAvailable
	qmiClientAvailable = func() bool { return true }
	t.Cleanup(func() { qmiClientAvailable = oldQMI })

	if _, _, err := CreateModem(ModemRequest{Iface: "usb0", APN: "internet"}); err == nil {
		t.Fatal("creating an mbim modem without umbim must fail")
	}
}

func TestManagedMBIMSection(t *testing.T) {
	if !wwanManaged("wwanmbim") {
		t.Fatal("wwanmbim should count as managed")
	}
}

func TestValidateModemRequest3G(t *testing.T) {
	good := ModemRequest{Serial: "/dev/ttyUSB0", APN: "internet", Service: "umts", Pincode: "1234"}
	if err := ValidateModemRequest(good, nil); err != nil {
		t.Fatalf("valid 3g request rejected: %v", err)
	}
	bad := []ModemRequest{
		{Serial: "/dev/ttyUSB0", Iface: "usb0", APN: "internet"},   // both paths at once
		{Protocol: "3g", APN: "internet"},                          // 3g without a serial
		{Serial: "/dev/ttyUSB0", APN: "internet", Pincode: "12"},   // short PIN
		{Serial: "/dev/ttyUSB0", APN: "internet", Pincode: "12a4"}, // non-numeric PIN
		{Serial: "/dev/ttyUSB0", APN: "internet", Service: "lte"},  // unknown service
	}
	for _, req := range bad {
		if err := ValidateModemRequest(req, nil); err == nil {
			t.Errorf("request accepted: %+v", req)
		}
	}
}

func TestModemCreateOps3G(t *testing.T) {
	ops := modemCreateOps(ModemRequest{
		Serial: "/dev/ttyUSB0", APN: "internet", Service: "umts", Pincode: "1234",
	}, "3g", pppSection, "/dev/ttyUSB0", "wan")
	sets := map[string]string{}
	for _, op := range ops {
		if op.Kind == "uci_set" && len(op.Args) == 2 {
			sets[op.Args[0]] = op.Args[1]
		}
	}
	want := map[string]string{
		"network.wwan3g.proto":   "3g",
		"network.wwan3g.device":  "/dev/ttyUSB0",
		"network.wwan3g.apn":     "internet",
		"network.wwan3g.service": "umts",
		"network.wwan3g.pincode": "1234",
	}
	for k, v := range want {
		if sets[k] != v {
			t.Errorf("%s = %q, want %q", k, sets[k], v)
		}
	}
	if !hasOpArg(ops, "ifup", pppSection) || !hasOpArg(ops, "uci_add_list", "firewall.wan.network") {
		t.Fatalf("ops = %+v", ops)
	}
}

func TestCreate3GWithoutComgt(t *testing.T) {
	old := comgtInstalled
	comgtInstalled = func() bool { return false }
	t.Cleanup(func() { comgtInstalled = old })

	if _, _, err := CreateModem(ModemRequest{Serial: "/dev/ttyUSB0", APN: "internet"}); err == nil {
		t.Fatal("creating a 3g modem without comgt must fail")
	}
}

func TestCreate3GWithMissingSerial(t *testing.T) {
	old := comgtInstalled
	comgtInstalled = func() bool { return true }
	t.Cleanup(func() { comgtInstalled = old })

	if _, _, err := CreateModem(ModemRequest{Serial: filepath.Join(t.TempDir(), "nope"), APN: "internet"}); err == nil {
		t.Fatal("creating a 3g modem on a missing device must fail")
	}
}

func TestManagedPPP_Section(t *testing.T) {
	if !wwanManaged(pppSection) {
		t.Fatalf("%s should count as managed", pppSection)
	}
}

func TestSerialModemFrom(t *testing.T) {
	show := `network.wwan3g=interface
network.wwan3g.proto='3g'
network.wwan3g.device='/dev/ttyUSB0'
network.wwan3g.apn='internet'
network.lan=interface
network.lan.proto='static'
`
	got := serialModemFrom(parseUCIShow(show, "network"))
	if got == nil || got.Section != "wwan3g" || got.Device != "/dev/ttyUSB0" || !got.Managed {
		t.Fatalf("serial modem = %+v", got)
	}
	other := `network.mine=interface
network.mine.proto='3g'
network.mine.device='/dev/ttyUSB1'
`
	if got := serialModemFrom(parseUCIShow(other, "network")); got == nil || got.Managed {
		t.Fatalf("a hand-made 3g section must not be managed: %+v", got)
	}
	if got := serialModemFrom(parseUCIShow("network.lan=interface\nnetwork.lan.proto='static'\n", "network")); got != nil {
		t.Fatalf("no 3g interface expected: %+v", got)
	}
}

func TestInvalidateNetworkCache(t *testing.T) {
	show := "network.lan=interface\nnetwork.lan.proto='static'\n"
	SetUciExecForTest(t, func(args ...string) ([]byte, error) {
		return []byte(show), nil
	})
	oldRoot := sysClassNet
	sysClassNet = t.TempDir() // no interfaces; only the uci view matters
	t.Cleanup(func() { sysClassNet = oldRoot })

	if probe := ProbeWwan(); probe.SerialInterface != nil {
		t.Fatal("there is no 3g section yet")
	}
	// The config changes, but the probe still answers from the cache.
	show = "network.wwan3g=interface\nnetwork.wwan3g.proto='3g'\nnetwork.wwan3g.device='/dev/ttyUSB0'\n"
	if probe := ProbeWwan(); probe.SerialInterface != nil {
		t.Fatal("the probe should still be reading the cached show")
	}
	invalidateNetworkCache()
	probe := ProbeWwan()
	if probe.SerialInterface == nil || probe.SerialInterface.Section != "wwan3g" {
		t.Fatalf("after invalidation the new section must appear: %+v", probe.SerialInterface)
	}
}

// The hotplug script only reloads the firewall for networks fw4 already had,
// so without this the clients had no NAT until something else reloaded it.
func TestWwanOpsReloadTheFirewallLast(t *testing.T) {
	for name, ops := range map[string][]executor.Op{
		"create": wwanCreateOps("usb0", "wanusb", 20, "wan"),
		"delete": wwanDeleteOps("wanusb", "wan"),
		"modem":  modemCreateOps(ModemRequest{APN: "internet"}, "qmi", qmiSection, "/dev/cdc-wdm0", "wan"),
	} {
		last := ops[len(ops)-1]
		if last.Kind != "initd" || strings.Join(last.Args, " ") != "firewall reload" {
			t.Errorf("%s: last op = %+v, want firewall reload", name, last)
		}
	}
}

func TestWanZonePrefersTheOneCalledWan(t *testing.T) {
	const zones = "firewall.a=zone\nfirewall.a.name='vpn'\nfirewall.a.masq='1'\n" +
		"firewall.b=zone\nfirewall.b.name='wan'\nfirewall.b.masq='1'\n"
	for i := 0; i < 50; i++ {
		if got := wanZoneFrom(parseUCIShow(zones, "firewall")); got != "b" {
			t.Fatalf("zone = %q, want b", got)
		}
	}
	noWan := strings.ReplaceAll(zones, "'wan'", "'guest'")
	for i := 0; i < 50; i++ {
		if got := wanZoneFrom(parseUCIShow(noWan, "firewall")); got != "a" {
			t.Fatalf("zone = %q, want a", got)
		}
	}
}

func TestUnpluggedAdapterIsStillListed(t *testing.T) {
	root := fakeSysNet(t, "cdc_ether", true)
	var got *WwanInterface
	ifaces := wwanInterfaces(root, "network.wanusb=interface\nnetwork.wanusb.proto='dhcp'\nnetwork.wanusb.device='usb7'\n")
	for i := range ifaces {
		if ifaces[i].Name == "usb7" {
			got = &ifaces[i]
		}
	}
	if got == nil || !got.Missing || !got.Managed || got.Section != "wanusb" {
		t.Fatalf("unplugged adapter = %+v", got)
	}
}

func TestSecondAdapterGetsItsOwnSection(t *testing.T) {
	section, metric := wwanFreeSection([]WwanInterface{{Name: "usb0", Section: "wanusb"}, {Name: "usb1"}})
	if section != "wanusb2" || metric != 21 {
		t.Fatalf("section = %q metric = %d", section, metric)
	}
	section, metric = wwanFreeSection([]WwanInterface{{Name: "usb0", Section: "wanusb", Missing: true}})
	if section != "wanusb" || metric != 20 {
		t.Fatalf("section of an unplugged adapter = %q metric = %d", section, metric)
	}
}

func TestUsbLinkUpWithUnknownOperstate(t *testing.T) {
	root := fakeSysNet(t, "cdc_ether", false)
	write := func(file, v string) {
		if err := os.WriteFile(filepath.Join(root, "usb0", file), []byte(v+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("operstate", "unknown")
	if usbLinkUp(root, "usb0") {
		t.Fatal("unknown without carrier must not be up")
	}
	write("carrier", "1")
	if !usbLinkUp(root, "usb0") {
		t.Fatal("unknown with carrier must be up")
	}
}

func TestModemRestartsTheNetworkOnlyForANewProtocol(t *testing.T) {
	previous := protoRegistered
	t.Cleanup(func() { protoRegistered = previous })
	for _, registered := range []bool{true, false} {
		protoRegistered = func(string) bool { return registered }
		ops := modemCreateOps(ModemRequest{APN: "internet", Serial: "/dev/ttyUSB0"}, "3g", pppSection, "/dev/ttyUSB0", "wan")
		if hasOpArg(ops, "initd", "network") == registered || hasOpArg(ops, "ifup", pppSection) != registered {
			t.Errorf("registered=%v: %+v", registered, ops)
		}
	}
}
