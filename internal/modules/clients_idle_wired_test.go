package modules

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

// #1467: a wired device that stays quiet ages out of the bridge FDB after
// 300 s while it is still up, and used to vanish from Clients.
func idleWiredListing(t *testing.T, fdb map[string][]string) map[string]Client {
	t.Helper()
	dir := t.TempDir()
	exp := strconv.FormatInt(time.Now().Add(6*time.Hour).Unix(), 10)
	leases := "" +
		exp + " aa:00:00:00:00:01 192.168.1.217 lgs310c *\n" + // idle managed switch
		exp + " aa:00:00:00:00:02 192.168.1.50 desk-pc *\n" + // in the FDB already
		exp + " aa:00:00:00:00:03 192.168.1.83 laptop-off *\n" + // switched off: lease, no ARP
		exp + " aa:00:00:00:00:04 192.168.1.84 printer-off *\n" + // switched off: ARP failed
		exp + " aa:00:00:00:00:05 192.168.2.10 guest-phone *\n" // left the guest Wi-Fi
	arp := "IP address       HW type     Flags       HW address            Mask     Device\n" +
		"192.168.1.217    0x1         0x2         aa:00:00:00:00:01     *        br-lan\n" +
		"192.168.1.50     0x1         0x2         aa:00:00:00:00:02     *        br-lan\n" +
		"192.168.1.84     0x1         0x0         aa:00:00:00:00:04     *        br-lan\n" +
		"192.168.2.10     0x1         0x2         aa:00:00:00:00:05     *        br-guest\n" +
		"79.112.84.1      0x1         0x2         aa:00:00:00:00:06     *        wan\n" +
		"192.168.1.100    0x1         0x2         aa:00:00:00:00:07     *        br-lan\n" // idle, static address
	leaseFile := filepath.Join(dir, "dhcp.leases")
	arpFile := filepath.Join(dir, "arp")
	if err := os.WriteFile(leaseFile, []byte(leases), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(arpFile, []byte(arp), 0o600); err != nil {
		t.Fatal(err)
	}
	SetClientsSeamsForTest(t, ClientsSeams{
		LeaseFile:      leaseFile,
		ArpFile:        arpFile,
		BridgeFdb:      func() map[string][]string { return fdb },
		ProbeMode:      func() *ModeProbe { return &ModeProbe{Mode: "router"} },
		ServiceEnabled: func(string) bool { return true },
		CableBlocked:   func() map[string]bool { return nil },
		ClientMetaPath: filepath.Join(dir, "meta.json"),
	})
	lanBridgeFn = func() string { return "br-lan" }
	prevUsteer := usteerNetworkFn
	t.Cleanup(func() { usteerNetworkFn = prevUsteer })
	usteerNetworkFn = func() ([]UsteerAP, error) { return nil, errNoUsteer }

	out := map[string]Client{}
	for _, c := range ListClients("") {
		if _, dup := out[c.MAC]; dup {
			t.Errorf("%s listed twice", c.MAC)
		}
		out[c.MAC] = c
	}
	return out
}

func TestIdleWiredDeviceStaysListedAfterTheFDBForgetsIt(t *testing.T) {
	got := idleWiredListing(t, map[string][]string{"lan1": {"aa:00:00:00:00:02"}})
	sw, ok := got["aa:00:00:00:00:01"]
	if !ok {
		t.Fatal("the idle switch (lease + resolved ARP on br-lan, no FDB entry) is missing from Clients")
	}
	if sw.Type != "cable" || sw.IP != "192.168.1.217" || sw.Name != "lgs310c" {
		t.Errorf("idle switch = type %q ip %q name %q, want cable 192.168.1.217 lgs310c", sw.Type, sw.IP, sw.Name)
	}
	if sw.Iface != "" {
		t.Errorf("idle switch iface = %q: the port is not known once the FDB forgot it, it must not be invented", sw.Iface)
	}
	if !sw.Blockable {
		t.Error("idle switch not blockable: it is a wired client like any other")
	}
	if c, ok := got["aa:00:00:00:00:02"]; !ok || c.Iface != "lan1" {
		t.Errorf("FDB client changed: %+v", c)
	}
}

func TestIdleWiredKeepsAStaticAddressDevice(t *testing.T) {
	// No lease, resolved on br-lan: listed while in the FDB (#212), so it
	// must not disappear just for being quiet.
	got := idleWiredListing(t, map[string][]string{"lan1": {"aa:00:00:00:00:02"}})
	if c, ok := got["aa:00:00:00:00:07"]; !ok || c.IP != "192.168.1.100" {
		t.Errorf("idle static-address device missing or wrong IP: %+v (present=%v)", c, ok)
	}
}

func TestIdleWiredSkipsWhatIsAlreadyListed(t *testing.T) {
	dir := t.TempDir()
	arp := "IP address HW type Flags HW address Mask Device\n" +
		"192.168.1.217 0x1 0x2 aa:00:00:00:00:01 * br-lan\n" +
		"192.168.1.50 0x1 0x2 aa:00:00:00:00:02 * br-lan\n" +
		"192.168.1.60 0x1 0x2 aa:00:00:00:00:08 * br-lan\n"
	f := filepath.Join(dir, "arp")
	if err := os.WriteFile(f, []byte(arp), 0o600); err != nil {
		t.Fatal(err)
	}
	prev := arpFilePath
	t.Cleanup(func() { arpFilePath = prev })
	arpFilePath = f
	got := idleWiredMACs("br-lan",
		map[string]bool{"aa:00:00:00:00:02": true}, // in the FDB
		map[string]bool{"aa:00:00:00:00:08": true}) // wireless here
	if len(got) != 1 || got[0] != "aa:00:00:00:00:01" {
		t.Errorf("idleWiredMACs = %v, want only the device nobody listed", got)
	}
}

func TestIdleWiredDoesNotResurrectWhatIsGone(t *testing.T) {
	got := idleWiredListing(t, map[string][]string{"lan1": {"aa:00:00:00:00:02"}})
	for mac, why := range map[string]string{
		"aa:00:00:00:00:03": "a lease with no ARP entry: measured, leases outlive switched-off devices",
		"aa:00:00:00:00:04": "a failed ARP entry (flags 0x0) is a device that did not answer",
		"aa:00:00:00:00:05": "an entry on br-guest is a guest that left, not a wired LAN device",
		"aa:00:00:00:00:06": "the upstream router on the WAN is a neighbor, not a LAN client",
	} {
		if _, ok := got[mac]; ok {
			t.Errorf("%s listed: %s", mac, why)
		}
	}
}

func TestIdleWiredWithoutABridgeAddsNothing(t *testing.T) {
	arp := "IP address HW type Flags HW address Mask Device\n" +
		"192.168.1.217 0x1 0x2 aa:00:00:00:00:01 * br-lan\n"
	if got := parseProcArpOnDevice(arp, ""); len(got) != 0 {
		t.Errorf("no bridge name must match nothing, got %v", got)
	}
	if got := parseProcArpOnDevice(arp, "br-lan"); got["aa:00:00:00:00:01"] != "192.168.1.217" {
		t.Errorf("br-lan entry not parsed: %v", got)
	}
}
