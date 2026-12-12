package modules

import (
	"strings"
	"testing"
)

func TestParseClientLimits(t *testing.T) {
	data := `# ip mbps
192.168.1.50 10
192.168.1.20 5

not a line
192.168.1.99 abc
192.168.1.300 8
192.168.1.20 0
`
	limits := parseClientLimits(data)
	if len(limits) != 2 {
		t.Fatalf("got %d limits, want 2: %+v", len(limits), limits)
	}
	// sorted by IP
	if limits[0].IP != "192.168.1.20" || limits[0].Mbps != 5 {
		t.Fatalf("first = %+v", limits[0])
	}
	if limits[1].IP != "192.168.1.50" || limits[1].Mbps != 10 {
		t.Fatalf("second = %+v", limits[1])
	}
}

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

// The command shape is what actually runs on the router; a broken rate string
// or a missing class would fail silently there.
func TestClientLimitOps(t *testing.T) {
	ops := clientLimitOps("br-lan", []clientLimit{
		{IP: "192.168.1.50", Mbps: 10},
		{IP: "192.168.1.20", Mbps: 5},
	})
	joined := ""
	for _, o := range ops {
		joined += o + "\n"
	}
	want := []string{
		"qdisc add dev br-lan root handle 1: htb default 9999",
		"class add dev br-lan parent 1: classid 1:10 htb rate 10mbit ceil 10mbit",
		"u32 match ip dst 192.168.1.50/32 flowid 1:10",
		"class add dev br-lan parent 1: classid 1:11 htb rate 5mbit ceil 5mbit",
		"u32 match ip dst 192.168.1.20/32 flowid 1:11",
	}
	for _, w := range want {
		found := false
		for _, o := range ops {
			if strings.Contains(o, w) {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("missing %q in ops:\n%s", w, joined)
		}
	}
}
