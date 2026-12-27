package modules

import (
	"errors"
	"fmt"
	"reflect"
	"testing"
)

type wgAddressCase struct {
	name    string
	address string     // the interface's addresses, the way `uci get` prints the list
	peers   [][]string // the allowed_ips of each peer
	want    string     // "" when no address is left
}

// wgHosts is one peer per address from prefix.from to prefix.to, each with
// the /32 the panel writes.
func wgHosts(prefix string, from, to int) [][]string {
	var peers [][]string
	for i := from; i <= to; i++ {
		peers = append(peers, []string{fmt.Sprintf("%s.%d/32", prefix, i)})
	}
	return peers
}

func runWGAddressCases(t *testing.T, cases []wgAddressCase) {
	t.Helper()
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			probe := &WGProbe{Address: c.address, Peers: []WGPeer{}}
			for i, allowed := range c.peers {
				probe.Peers = append(probe.Peers, WGPeer{Section: fmt.Sprintf("wgpeer%d", i), AllowedIPs: allowed})
			}
			got, err := nextWGAddress(probe)
			if err != nil && c.want != "" || err == nil && c.want == "" {
				t.Fatalf("nextWGAddress: %q, %v", got, err)
			}
			if got != c.want {
				t.Errorf("nextWGAddress = %q, want %q", got, c.want)
			}
		})
	}
}

// What nextWGAddress answered before it learned about the interface address
// and about hosts written without a mask (#1600), and still has to: the first
// free host of the server's /24, always with its /32.
func TestNextWGAddressKeepsItsAnswers(t *testing.T) {
	runWGAddressCases(t, []wgAddressCase{
		{name: "server at .1 and no peers", address: "10.66.0.1/24", want: "10.66.0.2/32"},
		{name: "server at .1 and two peers", address: "10.66.0.1/24", peers: wgHosts("10.66.0", 2, 3), want: "10.66.0.4/32"},
		{
			name:    "a removed peer left a gap",
			address: "10.66.0.1/24",
			peers:   [][]string{{"10.66.0.2/32"}, {"10.66.0.4/32"}},
			want:    "10.66.0.3/32",
		},
		{name: "server at .254", address: "10.66.0.254/24", want: "10.66.0.2/32"},
		{name: "server address without a mask", address: "10.66.0.1", want: "10.66.0.2/32"},
		{name: "server in a /16", address: "10.66.0.1/16", want: "10.66.0.2/32"},
		{name: "no address", address: "", want: "10.66.0.2/32"},
		{name: "only an IPv6 address", address: "fd00:66::1/64", want: "10.66.0.2/32"},
		{name: "IPv4 and then IPv6 on the interface", address: "10.66.0.1/24 fd00:66::1/64", want: "10.66.0.2/32"},
		{
			name:    "a peer with its /32",
			address: "10.0.0.1/24",
			peers:   wgHosts("10.0.0", 2, 5),
			want:    "10.0.0.6/32",
		},
		// A site-to-site peer routes a network. A network is not a host: it
		// reserves nothing, and it does not use up the range it covers.
		{
			name:    "a peer that routes the whole tunnel subnet",
			address: "10.0.0.1/24",
			peers:   [][]string{{"10.0.0.0/24"}},
			want:    "10.0.0.2/32",
		},
		{
			name:    "a peer with its address and a remote network",
			address: "10.0.0.1/24",
			peers:   [][]string{{"10.0.0.2/32", "192.168.50.0/24"}},
			want:    "10.0.0.3/32",
		},
		{
			name:    "a routed network that starts on the next candidate",
			address: "10.0.0.1/24",
			peers:   [][]string{{"10.0.0.2/32"}, {"10.0.0.3/32"}, {"10.0.0.4/30"}},
			want:    "10.0.0.4/32",
		},
		{
			name:    "a peer with only IPv6",
			address: "10.0.0.1/24",
			peers:   [][]string{{"fd00:66::2/128"}},
			want:    "10.0.0.2/32",
		},
		{
			name:    "a peer with IPv4 and IPv6",
			address: "10.0.0.1/24",
			peers:   [][]string{{"10.0.0.2/32", "fd00:66::2/128"}},
			want:    "10.0.0.3/32",
		},
		{
			name:    "a peer from the old full mode",
			address: "10.0.0.1/24",
			peers:   [][]string{{"0.0.0.0/0", "::/0"}},
			want:    "10.0.0.2/32",
		},
	})
}

