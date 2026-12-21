package modules

import (
	"os"
	"path/filepath"
	"testing"
)

func TestClassifyWifiSectionGroupsByTheSectionThatCreatedIt(t *testing.T) {
	cases := map[string]string{
		"default_radio0":  TopologyGroupMain,
		"default_radio1":  TopologyGroupMain,
		"netgrip_guest":   TopologyGroupGuest,
		"netgrip_guest_1": TopologyGroupGuest,
		"netgrip_iot":     TopologyGroupIoT,
		"netgrip_iot_1":   TopologyGroupIoT,
		"wifinet_custom":  TopologyGroupMain,
	}
	for section, want := range cases {
		if got := classifyWifiSection(section); got != want {
			t.Fatalf("classifyWifiSection(%q) = %q, want %q", section, got, want)
		}
	}
}

func TestNormBandNeverInventsABand(t *testing.T) {
	cases := map[string]string{
		"2g":   "2g",
		"5g":   "5g",
		"6g":   "6g",
		"5GHz": "5g",
		"":     "unknown",
		"60g":  "unknown",
		"foo":  "unknown",
	}
	for in, want := range cases {
		if got := normBand(in); got != want {
			t.Fatalf("normBand(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestProbeTopologyNeverReturnsNilSlices(t *testing.T) {
	node := ProbeTopology()
	if node.Ports == nil {
		t.Fatalf("Ports is nil, the frontend needs []")
	}
	if node.Wifi == nil {
		t.Fatalf("Wifi is nil, the frontend needs []")
	}
	for _, w := range node.Wifi {
		if w.Clients == nil {
			t.Fatalf("network %q has nil Clients", w.SSID)
		}
	}
}

func TestTopologyIdentitiesPrefersTheNameTheUserTyped(t *testing.T) {
	dir := t.TempDir()
	leases := filepath.Join(dir, "dhcp.leases")
	if err := os.WriteFile(leases, []byte("1766000000 aa:bb:cc:dd:ee:ff 192.168.1.50 android-9f2c1 *\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	meta := filepath.Join(dir, "clients.json")
	if err := os.WriteFile(meta, []byte(`{"AA:BB:CC:DD:EE:FF":{"name":"Movil de Marta","device_type":"phone"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	SetClientsSeamsForTest(t, ClientsSeams{LeaseFile: leases, ArpFile: filepath.Join(dir, "arp"), ClientMetaPath: meta})

	id := topologyIdentities()["aa:bb:cc:dd:ee:ff"]
	if id.name != "Movil de Marta" {
		t.Fatalf("gano el hostname DHCP sobre el nombre del usuario: %+v", id)
	}
	if id.kind != "phone" {
		t.Fatalf("se perdio el tipo de dispositivo: %+v", id)
	}
	if id.ip != "192.168.1.50" {
		t.Fatalf("se perdio la direccion del lease: %+v", id)
	}
}
