package modules

import (
	"net"
	"strings"
	"testing"
)

func validNet(vid int) VLANNetwork {
	return VLANNetwork{
		VID: vid, Name: "IoT", Gateway: "192.168.20.1", Netmask: "255.255.255.0",
		DHCP: true, DHCPStart: 100, DHCPLimit: 100, Internet: true,
		Ports: []string{"lan3"},
	}
}

func TestValidateVLANNetworkAcceptsAValidOne(t *testing.T) {
	if err := validateVLANNetwork(validNet(20)); err != nil {
		t.Fatalf("no deberia fallar: %v", err)
	}
}

func TestValidateVLANNetworkRejects(t *testing.T) {
	cases := []struct {
		name  string
		build func(VLANNetwork) VLANNetwork
	}{
		{"vid 1", func(n VLANNetwork) VLANNetwork { n.VID = 1; return n }},
		{"vid 4095", func(n VLANNetwork) VLANNetwork { n.VID = 4095; return n }},
		{"empty name", func(n VLANNetwork) VLANNetwork { n.Name = "  "; return n }},
		{"bad netmask", func(n VLANNetwork) VLANNetwork { n.Netmask = "255.0.255.0"; return n }},
		{"bad gateway", func(n VLANNetwork) VLANNetwork { n.Gateway = "no"; return n }},
		{"dhcp start high", func(n VLANNetwork) VLANNetwork { n.DHCPStart = 300; return n }},
		{"dhcp range out", func(n VLANNetwork) VLANNetwork { n.DHCPStart = 200; n.DHCPLimit = 100; return n }},
		{"no ports", func(n VLANNetwork) VLANNetwork { n.Ports = nil; return n }},
		{"duplicate port", func(n VLANNetwork) VLANNetwork { n.Trunks = []string{"lan3"}; return n }},
	}
	for _, c := range cases {
		if err := validateVLANNetwork(c.build(validNet(20))); err == nil {
			t.Fatalf("%s: deberia fallar", c.name)
		}
	}
}

func TestSubnetOverlaps(t *testing.T) {
	ip := net.ParseIP("192.168.10.1").To4()
	mask := net.IPMask(net.ParseIP("255.255.255.0").To4())
	candidate := &net.IPNet{IP: ip.Mask(mask), Mask: mask}

	over, err := subnetOverlaps(candidate, "192.168.0.0/16")
	if err != nil || !over {
		t.Fatalf("deberia solapar con /16: %v %v", over, err)
	}
	over, err = subnetOverlaps(candidate, "192.168.20.0/24")
	if err != nil || over {
		t.Fatalf("no deberia solapar con /24 distinta: %v %v", over, err)
	}
	if _, err := subnetOverlaps(candidate, "basura"); err == nil {
		t.Fatal("un CIDR invalido deberia devolver error")
	}
}

func TestVLANNetworkOpsBuildsInterfaceDHCPAndZone(t *testing.T) {
	n := validNet(20)
	ops := vlanNetworkOps(n, "vlan20")

	keys := map[string]string{}
	for _, op := range ops {
		if len(op.Args) > 0 {
			keys[op.Args[0]] = op.Kind
			if len(op.Args) > 1 {
				keys[op.Args[0]] = op.Args[1]
			}
		}
	}
	for _, want := range []string{
		"network.vlan20", "network.vlan20.proto", "network.vlan20.ipaddr",
		"dhcp.dhcp_vlan20", "dhcp.dhcp_vlan20.start",
		"firewall.netgrip_vlan20", "firewall.netgrip_vlan20_fwd",
		"netgrip.vlan_20.name",
	} {
		if _, ok := keys[want]; !ok {
			t.Fatalf("falta %s en las ops: %v", want, keys)
		}
	}
	if keys["network.vlan20.proto"] != "static" {
		t.Fatalf("proto = %q", keys["network.vlan20.proto"])
	}
	if want := LANBridge() + ".20"; keys["network.vlan20.device"] != want {
		t.Fatalf("device = %q, want %q", keys["network.vlan20.device"], want)
	}
}

func TestVLANNetworkOpsWithoutInternetOmitsForwarding(t *testing.T) {
	n := validNet(20)
	n.Internet = false
	ops := vlanNetworkOps(n, "vlan20")
	for _, op := range ops {
		if len(op.Args) > 0 && op.Args[0] == "firewall.netgrip_vlan20_fwd.src" {
			t.Fatalf("sin internet no deberia crear el reenvio: %+v", op)
		}
	}
}

func TestVLANNetworkOpsDHCPDisabledSetsIgnore(t *testing.T) {
	n := validNet(20)
	n.DHCP = false
	ops := vlanNetworkOps(n, "vlan20")
	found := false
	for _, op := range ops {
		if len(op.Args) == 2 && op.Args[0] == "dhcp.dhcp_vlan20.ignore" && op.Args[1] == "1" {
			found = true
		}
	}
	if !found {
		t.Fatalf("DHCP desactivado deberia poner ignore=1: %+v", ops)
	}
}

func TestVLANInterfaceSectionFindsTheDevice(t *testing.T) {
	show := `network.vlan20=interface
network.vlan20.device='br-lan.20'
network.vlan20.proto='static'
network.lan=device
network.lan.name='lan'
`
	sections := parseUCIShow(show, "network")
	if got := VLANInterfaceSection(sections, "br-lan", 20); got != "vlan20" {
		t.Fatalf("seccion = %q", got)
	}
	if got := VLANInterfaceSection(sections, "br-lan", 30); got != "" {
		t.Fatalf("VLAN 30 no deberia tener interfaz: %q", got)
	}
}

func TestVLANHasInternetContracts(t *testing.T) {
	firewall := parseUCIShow(`firewall.z1=zone
firewall.z1.name='netgrip-vlan20'
firewall.z1.network='vlan20'
firewall.f1=forwarding
firewall.f1.src='netgrip-vlan20'
firewall.f1.dest='wan'
`, "firewall")
	if !vlanHasInternet(firewall, "vlan20") {
		t.Fatal("deberia tener internet")
	}
	delete(firewall, "f1")
	if vlanHasInternet(firewall, "vlan20") {
		t.Fatal("sin forwarding no deberia tener internet")
	}
}

func TestFriendlyNameComesFromTheNetgripSection(t *testing.T) {
	show := `netgrip.vlan_20=vlan
netgrip.vlan_20.vid='20'
netgrip.vlan_20.name='Cámaras'
`
	sections := parseUCIShow(show, "netgrip")
	if sections["vlan_20"].Option("name") != "Cámaras" {
		t.Fatalf("nombre mal: %+v", sections["vlan_20"])
	}
	if !strings.Contains(vlanNameSection(20), "vlan_20") {
		t.Fatalf("seccion de nombre mal: %s", vlanNameSection(20))
	}
}

func TestValidateSwitchVLANNeedsNoAddress(t *testing.T) {
	n := VLANNetwork{VID: 40, Name: "Lab", Ports: []string{"lan3"}}
	if err := validateSwitchVLAN(n); err != nil {
		t.Fatalf("un switch no necesita IP: %v", err)
	}
	n.Ports = nil
	if err := validateSwitchVLAN(n); err == nil {
		t.Fatal("sin puertos deberia fallar")
	}
	n.Ports = []string{"lan3"}
	n.Name = " "
	if err := validateSwitchVLAN(n); err == nil {
		t.Fatal("sin nombre deberia fallar")
	}
}
