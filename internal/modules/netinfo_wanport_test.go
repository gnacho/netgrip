package modules

import "testing"

// #1319 reported the Overview naming a LAN port as the uplink on a gateway
// running PPPoE over a VLAN. Two fixes landed - the parent chain in #1321 and
// the Overview fallback in #1322 - but the function that decides which port
// carries the uplink still had no test of its own: linkParents and
// physicalParent were tested in isolation, and wanPortBaseFrom, which chooses
// between them, read ubus and /sys/class/net directly and so could not be
// exercised at all.
//
// A board does not have to be present to describe its topology, which is the
// point of these: the reported shape (a VLAN whose parent is named something
// else) is reproduced here, not reasoned about.

// board turns a list of port names into the physical-port predicate, so each
// case reads as "these are the ports this board has".
func board(ports ...string) func(string) bool {
	set := map[string]bool{}
	for _, p := range ports {
		set[p] = true
	}
	return func(name string) bool { return set[name] }
}

func TestWANPortResolvesThroughEveryRoute(t *testing.T) {
	for _, tc := range []struct {
		name, device, ipLink, want string
		ports                      []string
	}{
		{
			// The gateway in the house: the VLAN is named after its parent,
			// so the suffix strip is enough and `ip -o link` is never needed.
			name:   "VLAN named after its parent",
			device: "wan.20",
			ports:  []string{"wan", "lan1", "lan2"},
			want:   "wan",
		},
		{
			// The reported board. Stripping ".20" gives "wan", which is not a
			// port here, so only the parent in `ip -o link` can answer. This
			// is the case that resolved to nothing before #1321.
			name:   "VLAN whose parent is named something else",
			device: "wan.20",
			ipLink: "13: wan.20@eth1: <BROADCAST,MULTICAST,UP,LOWER_UP> mtu 1500\n" +
				"7: eth1: <BROADCAST,MULTICAST,UP,LOWER_UP> mtu 1500\n",
			ports: []string{"eth1", "eth0"},
			want:  "eth1",
		},
		{
			// Stacked twice: a VLAN on a bridge on a port. The walk has to
			// keep going past br-wan, which is not a port.
			name:   "two hops up to the port",
			device: "wan.20",
			ipLink: "13: wan.20@br-wan: <BROADCAST> mtu 1500\n" +
				"12: br-wan@eth1: <BROADCAST> mtu 1500\n",
			ports: []string{"eth1"},
			want:  "eth1",
		},
		{
			// Already a port: nothing to resolve, and the answer must not
			// depend on `ip -o link` saying anything.
			name:   "the device is the port",
			device: "lan1",
			ports:  []string{"lan1"},
			want:   "lan1",
		},
		{
			// The failover case named in the doc comment: PPPoE wired to a
			// port called lan1 while the port named "wan" is cellular.
			name:   "uplink on a port named lan1",
			device: "lan1.7",
			ports:  []string{"lan1", "wan"},
			want:   "lan1",
		},
		{
			// A modem is not on any port. The device name comes back rather
			// than "", which is what the code does and what callers compare
			// against port names anyway.
			//
			// ipLink is given explicitly even though it holds nothing about
			// wwan0: with "" the code shells out to `ip -o link` and the
			// result would depend on the host's own interfaces.
			name:   "modem resolves to no port",
			device: "wwan0",
			ipLink: "7: lan1: <BROADCAST,MULTICAST,UP,LOWER_UP> mtu 1500\n",
			ports:  []string{"lan1", "wan"},
			want:   "wwan0",
		},
		{
			// Nothing is up: the only case that really is empty.
			name:   "no active WAN at all",
			device: "",
			ports:  []string{"wan"},
			want:   "",
		},
		{
			// The parent is in `ip -o link` but is not a port either, and
			// nothing above it is. Must not invent a port.
			name:   "parent chain never reaches a port",
			device: "wan.20",
			ipLink: "13: wan.20@br-lan: <BROADCAST> mtu 1500\n",
			ports:  []string{"eth1"},
			want:   "wan.20",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			SetWANPortSeamsForTest(t, func() string { return tc.device }, board(tc.ports...))
			if got := wanPortBaseFrom(tc.ipLink); got != tc.want {
				t.Errorf("wanPortBaseFrom(%q) with device %q = %q, want %q",
					tc.ipLink, tc.device, got, tc.want)
			}
		})
	}
}

// wanPortNameFrom is the caller that turns "nothing resolved" into the
// conventional name, and the mode switch depends on it naming something even
// when the WAN is down (#819).
func TestWANPortNameFallsBackToTheConventionalName(t *testing.T) {
	SetWANPortSeamsForTest(t, func() string { return "" }, board("wan", "lan1"))
	if got := wanPortNameFrom(""); got != "wan" {
		t.Errorf("with no active WAN, wanPortNameFrom = %q, want %q", got, "wan")
	}

	// Resolved means resolved: the fallback must not override a real answer.
	SetWANPortSeamsForTest(t, func() string { return "lan1.7" }, board("lan1", "wan"))
	if got := wanPortNameFrom(""); got != "lan1" {
		t.Errorf("with the uplink on lan1, wanPortNameFrom = %q, want %q", got, "lan1")
	}
}

// The hop limit exists because the map is parsed output, so a device naming
// itself - or a cycle between two - must not hang the panel.
func TestWANPortSurvivesACycleInTheParentChain(t *testing.T) {
	SetWANPortSeamsForTest(t, func() string { return "wan.20" }, board("eth1"))
	got := wanPortBaseFrom("13: wan.20@vlan20: <BROADCAST> mtu 1500\n" +
		"12: vlan20@wan.20: <BROADCAST> mtu 1500\n")
	if got != "wan.20" {
		t.Errorf("with a cycle, wanPortBaseFrom = %q, want the device name %q", got, "wan.20")
	}
}
