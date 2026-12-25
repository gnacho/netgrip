package modules

import (
	"strings"
	"testing"
)

func TestIPParsingGuards(t *testing.T) {
	for _, ok := range []string{"192.168.1.1", "10.0.0.255", "1.2.3.4"} {
		if !isIPv4Literal(ok) {
			t.Fatalf("%q should parse", ok)
		}
	}
	for _, bad := range []string{"192.168.1", "192.168.1.256", "a.b.c.d", "", "1.2.3.4.5"} {
		if isIPv4Literal(bad) {
			t.Fatalf("%q should not parse", bad)
		}
	}
}

func TestNormalizeLimit(t *testing.T) {
	// A limit needs at least one direction, and the address must be real.
	if _, err := normalizeLimit(clientLimit{IP: "192.168.1.5", Down: 0, Up: 0}); err == nil {
		t.Fatal("a limit with no direction must be refused")
	}
	if _, err := normalizeLimit(clientLimit{IP: "192.168.1.300", Down: 5}); err == nil {
		t.Fatal("a bad address must be refused")
	}
	if _, err := normalizeLimit(clientLimit{IP: "192.168.1.5", Down: -1}); err == nil {
		t.Fatal("a negative rate must be refused")
	}
	got, err := normalizeLimit(clientLimit{MAC: "AA:BB:CC:DD:EE:FF", IP: "192.168.1.5", Down: 10})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.MAC != "aa:bb:cc:dd:ee:ff" {
		t.Fatalf("mac not lowercased: %q", got.MAC)
	}
}

// The command shape is what actually runs on the router; a broken rate string
// or a missing class would fail silently there.
func TestClientLimitOps(t *testing.T) {
	ops := clientLimitOps("br-lan", []clientLimit{
		{MAC: "aa:bb:cc:dd:ee:01", IP: "192.168.1.50", Down: 10, Up: 2},
		{MAC: "aa:bb:cc:dd:ee:02", IP: "192.168.1.20", Down: 5, Up: 1},
	})
	joined := strings.Join(ops, "\n")
	want := []string{
		"qdisc add dev br-lan root handle 1: htb default 9999",
		"class add dev br-lan parent 1: classid 1:10 htb rate 10mbit ceil 10mbit",
		"u32 match ip dst 192.168.1.50/32 flowid 1:10",
		"class add dev br-lan parent 1: classid 1:11 htb rate 5mbit ceil 5mbit",
		"u32 match ip dst 192.168.1.20/32 flowid 1:11",
		"qdisc add dev br-lan handle ffff: ingress",
		"u32 match ip src 192.168.1.50/32 police rate 2mbit burst 131072 drop",
		"u32 match ip src 192.168.1.20/32 police rate 1mbit burst 131072 drop",
	}
	for _, w := range want {
		if !strings.Contains(joined, w) {
			t.Fatalf("missing %q in ops:\n%s", w, joined)
		}
	}
}

// A device capped only down must not get an ingress qdisc: adding one with no
// up filter would be a no-op that still costs a qdisc on the bridge.
func TestClientLimitOpsDownOnly(t *testing.T) {
	ops := clientLimitOps("br-lan", []clientLimit{{IP: "192.168.1.50", Down: 10}})
	joined := strings.Join(ops, "\n")
	if strings.Contains(joined, "handle ffff: ingress") {
		t.Fatalf("down-only limits must not add an ingress qdisc:\n%s", joined)
	}
	if !strings.Contains(joined, "u32 match ip dst 192.168.1.50/32 flowid 1:10") {
		t.Fatalf("down filter missing:\n%s", joined)
	}
}
