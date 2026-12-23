package modules

import (
	"strings"
	"testing"
)

// #1484: names from a request were joined into /etc/init.d/<name>,
// /sys/class/net/<name>/... and the modem device without checking them
// against the values the page offers.

func TestValidNetdevName(t *testing.T) {
	for _, ok := range []string{"lan1", "eth0", "br-lan", "wan.10", "phy0-ap0", "lan1@eth0", "wlan0:1"} {
		if !validNetdevName(ok) {
			t.Errorf("%q is a valid interface name", ok)
		}
	}
	for _, bad := range []string{"", ".", "..", "../../etc", "lan1/../x", "a b", "abcdefghijklmnop", "lan1\n"} {
		if validNetdevName(bad) {
			t.Errorf("%q must be refused", bad)
		}
	}
}

func TestSetStorageServiceRefusesOtherInitScripts(t *testing.T) {
	// firewall and network exist on every router: disabling them from the
	// storage page stopped them.
	for _, name := range []string{"firewall", "network", "../../usr/bin/id", ""} {
		err := SetStorageService(name, "disable")
		if err == nil || !strings.Contains(err.Error(), "unknown storage service") {
			t.Errorf("SetStorageService(%q) = %v, want it refused before touching init.d", name, err)
		}
	}
}

func TestPortEditsRefusePathsOutsideSysClassNet(t *testing.T) {
	mtu := 1500
	for _, name := range []string{"..", "../../../tmp", "lan1/../../x"} {
		if err := SetPhysPort(PhysPortEdit{Name: name, MTU: &mtu}); err == nil || !strings.Contains(err.Error(), "invalid port name") {
			t.Errorf("SetPhysPort(%q) = %v, want invalid port name", name, err)
		}
		if err := SetSTPPort(STPPortEdit{Name: name}); err == nil || !strings.Contains(err.Error(), "invalid port name") {
			t.Errorf("SetSTPPort(%q) = %v, want invalid port name", name, err)
		}
	}
}

func TestCreateModemRefusesASerialTheProbeDidNotFind(t *testing.T) {
	oldPPP, oldSerials := comgtInstalled, serialNodes
	comgtInstalled = func() bool { return true }
	serialNodes = func() []string { return []string{"/dev/ttyUSB0"} }
	t.Cleanup(func() { comgtInstalled, serialNodes = oldPPP, oldSerials })

	// /etc/passwd exists, so the old existence check let it through as the
	// PPP device.
	_, _, err := CreateModem(ModemRequest{Serial: "/etc/passwd", APN: "internet"})
	if err == nil || !strings.Contains(err.Error(), "is not a serial port on this router") {
		t.Fatalf("CreateModem with a non-serial path = %v, want it refused", err)
	}
}