// The two ways an address in use was handed out again (#1600): the
// interface's own address was never counted, and a host written without a
// mask did not match the /32 it was compared with.
func TestNextWGAddressSkipsServerAndBareIPs(t *testing.T) {
	runWGAddressCases(t, []wgAddressCase{
		{name: "server at .2", address: "10.66.0.2/24", want: "10.66.0.3/32"},
		{name: "server at .2 and a peer at .3", address: "10.66.0.2/24", peers: wgHosts("10.66.0", 3, 3), want: "10.66.0.4/32"},
		{name: "server at .3 and a peer at .2", address: "10.66.0.3/24", peers: wgHosts("10.66.0", 2, 2), want: "10.66.0.4/32"},
		{name: "server at .2 with IPv6 after it", address: "10.66.0.2/24 fd00:66::2/64", want: "10.66.0.3/32"},
		{name: "server at .2 with IPv6 before it", address: "fd00:66::2/64 10.66.0.2/24", want: "10.66.0.3/32"},
		{name: "two addresses in the same network", address: "10.66.0.2/24 10.66.0.3/24", want: "10.66.0.4/32"},
		{name: "two addresses in two networks", address: "10.66.0.2/24 10.77.0.1/24", want: "10.66.0.3/32"},
		{
			name:    "a peer without a mask",
			address: "10.0.0.1/24",
			peers:   append(wgHosts("10.0.0", 2, 4), []string{"10.0.0.5"}),
			want:    "10.0.0.6/32",
		},
		{
			name:    "only a peer without a mask",
			address: "10.66.0.1/24",
			peers:   [][]string{{"10.66.0.2"}},
			want:    "10.66.0.3/32",
		},
		// The client's own Address line pasted into allowed_ips: it names a
		// host, whatever mask came with it.
		{
			name:    "a peer whose host carries the network mask",
			address: "10.0.0.1/24",
			peers:   append(wgHosts("10.0.0", 2, 4), []string{"10.0.0.5/24"}),
			want:    "10.0.0.6/32",
		},
	})
}

// With a list of addresses the range is the /24 of the first IPv4 one. The
// old code split the whole list on dots, so these two came out as text that
// is not an address and as a fixed 10.66.0.2 that is in neither network.
func TestNextWGAddressReadsTheAddressList(t *testing.T) {
	runWGAddressCases(t, []wgAddressCase{
		{name: "IPv6 before the server at .1", address: "fd00:66::1/64 10.66.0.1/24", want: "10.66.0.2/32"},
		{name: "two networks, neither of them the default", address: "192.168.90.1/24 10.20.0.1/24", want: "192.168.90.2/32"},
	})
}

