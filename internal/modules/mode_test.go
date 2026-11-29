package modules

import (
	"encoding/json"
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

// `network restart` returns before netifd has applied the new config, and the
// mode probe reads the live link state. Measured on a lab router (#819): the
// healthcheck passed on the old address while the probe still saw the old
// topology, so the change was rolled back without being given a chance.
func TestAwaitModeWaitsForTheNewTopology(t *testing.T) {
	var calls int
	probe := func() *ModeProbe {
		calls++
		if calls < 4 {
			return &ModeProbe{Mode: "router"}
		}
		return &ModeProbe{Mode: "ap"}
	}
	if !awaitMode("ap", probe, 500*time.Millisecond, 5*time.Millisecond) {
		t.Fatalf("a topology that converges in the window must count (calls=%d)", calls)
	}
	if calls < 4 {
		t.Fatalf("probe was not retried: calls=%d", calls)
	}
}

func TestAwaitModeGivesUpAfterTheWindow(t *testing.T) {
	var calls int
	start := time.Now()
	if awaitMode("ap", func() *ModeProbe { calls++; return &ModeProbe{Mode: "router"} }, 40*time.Millisecond, 10*time.Millisecond) {
		t.Fatal("a router that never converges must not report success")
	}
	if calls < 2 {
		t.Fatalf("probe was not retried before giving up: calls=%d", calls)
	}
	if time.Since(start) < 30*time.Millisecond {
		t.Fatal("gave up before the window elapsed")
	}
}

func TestAwaitModeReturnsImmediatelyWhenConverged(t *testing.T) {
	start := time.Now()
	if !awaitMode("ap", func() *ModeProbe { return &ModeProbe{Mode: "ap"} }, time.Second, 10*time.Millisecond) {
		t.Fatal("an already converged mode must count")
	}
	if time.Since(start) > 200*time.Millisecond {
		t.Fatal("must not sleep when the mode already matches")
	}
}

// In AP mode the static LAN address of router mode survives `network restart`
// for an instant, and OpenWrt's DHCP script adds a lease without the kernel's
// dynamic flag, so the kernel view cannot tell a lease from the static
// leftover. netifd can: it reports the proto it brought up. Measured on a lab
// router (#819).
func TestLanLeased(t *testing.T) {
	static, _ := json.Marshal(map[string]any{
		"up": true, "proto": "static",
		"ipv4-address": []map[string]any{{"address": "192.168.2.1", "mask": 24}},
	})
	leased, _ := json.Marshal(map[string]any{
		"up": true, "proto": "dhcp",
		"ipv4-address": []map[string]any{{"address": "192.168.1.99", "mask": 24}},
	})
	noAddr, _ := json.Marshal(map[string]any{
		"up": true, "proto": "dhcp", "ipv4-address": []any{},
	})
	down, _ := json.Marshal(map[string]any{"up": false, "proto": "dhcp"})
	if lanLeased(static) {
		t.Error("a static address is not a lease, even when it is up")
	}
	if lanLeased(noAddr) {
		t.Error("a DHCP client with no address is not reachable")
	}
	if lanLeased(down) {
		t.Error("an interface that is down is not reachable")
	}
	if lanLeased([]byte("not json")) {
		t.Error("garbage must not count as a lease")
	}
	if !lanLeased(leased) {
		t.Error("an up DHCP client with an address must count")
	}
}

// The forward AP path stops dnsmasq and the firewall. Restoring only the
// config files left a rolled-back router with both services down, measured on
// a lab router (#819): it kept forwarding without a firewall or a DHCP server.
func TestRestoreServiceOps(t *testing.T) {
	ops := restoreServiceOps(&ModeProbe{DnsmasqOn: true, FirewallOn: false})
	want := [][2]string{
		{"dnsmasq", "enable"},
		{"dnsmasq", "start"},
		{"firewall", "disable"},
		{"firewall", "stop"},
	}
	if len(ops) != len(want) {
		t.Fatalf("want %d ops, got %d: %+v", len(want), len(ops), ops)
	}
	for i, w := range want {
		if ops[i].Kind != "initd" || len(ops[i].Args) != 2 || ops[i].Args[0] != w[0] || ops[i].Args[1] != w[1] {
			t.Errorf("op %d = %+v, want initd %s %s", i, ops[i], w[0], w[1])
		}
	}
}

// The AP conversion replaces the LAN's static address with a DHCP client. The
// way back needs that address from somewhere: without it the router branch has
// nothing to restore, the healthcheck fails and the router stays in AP
// (measured on a lab router, #819).
func TestParseLanState(t *testing.T) {
	if st, ok := parseLanState([]byte(`{"ipaddr":"192.168.2.1","netmask":"255.255.255.0"}`)); !ok || st.IPAddr != "192.168.2.1" || st.Netmask != "255.255.255.0" {
		t.Errorf("valid state not parsed: %+v ok=%v", st, ok)
	}
	if _, ok := parseLanState([]byte(`{"netmask":"255.255.255.0"}`)); ok {
		t.Error("a state without an address is no state")
	}
	if _, ok := parseLanState([]byte("not json")); ok {
		t.Error("garbage is no state")
	}
	if _, ok := parseLanState(nil); ok {
		t.Error("an empty file is no state")
	}
}

func TestSaveLoadClearLanState(t *testing.T) {
	old := lanStateFile
	lanStateFile = t.TempDir() + "/lan.json"
	t.Cleanup(func() { lanStateFile = old })

	if _, ok := loadLanState(); ok {
		t.Fatal("a missing file is no state")
	}
	if err := saveLanState("", "255.255.255.0"); err == nil {
		t.Error("saving no address must fail")
	}
	if err := saveLanState("192.168.2.1", "255.255.255.0"); err != nil {
		t.Fatalf("save: %v", err)
	}
	if st, ok := loadLanState(); !ok || st.IPAddr != "192.168.2.1" {
		t.Fatalf("load = %+v ok=%v", st, ok)
	}
	clearLanState()
	if _, ok := loadLanState(); ok {
		t.Error("clear must remove the state")
	}
}

func TestModeOpsRouterNeedsTheSavedLanAddress(t *testing.T) {
	old := lanStateFile
	lanStateFile = t.TempDir() + "/missing.json"
	t.Cleanup(func() { lanStateFile = old })

	if _, err := modeOps("router", &ModeProbe{Mode: "ap"}); err == nil {
		t.Fatal("switching back with no saved LAN address must fail loudly")
	}
}
