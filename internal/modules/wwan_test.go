package modules

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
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
	ops := wwanCreateOps("usb0", "wan")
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
