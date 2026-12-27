package modules

import (
	"slices"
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

// With nothing to limit the bridge must end up with no qdisc of ours: the two
// deletes and nothing else. The htb root and its 1000 Mbit default class used
// to follow them even for an empty set, so removing the last limit left a
// 1 Gbit shaper on the bridge until the next reboot.
func TestClientLimitOpsNothingToLimit(t *testing.T) {
	want := []string{
		"qdisc del dev br-lan root",
		"qdisc del dev br-lan ingress",
	}
	cases := []struct {
		name   string
		limits []clientLimit
	}{
		{"nil", nil},
		{"empty", []clientLimit{}},
		// A row without an address builds no class and no filter.
		{"only rows without an address", []clientLimit{{MAC: "aa:bb:cc:dd:ee:01", Down: 10, Up: 2}}},
		{"only rows without a direction", []clientLimit{{IP: "192.168.1.50"}}},
	}
	for _, c := range cases {
		if got := clientLimitOps("br-lan", c.limits); !slices.Equal(got, want) {
			t.Errorf("%s: ops =\n%s\nwant only the two deletes:\n%s", c.name, strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
	}
}

// The whole command list for one capped device, in order. This is what runs
// on the router, so it is pinned literally.
func TestClientLimitOpsOneLimitLiteral(t *testing.T) {
	got := clientLimitOps("br-lan", []clientLimit{{MAC: "aa:bb:cc:dd:ee:01", IP: "192.168.1.50", Down: 10, Up: 2}})
	want := []string{
		"qdisc del dev br-lan root",
		"qdisc del dev br-lan ingress",
		"qdisc add dev br-lan root handle 1: htb default 9999",
		"class add dev br-lan parent 1: classid 1:9999 htb rate 1000mbit ceil 1000mbit",
		"class add dev br-lan parent 1: classid 1:10 htb rate 10mbit ceil 10mbit",
		"filter add dev br-lan parent 1: protocol ip prio 10 u32 match ip dst 192.168.1.50/32 flowid 1:10",
		"qdisc add dev br-lan handle ffff: ingress",
		"filter add dev br-lan parent ffff: protocol ip prio 20 u32 match ip src 192.168.1.50/32 police rate 2mbit burst 131072 drop",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("ops =\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// bridgeTc is the little of the kernel these commands depend on: whether the
// bridge has a root htb and an ingress qdisc, and which classes exist. It
// answers the way tc does, so a command that needs a parent that is not there
// fails here too.
type bridgeTc struct {
	root    bool
	ingress bool
	classes map[string]bool
}

func (k *bridgeTc) run(op string) (string, bool) {
	f := strings.Fields(op)
	switch {
	case op == "qdisc del dev br-lan root":
		if !k.root {
			return "Error: Cannot delete qdisc with handle of zero.", false
		}
		k.root, k.classes = false, nil
	case op == "qdisc del dev br-lan ingress":
		if !k.ingress {
			return "Error: Cannot find specified qdisc on specified device.", false
		}
		k.ingress = false
	case op == "qdisc add dev br-lan root handle 1: htb default 9999":
		if k.root {
			return "Error: Exclusivity flag on, cannot modify.", false
		}
		k.root, k.classes = true, map[string]bool{}
	case op == "qdisc add dev br-lan handle ffff: ingress":
		if k.ingress {
			return "Error: Exclusivity flag on, cannot modify.", false
		}
		k.ingress = true
	case strings.HasPrefix(op, "class add dev br-lan parent 1: classid "):
		if !k.root {
			return "RTNETLINK answers: No such file or directory", false
		}
		k.classes[f[7]] = true
	case strings.HasPrefix(op, "filter add dev br-lan parent 1: "):
		if !k.root || !k.classes[f[len(f)-1]] {
			return "Error: Parent Qdisc doesn't exists.", false
		}
	case strings.HasPrefix(op, "filter add dev br-lan parent ffff: "):
		if !k.ingress {
			return "Error: Parent Qdisc doesn't exists.", false
		}
	default:
		return "unexpected command: " + op, false
	}
	return "", true
}

// apply runs a set the way ApplyClientLimits does and counts what it would
// count as failed: a failed "qdisc del" and a "File exists" are expected.
func (k *bridgeTc) apply(limits []clientLimit) (ops []string, failed []string) {
	ops = clientLimitOps("br-lan", limits)
	for _, op := range ops {
		out, ok := k.run(op)
		if ok || strings.HasPrefix(op, "qdisc del") || strings.Contains(out, "File exists") {
			continue
		}
		failed = append(failed, op+": "+out)
	}
	return ops, failed
}

// Removing the last limit leaves the bridge clean, and the next limit still
// applies: every set brings its own root, so nothing relied on the leftover.
func TestClientLimitOpsRemoveLastThenAddFirst(t *testing.T) {
	deletes := []string{
		"qdisc del dev br-lan root",
		"qdisc del dev br-lan ingress",
	}
	k := &bridgeTc{}

	// A clean bridge with nothing to limit: both deletes fail, as they do on
	// a router that never had a limit, and neither counts.
	ops, failed := k.apply(nil)
	if !slices.Equal(ops, deletes) || len(failed) != 0 {
		t.Fatalf("clean bridge, nothing to limit: ops = %q, failed = %q", ops, failed)
	}

	if _, failed := k.apply([]clientLimit{{IP: "192.168.1.50", Down: 10, Up: 2}}); len(failed) != 0 {
		t.Fatalf("first limit: failed = %q", failed)
	}
	if !k.root || !k.ingress {
		t.Fatalf("first limit: root = %v, ingress = %v, want both in place", k.root, k.ingress)
	}

	ops, failed = k.apply([]clientLimit{})
	if !slices.Equal(ops, deletes) || len(failed) != 0 {
		t.Fatalf("removing the last limit: ops = %q, failed = %q", ops, failed)
	}
	if k.root || k.ingress {
		t.Fatalf("removing the last limit left root = %v, ingress = %v on the bridge", k.root, k.ingress)
	}

	ops, failed = k.apply([]clientLimit{{IP: "192.168.1.20", Down: 5}})
	want := []string{
		"qdisc del dev br-lan root",
		"qdisc del dev br-lan ingress",
		"qdisc add dev br-lan root handle 1: htb default 9999",
		"class add dev br-lan parent 1: classid 1:9999 htb rate 1000mbit ceil 1000mbit",
		"class add dev br-lan parent 1: classid 1:10 htb rate 5mbit ceil 5mbit",
		"filter add dev br-lan parent 1: protocol ip prio 10 u32 match ip dst 192.168.1.20/32 flowid 1:10",
	}
	if !slices.Equal(ops, want) {
		t.Fatalf("first limit after removing the last: ops =\n%s\nwant:\n%s", strings.Join(ops, "\n"), strings.Join(want, "\n"))
	}
	if len(failed) != 0 {
		t.Fatalf("first limit after removing the last: failed = %q", failed)
	}
	if !k.root || !k.classes["1:10"] || k.ingress {
		t.Fatalf("first limit after removing the last: root = %v, classes = %v, ingress = %v", k.root, k.classes, k.ingress)
	}
}

// A device capped only up is something to limit: its policer must not be
// dropped along with the empty set.
func TestClientLimitOpsUpOnly(t *testing.T) {
	ops := clientLimitOps("br-lan", []clientLimit{{IP: "192.168.1.50", Up: 2}})
	joined := strings.Join(ops, "\n")
	for _, w := range []string{
		"qdisc add dev br-lan handle ffff: ingress",
		"filter add dev br-lan parent ffff: protocol ip prio 20 u32 match ip src 192.168.1.50/32 police rate 2mbit burst 131072 drop",
	} {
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

// One row that limits is enough, wherever it sits in the list: the rows
// around it that limit nothing must not make the set look empty.
func TestClientLimitOpsMixedRows(t *testing.T) {
	idle := clientLimit{IP: "192.168.1.60"}
	capped := clientLimit{IP: "192.168.1.50", Down: 10}
	for name, limits := range map[string][]clientLimit{
		"limit first": {capped, idle},
		"limit last":  {idle, capped},
		"limit amid":  {idle, capped, idle},
	} {
		joined := strings.Join(clientLimitOps("br-lan", limits), "\n")
		for _, w := range []string{
			"qdisc add dev br-lan root handle 1: htb default 9999",
			"u32 match ip dst 192.168.1.50/32 flowid 1:10",
		} {
			if !strings.Contains(joined, w) {
				t.Errorf("%s: missing %q in ops:\n%s", name, w, joined)
			}
		}
	}
}
