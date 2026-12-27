package modules

import (
	"fmt"
	"reflect"
	"testing"
)

type wgAddressCase struct {
	name    string
	address string     // the interface's addresses, the way `uci get` prints the list
	peers   [][]string // the allowed_ips of each peer
	want    string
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
			if got := nextWGAddress(probe); got != c.want {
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
		// Not an error: with nothing left it still answers .254, as it always
		// did. Whether it should refuse instead is a separate question.
		{
			name:    "the range is used up",
			address: "10.66.0.1/24",
			peers:   wgHosts("10.66.0", 2, 254),
			want:    "10.66.0.254/32",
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