// The range is the network of the tunnel, and one that is used up is an error:
// it answered .254, which another peer already held (#1672).
func TestNextWGAddressFollowsTheMask(t *testing.T) {
	runWGAddressCases(t, []wgAddressCase{
		{name: "used up", address: "10.66.0.1/24", peers: wgHosts("10.66.0", 2, 254)},
		{name: "used up with the server at .254", address: "10.66.0.254/24", peers: wgHosts("10.66.0", 2, 253)},
		{name: "a /25 in the upper half", address: "10.66.0.129/25", want: "10.66.0.130/32"},
		{name: "a /29 stops before its broadcast", address: "10.66.0.1/29", peers: wgHosts("10.66.0", 2, 6)},
		{name: "a /30 with the server at .2", address: "10.66.0.2/30", want: "10.66.0.1/32"},
		{name: "a /31", address: "10.66.0.0/31", want: "10.66.0.1/32"},
		{name: "a /23 goes on after its first /24", address: "10.66.0.1/23", peers: wgHosts("10.66.0", 2, 254), want: "10.66.1.2/32"},
		{name: "a /23 starts in the /24 of the server", address: "10.66.1.1/23", want: "10.66.1.2/32"},
		{name: "a /23 comes back to its first /24", address: "10.66.1.1/23", peers: wgHosts("10.66.1", 2, 254), want: "10.66.0.2/32"},
	})
}

// With no address left nothing is written.
func TestAddWGPeerRefusesWhenTheRangeIsFull(t *testing.T) {
	config := "network.wg0=interface\nnetwork.wg0.proto='wireguard'\nnetwork.wg0.listen_port='51820'\n" +
		"network.wg0.addresses='10.66.0.1/30'\n" + wgFakePeer("@wireguard_wg0[0]", "wg0", 'L', "10.66.0.2/32") +
		wgFakePeer("@wireguard_wg0[1]", "wg0", 'O', "0.0.0.0/0")
	read := fakeWGRouter(t, config)
	if _, rolledBack, err := AddWGPeer("phone", wgFakeKey('N'), nil, false); !errors.Is(err, errWGRangeFull) || rolledBack {
		t.Errorf("AddWGPeer: err=%v rolledBack=%v", err, rolledBack)
	}
	if _, rolledBack, err := SetWGPeerRouting(wgFakeKey('O'), wgRouteFull, nil); !errors.Is(err, errWGRangeFull) || rolledBack {
		t.Errorf("SetWGPeerRouting: err=%v rolledBack=%v", err, rolledBack)
	}
	if read() != config {
		t.Errorf("the config changed:\n%s", read())
	}
}

// wg0 must not list the peers of wg01.
func TestWGPeersOfAnInterfaceWithALongerName(t *testing.T) {
	fakeWGRouter(t, wgFakeServer+wgFakePeer("@wireguard_wg0[0]", "wg0", 'A', "10.66.0.2/32")+
		wgFakePeer("@wireguard_wg01[0]", "wg01", 'B', "10.77.0.2/32"))
	if peers := wgPeers(); len(peers) != 1 || peers[0].PublicKey != wgFakeKey('A') {
		t.Errorf("peers of wg0: %+v", peers)
	}
}

// The same through the real add path: a server at .2, with an IPv6 address
// next to it, and a peer LuCI wrote without a mask at .3.
func TestAddWGPeerDoesNotHandOutAnAddressInUse(t *testing.T) {
	fakeWGRouter(t, "network.wg0=interface\n"+
		"network.wg0.proto='wireguard'\n"+
		"network.wg0.listen_port='51820'\n"+
		"network.wg0.addresses='10.66.0.2/24' 'fd00:66::2/64'\n"+
		wgFakePeer("@wireguard_wg0[0]", "wg0", 'L', "10.66.0.3"))

	newKey := wgFakeKey('N')
	probe, rolledBack, err := AddWGPeer("new phone", newKey, nil, false)
	if err != nil || rolledBack {
		t.Fatalf("AddWGPeer: err=%v rolledBack=%v", err, rolledBack)
	}
	for _, p := range probe.Peers {
		if p.PublicKey != newKey {
			continue
		}
		if want := []string{"10.66.0.4/32"}; !reflect.DeepEqual(p.AllowedIPs, want) {
			t.Fatalf("the new peer got %v, want %v: .2 is the server and .3 is a peer", p.AllowedIPs, want)
		}
		return
	}
	t.Fatalf("the new peer is not in the probe: %+v", probe.Peers)
}

