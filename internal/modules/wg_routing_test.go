package modules

import "testing"

// Peers written before the mode was stored have to be read back from their
// allowed_ips. Each case is a way that inference could lie.
func TestWGRoutingInferred(t *testing.T) {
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
		{"public range is split", []string{"203.0.113.0/24"}, true, wgRouteSplit},
		{"several ranges is split", []string{"192.168.1.0/24", "10.0.0.0/8"}, true, wgRouteSplit},
		{"not routed back is split", []string{"192.168.1.0/24"}, false, wgRouteSplit},
		{"empty is split", nil, true, wgRouteSplit},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := wgRoutingInferred(c.allowed, c.routeAll); got != c.want {
				t.Fatalf("got %q, want %q", got, c.want)
			}
		})
	}
}

// A stored mode is the operator's choice and wins over any inference: with the
// tunnel address in allowed_ips, every mode looks identical on disk, and a
// "full" peer would otherwise read back as "lan" because 10.x is private.
func TestWGRoutingOfPrefersTheStoredMode(t *testing.T) {
	tunnel := []string{"10.1.0.2/32"}
	for _, mode := range []string{wgRouteFull, wgRouteLAN, wgRouteSplit} {
		if got := wgRoutingOf(mode, tunnel, true); got != mode {
			t.Fatalf("stored %q read back as %q", mode, got)
		}
	}
	// No stored mode (peers from older versions) falls back to inference.
	if got := wgRoutingOf("", []string{"0.0.0.0/0", "::/0"}, true); got != wgRouteFull {
		t.Fatalf("legacy full peer read back as %q", got)
	}
	// Garbage in UCI is not a mode.
	if got := wgRoutingOf("everything", []string{"203.0.113.0/24"}, true); got != wgRouteSplit {
		t.Fatalf("invalid stored mode read back as %q", got)
	}
}

func TestWGClientNetworks(t *testing.T) {
	if got := wgClientNetworks(wgRouteFull, "", nil); len(got) != 2 || got[0] != "0.0.0.0/0" || got[1] != "::/0" {
		t.Fatalf("full = %v", got)
	}
	if got := wgClientNetworks(wgRouteLAN, "192.168.1.0/24", nil); len(got) != 1 || got[0] != "192.168.1.0/24" {
		t.Fatalf("lan = %v", got)
	}
	if got := wgClientNetworks(wgRouteLAN, "", nil); got != nil {
		t.Fatalf("lan without a subnet must be nil, got %v", got)
	}
	if got := wgClientNetworks(wgRouteSplit, "192.168.1.0/24", nil); got != nil {
		t.Fatalf("split builds nothing implicitly, got %v", got)
	}
	got := wgClientNetworks(wgRouteSplit, "", []string{"10.0.0.0/8", " ", "192.168.5.0/24"})
	if len(got) != 2 || got[0] != "10.0.0.0/8" || got[1] != "192.168.5.0/24" {
		t.Fatalf("split = %v", got)
	}
}

// The server peer never carries a default route: OpenWrt installs allowed_ips
// as routes, so 0.0.0.0/0 there replaces the router's own uplink (#1318).
func TestWGDefaultRouteDetection(t *testing.T) {
	for _, c := range []string{"0.0.0.0/0", "::/0", " ::/0 "} {
		if !wgIsDefaultRoute(c) {
			t.Fatalf("%q is a default route", c)
		}
	}
	for _, c := range []string{"10.1.0.2/32", "192.168.1.0/24", "0.0.0.0/1", ""} {
		if wgIsDefaultRoute(c) {
			t.Fatalf("%q is not a default route", c)
		}
	}
	if !wgHasDefaultRoute([]string{"10.1.0.2/32", "0.0.0.0/0"}) {
		t.Fatal("a list with 0.0.0.0/0 carries a default route")
	}
	if wgHasDefaultRoute([]string{"10.1.0.2/32"}) || wgHasDefaultRoute(nil) {
		t.Fatal("a tunnel address is not a default route")
	}
}

// The client profile needs a single-host address. A peer written by an older
// "full" mode has 0.0.0.0/0 in allowed_ips and no usable address, and saying so
// is what lets the caller assign a fresh one instead of exporting a broken
// profile with "Address = 0.0.0.0/0" (#1318).
func TestWGTunnelAddress(t *testing.T) {
	cases := []struct {
		name    string
		allowed []string
		want    string
	}{
		{"tunnel address", []string{"10.1.0.2/32"}, "10.1.0.2/32"},
		{"ipv6 host", []string{"fd00::2/128"}, "fd00::2/128"},
		{"skips the default routes", []string{"0.0.0.0/0", "::/0", "10.1.0.9/32"}, "10.1.0.9/32"},
		{"legacy full peer has none", []string{"0.0.0.0/0", "::/0"}, ""},
		{"a routed subnet is not an address", []string{"192.168.1.0/24"}, ""},
		{"empty", nil, ""},
		{"the unspecified address is nobody's", []string{"0.0.0.0", "::"}, ""},
		{"without a mask", []string{"0.0.0.0/0", "10.1.0.7"}, "10.1.0.7/32"},
		{"with the mask of the tunnel", []string{"192.168.1.0/24", "10.1.0.7/24"}, "10.1.0.7/32"},
		{"ipv6 without a mask", []string{"fd00::2"}, "fd00::2/128"},
		{"the entry with its /32 goes first", []string{"10.1.0.7", "10.1.0.2/32"}, "10.1.0.2/32"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := wgTunnelAddress(c.allowed); got != c.want {
				t.Fatalf("got %q, want %q", got, c.want)
			}
		})
	}
}

// Switching away from split clears the stored networks: leaving them behind
// brought the old list back the next time the peer was set to split.
func TestWGRoutingModeOps(t *testing.T) {
	ops := wgRoutingModeOps("network.wgpeer0", wgRouteFull, []string{"10.0.0.0/8"})
	if len(ops) != 2 {
		t.Fatalf("full writes the mode and clears the networks, got %v", ops)
	}
	if ops[0].Kind != "uci_delete" || ops[0].Args[0] != "network.wgpeer0."+wgRoutingNetsOption {
		t.Fatalf("first op should clear the networks, got %v", ops[0])
	}
	if ops[1].Kind != "uci_set" || ops[1].Args[1] != wgRouteFull {
		t.Fatalf("second op should store the mode, got %v", ops[1])
	}
	ops = wgRoutingModeOps("network.wgpeer0", wgRouteSplit, []string{"10.0.0.0/8", "", "192.168.5.0/24"})
	if len(ops) != 4 {
		t.Fatalf("split writes one op per network, got %v", ops)
	}
	for i, want := range []string{"10.0.0.0/8", "192.168.5.0/24"} {
		op := ops[2+i]
		if op.Kind != "uci_add_list" || op.Args[1] != want {
			t.Fatalf("network op %d = %v, want %q", i, op, want)
		}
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
	for _, c := range []string{"203.0.113.0/24", "172.32.0.0/16", "2001:db8::/32", "nope"} {
		if isPrivateCIDR(c) {
			t.Fatalf("%q should not be private", c)
		}
	}
}
