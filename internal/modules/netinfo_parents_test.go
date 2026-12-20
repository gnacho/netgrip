package modules

import "testing"

// The parent chain is the only place the real port shows up when a stacked
// device does not share its parent's name: stripping the VLAN suffix resolves
// wan.20 -> wan, and nothing at all on a board where the parent is eth1
// (#1319).
func TestLinkParents(t *testing.T) {
	link := `7: wan: <BROADCAST,MULTICAST,UP,LOWER_UP> mtu 1500 qdisc mq state UP mode DEFAULT group default qlen 1000
13: wan.20@wan: <BROADCAST,MULTICAST,UP,LOWER_UP> mtu 1500 qdisc noqueue state UP mode DEFAULT group default qlen 1000
4: lan1@eth0: <BROADCAST,MULTICAST,UP,LOWER_UP> mtu 1500 qdisc noqueue master br-lan state UP mode DEFAULT group default qlen 1000
19: pppoe-wan: <POINTOPOINT,MULTICAST,NOARP,UP,LOWER_UP> mtu 1492 qdisc noqueue state UNKNOWN mode DEFAULT group default qlen 3`

	parents := linkParents(link)
	if parents["wan.20"] != "wan" {
		t.Fatalf("wan.20 parent = %q, want wan", parents["wan.20"])
	}
	if parents["lan1"] != "eth0" {
		t.Fatalf("lan1 parent = %q, want eth0", parents["lan1"])
	}
	if _, ok := parents["pppoe-wan"]; ok {
		t.Fatal("a device with no @ names no parent")
	}
	if len(linkParents("")) != 0 {
		t.Fatal("no output names no parents")
	}
}

func TestPhysicalParent(t *testing.T) {
	physical := func(name string) bool {
		switch name {
		case "eth1", "wan", "lan1":
			return true
		}
		return false
	}

	cases := []struct {
		name    string
		device  string
		parents map[string]string
		want    string
	}{
		{
			name:    "vlan on a renamed parent",
			device:  "wan.20",
			parents: map[string]string{"wan.20": "eth1"},
			want:    "eth1",
		},
		{
			name:    "walks more than one hop",
			device:  "wan.20",
			parents: map[string]string{"wan.20": "br-wan", "br-wan": "eth1"},
			want:    "eth1",
		},
		{
			name:    "no parent resolves to nothing",
			device:  "pppoe-wan",
			parents: map[string]string{},
			want:    "",
		},
		{
			name:    "a chain that never reaches a port",
			device:  "wan.20",
			parents: map[string]string{"wan.20": "br-wan", "br-wan": "tun0"},
			want:    "",
		},
		{
			name:    "a device that is its own parent does not loop",
			device:  "wan.20",
			parents: map[string]string{"wan.20": "wan.20"},
			want:    "",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := physicalParent(c.device, c.parents, physical); got != c.want {
				t.Fatalf("got %q, want %q", got, c.want)
			}
		})
	}
}
