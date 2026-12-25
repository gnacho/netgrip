package modules

import (
	"slices"
	"strings"
	"testing"

	"github.com/gnacho/netgrip/internal/executor"
)

// A router as OpenWrt sets it up: one bridge, no VLANs.
const plainBridge = `network.@device[0]=device
network.@device[0].name='br-lan'
network.@device[0].type='bridge'
network.@device[0].ports='lan1' 'lan2' 'lan3'
network.lan=interface
network.lan.device='br-lan'
network.lan.ipaddr='192.168.1.1/24'
network.wan=interface
network.wan.device='wan'
`

func planOn(show string) *vlanPlan { return newVLANPlan(parseUCIShow(show, "network"), "br-lan") }

func opLines(t *testing.T, p *vlanPlan) []string {
	t.Helper()
	ops, err := p.ops()
	if err != nil {
		t.Fatal(err)
	}
	out := []string{}
	for _, op := range ops {
		out = append(out, strings.TrimPrefix(op.Kind, "uci_")+" "+strings.Join(op.Args, "="))
	}
	return out
}

func wantOps(t *testing.T, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("ops:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// The first VLAN used to be the only one on the bridge, which cut every
// other port and the router itself off.
func TestFirstVLANKeepsTheLAN(t *testing.T) {
	p := planOn(plainBridge)
	if err := p.set(30, []VLANPort{{Port: "lan3", PVID: true}, {Port: "lan1", Tagged: true}}); err != nil {
		t.Fatal(err)
	}
	wantOps(t, opLines(t, p),
		"set network.netgrip_vlan_1=bridge-vlan",
		"set network.netgrip_vlan_1.device=br-lan",
		"set network.netgrip_vlan_1.vlan=1",
		"add_list network.netgrip_vlan_1.ports=lan1:u*",
		"add_list network.netgrip_vlan_1.ports=lan2:u*",
		"set network.netgrip_vlan_30=bridge-vlan",
		"set network.netgrip_vlan_30.device=br-lan",
		"set network.netgrip_vlan_30.vlan=30",
		"add_list network.netgrip_vlan_30.ports=lan3:u*",
		"add_list network.netgrip_vlan_30.ports=lan1:t",
		"set network.lan.device=br-lan.1",
	)
}

func TestVLANPlanLeavesAPlainBridgeAlone(t *testing.T) {
	p := planOn(plainBridge)
	p.leave("lan3")
	if err := p.join(1, VLANPort{Port: "lan3", PVID: true}); err != nil {
		t.Fatal(err)
	}
	wantOps(t, opLines(t, p))
}

func TestVLANPlanRefusesToEmptyTheLAN(t *testing.T) {
	p := planOn(plainBridge)
	if err := p.set(30, []VLANPort{{Port: "lan1"}, {Port: "lan2"}, {Port: "lan3"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.ops(); err == nil {
		t.Fatal("a LAN without ports must be refused")
	}
}

func TestVLANPlanKeepsTheAdminPort(t *testing.T) {
	p := planOn(plainBridge)
	p.admin = "lan3"
	if err := p.set(30, []VLANPort{{Port: "lan3", PVID: true}}); err == nil {
		t.Fatal("the port the browser comes in through must stay in the LAN")
	}
	if err := p.set(30, []VLANPort{{Port: "lan3", Tagged: true}}); err != nil {
		t.Fatalf("tagging that port does not take it out of the LAN: %v", err)
	}
}

const filteredBridge = `network.@device[0]=device
network.@device[0].name='br-lan'
network.@device[0].type='bridge'
network.@device[0].ports='lan1' 'lan2' 'lan3'
network.lan=interface
network.lan.device='br-lan.10'
network.@bridge-vlan[0]=bridge-vlan
network.@bridge-vlan[0].device='br-lan'
network.@bridge-vlan[0].vlan='10'
network.@bridge-vlan[0].ports='lan1:u*' 'lan2:u*'
network.@bridge-vlan[1]=bridge-vlan
network.@bridge-vlan[1].device='br-lan'
network.@bridge-vlan[1].vlan='30'
network.@bridge-vlan[1].ports='lan1:t' 'lan3:u*'
network.@bridge-vlan[2]=bridge-vlan
network.@bridge-vlan[2].device='br-lan'
network.@bridge-vlan[2].vlan='40'
network.@bridge-vlan[2].ports='lan1:t'
`

func TestVLANPlanMovesPortsBetweenTheLANAndAVLAN(t *testing.T) {
	p := planOn(filteredBridge)
	if err := p.set(40, []VLANPort{{Port: "lan1", Tagged: true}, {Port: "lan2", PVID: true}}); err != nil {
		t.Fatal(err)
	}
	wantOps(t, opLines(t, p),
		"delete network.@bridge-vlan[0].ports",
		"add_list network.@bridge-vlan[0].ports=lan1:u*",
		"delete network.@bridge-vlan[2].ports",
		"add_list network.@bridge-vlan[2].ports=lan1:t",
		"add_list network.@bridge-vlan[2].ports=lan2:u*",
	)
	if err := p.set(41, []VLANPort{{Port: "lan3"}}); err == nil {
		t.Fatal("lan3 is untagged in VLAN 30, a second one must be refused")
	}
	if err := p.set(10, nil); err == nil {
		t.Fatal("the LAN's own VLAN must stay protected")
	}
}

// Ports come back to the LAN, and the highest index goes first because uci
// renumbers the anonymous sections after each delete.
func TestVLANPlanRemove(t *testing.T) {
	p := planOn(filteredBridge)
	for _, vid := range []int{30, 40} {
		if err := p.remove(vid); err != nil {
			t.Fatal(err)
		}
	}
	wantOps(t, opLines(t, p),
		"delete network.@bridge-vlan[0].ports",
		"add_list network.@bridge-vlan[0].ports=lan1:u*",
		"add_list network.@bridge-vlan[0].ports=lan2:u*",
		"add_list network.@bridge-vlan[0].ports=lan3:u*",
		"delete network.@bridge-vlan[2]",
		"delete network.@bridge-vlan[1]",
	)
}

func TestVLANPlanOpsAreAcceptedByTheExecutor(t *testing.T) {
	p := planOn(plainBridge)
	if err := p.set(30, []VLANPort{{Port: "lan3", PVID: true}}); err != nil {
		t.Fatal(err)
	}
	ops, _ := p.ops()
	for _, op := range ops {
		if err := executor.Validate(op); err != nil {
			t.Errorf("%+v: %v", op, err)
		}
	}
}

// 25.12 writes the LAN address as "192.168.1.1/24" with no netmask, and the
// overlap checks read that as no address at all.
func TestSubnetCIDRReadsThePrefixForm(t *testing.T) {
	for _, c := range [][3]string{
		{"192.168.1.1/24", "", "192.168.1.0/24"},
		{"192.168.1.1/24 10.0.0.1/8", "", "192.168.1.0/24"},
		{"192.168.1.1", "255.255.255.0", "192.168.1.0/24"},
		{"", "", ""},
	} {
		if got := subnetCIDR(c[0], c[1]); got != c[2] {
			t.Errorf("subnetCIDR(%q, %q) = %q, want %q", c[0], c[1], got, c[2])
		}
	}
}
