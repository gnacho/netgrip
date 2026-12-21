package modules

import (
	"errors"
	"testing"
	"time"

	"github.com/gnacho/netgrip/internal/ubus"
)

func withWANStatus(t *testing.T, st *ubus.WanStatus, err error) {
	t.Helper()
	old := wanLinkStatus
	wanLinkStatus = func() (*ubus.WanStatus, error) { return st, err }
	t.Cleanup(func() { wanLinkStatus = old })
}

// The address is the whole point of the check: "up" alone is what a PPPoE
// session with a wrong password and a DHCP client with no lease both report.
func TestProbeWANLinkNeedsAnAddress(t *testing.T) {
	cases := []struct {
		name string
		st   *ubus.WanStatus
		want bool
	}{
		{"present, up and addressed is healthy",
			&ubus.WanStatus{Present: true, Up: true, IPv4: []string{"10.0.0.2"}}, true},
		{"up with no address is not",
			&ubus.WanStatus{Present: true, Up: true}, false},
		{"addressed but not up is not",
			&ubus.WanStatus{Present: true, IPv4: []string{"10.0.0.2"}}, false},
		{"absent interface is not",
			&ubus.WanStatus{Up: true, IPv4: []string{"10.0.0.2"}}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			withWANStatus(t, c.st, nil)
			if got := ProbeWANLink().Healthy(); got != c.want {
				t.Fatalf("Healthy() = %v, want %v", got, c.want)
			}
		})
	}
}

// The regression this guards (#1368): health must not depend on anything the
// gateway chooses to answer. An uplink that is up with an address is healthy
// whether or not ICMP gets a reply, because plenty of ISP next hops drop it,
// and reverting a working config is worse than keeping a broken one.
func TestProbeWANLinkDoesNotDependOnTheGatewayAnswering(t *testing.T) {
	withWANStatus(t, &ubus.WanStatus{
		Present: true, Up: true, IPv4: []string{"10.0.0.2"}, Gateway: "10.0.0.1",
	}, nil)
	link := ProbeWANLink()
	if !link.Healthy() {
		t.Fatalf("got %+v, want healthy with no reachability test at all", link)
	}
	if link.Gateway != "10.0.0.1" {
		t.Fatalf("gateway = %q, want it carried through for the log", link.Gateway)
	}
}

// ubus not answering is "I do not know", and not knowing must never read as
// healthy: the window would be kept on no evidence.
func TestProbeWANLinkUnreadableIsNotHealthy(t *testing.T) {
	withWANStatus(t, nil, errors.New("ubus: not found"))
	if link := ProbeWANLink(); link.Healthy() {
		t.Fatalf("got %+v, want not healthy", link)
	}
	withWANStatus(t, nil, nil)
	if link := ProbeWANLink(); link.Healthy() {
		t.Fatalf("nil status read as %+v, want not healthy", link)
	}
}

// A flat window is wrong in both directions, so the proto picks it.
func TestWANHealthWindowFollowsTheProto(t *testing.T) {
	if got := WANHealthWindow("pppoe"); got != 45*time.Second {
		t.Fatalf("pppoe window = %v, want 45s", got)
	}
	for _, proto := range []string{"dhcp", "static", ""} {
		if got := WANHealthWindow(proto); got != 20*time.Second {
			t.Fatalf("%q window = %v, want 20s", proto, got)
		}
	}
	if WANHealthWindow("pppoe") <= WANHealthWindow("dhcp") {
		t.Fatal("pppoe must get more time than dhcp, not less")
	}
}
