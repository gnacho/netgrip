package modules

import (
	"errors"
	"testing"
)

// The payload is the real shape of `ubus call network.interface.wan status`,
// trimmed to the fields the probe reads.
func wanStatusJSON(up, pending bool, addr, nexthop string, mask int) string {
	s := `{"up":` + boolJSON(up) + `,"pending":` + boolJSON(pending)
	if addr != "" {
		s += `,"ipv4-address":[{"address":"` + addr + `","mask":24}]`
	}
	if nexthop != "" {
		s += `,"route":[{"target":"0.0.0.0","mask":` + itoaJSON(mask) + `,"nexthop":"` + nexthop + `"}]`
	}
	return s + `}`
}

func boolJSON(b bool) string {
	if b {
		return "true"
	}
	return "false"
}

func itoaJSON(i int) string {
	if i == 0 {
		return "0"
	}
	return "24"
}

func withWANProbes(t *testing.T, payload string, statusErr error, pingOK bool) *int {
	t.Helper()
	pings := 0
	oldStatus, oldPing := wanLinkStatus, wanPing
	wanLinkStatus = func(string) ([]byte, error) {
		if statusErr != nil {
			return nil, statusErr
		}
		return []byte(payload), nil
	}
	wanPing = func(string) bool { pings++; return pingOK }
	t.Cleanup(func() { wanLinkStatus, wanPing = oldStatus, oldPing })
	return &pings
}

func TestProbeWANLinkHealthyNeedsBothSignals(t *testing.T) {
	withWANProbes(t, wanStatusJSON(true, false, "10.0.0.2", "10.0.0.1", 0), nil, true)
	link := ProbeWANLink("wan")
	if !link.Up || !link.Carries || !link.Healthy() {
		t.Fatalf("got %+v, want up and carrying", link)
	}
	if link.Gateway != "10.0.0.1" {
		t.Fatalf("gateway = %q, want 10.0.0.1", link.Gateway)
	}
}

// An address without a working path out is the static-config-with-a-wrong-
// gateway case: netifd is happy and nothing passes.
func TestProbeWANLinkUpButNothingAnswers(t *testing.T) {
	withWANProbes(t, wanStatusJSON(true, false, "10.0.0.2", "10.0.0.1", 0), nil, false)
	link := ProbeWANLink("wan")
	if !link.Up {
		t.Fatalf("got %+v, want up", link)
	}
	if link.Carries || link.Healthy() {
		t.Fatalf("got %+v, want not carrying", link)
	}
}

// PPPoE still authenticating. Not an answer, and above all not a failure.
func TestProbeWANLinkPendingIsNotHealthy(t *testing.T) {
	pings := withWANProbes(t, wanStatusJSON(false, true, "", "", 0), nil, true)
	link := ProbeWANLink("wan")
	if !link.Pending || link.Healthy() {
		t.Fatalf("got %+v, want pending and not healthy", link)
	}
	if *pings != 0 {
		t.Fatalf("pinged %d times while the link was pending, want 0", *pings)
	}
}

// An interface that is up with an address but has no default route is not the
// way out: pinging anything through it would prove nothing.
func TestProbeWANLinkWithoutDefaultRouteIsNotPinged(t *testing.T) {
	pings := withWANProbes(t, wanStatusJSON(true, false, "10.0.0.2", "", 0), nil, true)
	link := ProbeWANLink("wan")
	if link.Gateway != "" {
		t.Fatalf("gateway = %q, want empty", link.Gateway)
	}
	if link.Healthy() {
		t.Fatalf("got %+v, want not healthy", link)
	}
	if *pings != 0 {
		t.Fatalf("pinged %d times with no default route, want 0", *pings)
	}
}

// A route to the local subnet always exists. Reading it as the way out would
// make every misconfigured static WAN look healthy.
func TestProbeWANLinkIgnoresNonDefaultRoutes(t *testing.T) {
	payload := `{"up":true,"ipv4-address":[{"address":"10.0.0.2"}],` +
		`"route":[{"target":"10.0.0.0","mask":24,"nexthop":"10.0.0.1"}]}`
	pings := withWANProbes(t, payload, nil, true)
	link := ProbeWANLink("wan")
	if link.Gateway != "" || link.Healthy() {
		t.Fatalf("got %+v, want no gateway and not healthy", link)
	}
	if *pings != 0 {
		t.Fatalf("pinged %d times for a subnet route, want 0", *pings)
	}
}

// ubus not answering is "I do not know", and not knowing must never read as
// healthy: the window would be kept on no evidence at all.
func TestProbeWANLinkUnreadableIsNotHealthy(t *testing.T) {
	withWANProbes(t, "", errors.New("ubus: not found"), true)
	if link := ProbeWANLink("wan"); link.Healthy() || link.Up {
		t.Fatalf("got %+v, want zero value", link)
	}
}

func TestProbeWANLinkGarbagePayload(t *testing.T) {
	withWANProbes(t, "not json at all", nil, true)
	if link := ProbeWANLink("wan"); link.Healthy() {
		t.Fatalf("got %+v, want not healthy", link)
	}
}
