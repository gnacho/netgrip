package modules

import (
	"testing"
	"time"
)

func TestComputeRole(t *testing.T) {
	cases := []struct {
		name string
		p    *ModeProbe
		want string
	}{
		{"wan uplink is a router", &ModeProbe{WanConfigured: true}, "router"},
		{"wan in bridge is not a router", &ModeProbe{WanConfigured: true, WanInBridge: true, HasWifi: true}, "ap"},
		{"no wan with radios is an ap", &ModeProbe{HasWifi: true}, "ap"},
		{"no wan no radios is a switch regardless of port count", &ModeProbe{PortCount: 5}, "switch"},
		{"no wan no radios few ports still a switch", &ModeProbe{PortCount: 2}, "switch"},
	}
	for _, c := range cases {
		if got := computeRole(c.p); got != c.want {
			t.Errorf("%s: computeRole = %q, want %q", c.name, got, c.want)
		}
	}
}

func TestIsGatewayByUplinkNames(t *testing.T) {
	cases := []struct {
		name                string
		ifaceNames          []string
		activeName          string
		activeSectionExists bool
		want                bool
	}{
		{"wan section settles it even when lan carries the route", []string{"loopback", "lan", "wan"}, "lan", true, true},
		{"wan6-only uplink still a gateway", []string{"lan", "wan6"}, "lan", true, true},
		{"multiwan wanb counts", []string{"lan", "wan", "wanb"}, "wan", true, true},
		{"renamed uplink without wan section wins via route", []string{"lan", "isp"}, "isp", true, true},
		{"dhcp-managed lan is not a gateway (switch)", []string{"loopback", "lan"}, "lan", true, false},
		{"dhcp-managed lan with radios is not a gateway (ap)", []string{"lan"}, "lan", true, false},
		{"no uplink at all", []string{"lan"}, "wan", false, false},
		{"empty active name is not a gateway", []string{"lan"}, "", false, false},
	}
	for _, c := range cases {
		if got := isGatewayByUplinkNames(c.ifaceNames, c.activeName, c.activeSectionExists); got != c.want {
			t.Errorf("%s: isGatewayByUplinkNames = %v, want %v", c.name, got, c.want)
		}
	}
}

// ProbeMode wires the computed role into the probe; on a host without ubus
// it degrades to the ap/switch default, which must still carry a role.
func TestProbeModeAlwaysSetsRole(t *testing.T) {
	if p := ProbeMode(); p.Role == "" {
		t.Errorf("ProbeMode role is empty (probe: %+v)", p)
	}
}

// On AP mode the LAN becomes a DHCP client: the bridge holds no address
// until the upstream hands a lease, which takes seconds. Probing once,
// immediately after `network restart`, failed on a healthy transition and
// rolled the change back (#819).
func TestAwaitLanAddressWaitsForLateLease(t *testing.T) {
	var calls int
	hasAddr := func() bool {
		calls++
		return calls >= 4
	}
	if !awaitRouterAlive(hasAddr, 500*time.Millisecond, 5*time.Millisecond) {
		t.Fatalf("a lease that arrives in the window must count as alive (calls=%d)", calls)
	}
	if calls < 4 {
		t.Fatalf("probe was not retried: calls=%d", calls)
	}
}

func TestAwaitLanAddressGivesUpAfterTheWindow(t *testing.T) {
	var calls int
	start := time.Now()
	if awaitRouterAlive(func() bool { calls++; return false }, 40*time.Millisecond, 10*time.Millisecond) {
		t.Fatal("no address must report dead")
	}
	if calls < 2 {
		t.Fatalf("probe was not retried before giving up: calls=%d", calls)
	}
	if time.Since(start) < 30*time.Millisecond {
		t.Fatal("gave up before the DHCP window elapsed")
	}
}

func TestAwaitLanAddressReturnsImmediatelyWhenUp(t *testing.T) {
	start := time.Now()
	if !awaitRouterAlive(func() bool { return true }, time.Second, 10*time.Millisecond) {
		t.Fatal("an address already present must count as alive")
	}
	if time.Since(start) > 200*time.Millisecond {
		t.Fatal("must not sleep when the address is already there")
	}
}
