package modules

import "testing"

// The mode is derived from what is stored, so an edit shows the truth. Each
// case is a way the derivation could lie.
func TestWGRoutingOf(t *testing.T) {
	cases := []struct {
		name     string
		allowed  []string
		routeAll bool
		want     string
	}{
		{"everything is full", []string{"0.0.0.0/0", "::/0"}, true, wgRouteFull},
		{"one private range routed is lan", []string{"192.168.1.0/24"}, true, wgRouteLAN},
		{"10 dot range is lan", []string{"10.0.0.0/8"}, true, wgRouteLAN},
		{"172.16 range is lan", []string{"172.20.0.0/16"}, true, wgRouteLAN},
		{"public range is split", []string{"8.8.8.0/24"}, true, wgRouteSplit},
		{"several ranges is split", []string{"192.168.1.0/24", "10.0.0.0/8"}, true, wgRouteSplit},
		{"not routed back is split", []string{"192.168.1.0/24"}, false, wgRouteSplit},
		{"empty is split", nil, true, wgRouteSplit},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := wgRoutingOf(c.allowed, c.routeAll); got != c.want {
				t.Fatalf("got %q, want %q", got, c.want)
			}
		})
	}
}

func TestWGRoutingIPs(t *testing.T) {
	if got := wgRoutingIPs(wgRouteFull, ""); len(got) != 2 || got[0] != "0.0.0.0/0" || got[1] != "::/0" {
		t.Fatalf("full = %v", got)
	}
	if got := wgRoutingIPs(wgRouteLAN, "192.168.1.0/24"); len(got) != 1 || got[0] != "192.168.1.0/24" {
		t.Fatalf("lan = %v", got)
	}
	if got := wgRoutingIPs(wgRouteLAN, ""); got != nil {
		t.Fatalf("lan without a subnet must be nil, got %v", got)
	}
	if got := wgRoutingIPs(wgRouteSplit, "192.168.1.0/24"); got != nil {
		t.Fatalf("split builds nothing implicitly, got %v", got)
	}
}

func TestValidWGRouting(t *testing.T) {
	for _, m := range []string{wgRouteFull, wgRouteLAN, wgRouteSplit} {
		if !validWGRouting(m) {
			t.Fatalf("%q should be valid", m)
		}
	}
	for _, m := range []string{"", "all", "everything", "FULL"} {
		if validWGRouting(m) {
			t.Fatalf("%q should not be valid", m)
		}
	}
}

func TestIsPrivateCIDR(t *testing.T) {
	for _, c := range []string{"10.0.0.0/8", "192.168.0.0/16", "172.16.0.0/12", "172.31.0.0/16"} {
		if !isPrivateCIDR(c) {
			t.Fatalf("%q should be private", c)
		}
	}
	for _, c := range []string{"8.8.8.0/24", "172.32.0.0/16", "2001:db8::/32", "nope"} {
		if isPrivateCIDR(c) {
			t.Fatalf("%q should not be private", c)
		}
	}
}