// wgRoutingAddressCase is one peer whose routing mode is changed, with at
// most one other peer next to it.
type wgRoutingAddressCase struct {
	name   string
	target string // the allowed_ips entry of the peer whose mode changes
	other  string // the entry of a second peer, "" when there is none
	want   string
}

// runWGRoutingAddressCases changes the mode of the first peer through the
// real SetWGPeerRouting and checks the address it is left with. Nothing else
// in the config may change.
func runWGRoutingAddressCases(t *testing.T, cases []wgRoutingAddressCase) {
	t.Helper()
	const target = "@wireguard_wg0[0]"
	targetKey := wgFakeKey('T')
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			network := wgFakeServer + wgFakePeer(target, "wg0", 'T', c.target)
			if c.other != "" {
				network += wgFakePeer("@wireguard_wg0[1]", "wg0", 'O', c.other)
			}
			read := fakeWGRouter(t, network)
			rest := parseUCIShow(read(), "network")
			delete(rest, target)

			probe, rolledBack, err := SetWGPeerRouting(targetKey, wgRouteFull, nil)
			if err != nil || rolledBack {
				t.Fatalf("SetWGPeerRouting: err=%v rolledBack=%v", err, rolledBack)
			}
			if got := parseUCIShow(read(), "network")[target].Options["allowed_ips"]; !reflect.DeepEqual(got, []string{c.want}) {
				t.Errorf("the peer at %s is left with %v, want [%s]", c.target, got, c.want)
			}
			for _, p := range probe.Peers {
				if p.PublicKey == targetKey && !reflect.DeepEqual(p.AllowedIPs, []string{c.want}) {
					t.Errorf("the probe reports %v for the peer, want [%s]", p.AllowedIPs, c.want)
				}
			}
			if rewritten := wgRewrittenSections(rest, parseUCIShow(read(), "network")); len(rewritten) != 0 {
				t.Errorf("changing the mode of one peer rewrote %v", rewritten)
			}
		})
	}
}

// Changing the routing mode of a peer leaves it on the address it has.
// wgTunnelAddress only knows an address by its /32, so a peer written without
// one is given an address again, and its own entry must not count as taken
// while that address is picked: it would be moved off it and its device
// would stop connecting (#1600).
func TestSetWGPeerRoutingKeepsABareAddress(t *testing.T) {
	runWGRoutingAddressCases(t, []wgRoutingAddressCase{
		{name: "alone", target: "10.66.0.2", want: "10.66.0.2/32"},
		{name: "before another bare peer", target: "10.66.0.2", other: "10.66.0.3", want: "10.66.0.2/32"},
		{name: "after a peer with its /32", target: "10.66.0.3", other: "10.66.0.2/32", want: "10.66.0.3/32"},
		{name: "bare and not the first free one", target: "10.66.0.7", want: "10.66.0.7/32"},
		{name: "written with the network mask, further on", target: "10.66.0.7/24", want: "10.66.0.7/32"},
		{name: "written with the network mask", target: "10.66.0.2/24", want: "10.66.0.2/32"},
		{name: "after another bare peer", target: "10.66.0.3", other: "10.66.0.2", want: "10.66.0.3/32"},
	})
}

// What a change of mode did before the peer's own entries stopped counting,
// and still has to: a peer known by its /32 stays where it is, and one from
// the old full mode, which has no address, gets the first one nobody holds.
func TestSetWGPeerRoutingKeepsItsAnswers(t *testing.T) {
	runWGRoutingAddressCases(t, []wgRoutingAddressCase{
		{name: "a peer with its /32", target: "10.66.0.5/32", want: "10.66.0.5/32"},
		{name: "a peer with its /32 after another", target: "10.66.0.3/32", other: "10.66.0.2/32", want: "10.66.0.3/32"},
		{name: "a peer from the old full mode", target: "0.0.0.0/0", other: "10.66.0.2/32", want: "10.66.0.3/32"},
	})
}
