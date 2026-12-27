package modules

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestIPParsingGuards(t *testing.T) {
	for _, ok := range []string{"192.168.1.1", "10.0.0.255", "203.0.113.4"} {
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
	ops := clientLimitOps("br-lan", 1000, []clientLimit{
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

// With nothing to limit nothing is added. The htb root and its 1000 Mbit
// default class used to come even for an empty set, so removing the last limit
// left a 1 Gbit shaper on the bridge until the next reboot.
func TestClientLimitOpsNothingToLimit(t *testing.T) {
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
		if got := clientLimitOps("br-lan", 1000, c.limits); len(got) != 0 {
			t.Errorf("%s: ops =\n%s\nwant none", c.name, strings.Join(got, "\n"))
		}
	}
}

// The whole command list for one capped device, in order. This is what runs
// on the router, so it is pinned literally.
func TestClientLimitOpsOneLimitLiteral(t *testing.T) {
	got := clientLimitOps("br-lan", 1000, []clientLimit{{MAC: "aa:bb:cc:dd:ee:01", IP: "192.168.1.50", Down: 10, Up: 2}})
	want := []string{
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

// show is what `tc qdisc show` prints for the bridge.
func (k *bridgeTc) show() string {
	s := "qdisc noqueue 0: root refcnt 2 \n"
	if k.root {
		s = "qdisc htb 1: root refcnt 2 r2q 10 default 0x9999 direct_packets_stat 0 direct_qlen 1000\n"
	}
	if k.ingress {
		s += "qdisc ingress ffff: parent ffff:fff1 ---------------- \n"
	}
	return s
}

// fakeBridgeTc puts a tc on PATH that prints show for `qdisc show` and filters
// for `filter show`.
func fakeBridgeTc(t *testing.T, show, filters string) {
	t.Helper()
	dir := t.TempDir()
	for name, text := range map[string]string{"show": show, "filters": filters} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	script := `#!/bin/sh
case "$1 $2" in
"qdisc show") exec /bin/cat '` + dir + `/show' ;;
"filter show") exec /bin/cat '` + dir + `/filters' ;;
esac
exit 1
`
	if err := os.WriteFile(filepath.Join(dir, "tc"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
}

// Every set goes from what the bridge has to the new caps, and removing the
// last one leaves it clean.
func TestPlanClientLimitsOverOurOwn(t *testing.T) {
	k := &bridgeTc{}
	var old []clientLimit
	for _, step := range []struct {
		name          string
		limits        []clientLimit
		root, ingress bool
	}{
		{"clean bridge, nothing to limit", nil, false, false},
		{"both directions", []clientLimit{{IP: "192.168.1.50", Down: 10, Up: 2}}, true, true},
		{"the same again", []clientLimit{{IP: "192.168.1.50", Down: 10, Up: 2}}, true, true},
		{"nothing left", []clientLimit{}, false, false},
		{"download only", []clientLimit{{IP: "192.168.1.20", Down: 5}}, true, false},
		{"upload only takes the root away", []clientLimit{{IP: "192.168.1.20", Up: 5}}, false, true},
		{"two uploads", []clientLimit{{IP: "192.168.1.20", Up: 5}, {IP: "192.168.1.21", Up: 5}}, false, true},
		{"one upload", []clientLimit{{IP: "192.168.1.21", Up: 5}}, false, true},
		{"nothing again", nil, false, false},
	} {
		filters := ""
		for i := range old {
			if old[i].Up > 0 {
				filters += "filter protocol ip pref " + strconv.Itoa(prioClientUp+i) + " u32 chain 0 \n"
			}
		}
		fakeBridgeTc(t, k.show(), filters)
		ops, err := planClientLimits("br-lan", old, step.limits)
		if err != nil {
			t.Fatalf("%s: %v", step.name, err)
		}
		for _, op := range ops {
			if out, ok := k.run(op); !ok {
				t.Fatalf("%s: %q fails: %s", step.name, op, out)
			}
		}
		if k.root != step.root || k.ingress != step.ingress {
			t.Fatalf("%s: root = %v, ingress = %v after %q", step.name, k.root, k.ingress, ops)
		}
		old = step.limits
	}
}

// What somebody else put on the bridge is never removed: caps that need its
// place are refused, the rest go around it.
func TestPlanClientLimitsLeavesOthersAlone(t *testing.T) {
	const (
		factory = "qdisc noqueue 0: root refcnt 2 \n"
		cake    = "qdisc cake 8005: root refcnt 2 bandwidth 100Mbit diffserv3 \n"
		htb     = "qdisc htb 1: root refcnt 2 r2q 10 default 0x10 direct_packets_stat 0 direct_qlen 1000\n"
		ours    = "qdisc htb 1: root refcnt 2 r2q 10 default 0x9999 direct_packets_stat 0 direct_qlen 1000\n"
		ingress = "qdisc ingress ffff: parent ffff:fff1 ---------------- \n"
		clsact  = "qdisc clsact ffff: parent ffff:fff1 \n"
		sqm     = "filter protocol all pref 10 u32 chain 0 \n"
		up      = "filter protocol ip pref 20 u32 chain 0 \n"
	)
	down1 := []clientLimit{{IP: "192.168.1.50", Down: 10}}
	up1 := []clientLimit{{IP: "192.168.1.50", Up: 2}}
	addRoot := "qdisc add dev br-lan root handle 1: htb default 9999"
	addIngress := "qdisc add dev br-lan handle ffff: ingress"
	for _, tc := range []struct {
		name          string
		show, filters string
		old, limits   []clientLimit
		wantErr       string
		dels          []string
		first         string // first command after the deletes
	}{
		{"cake root, download cap", cake, "", nil, down1, "cake 8005:", nil, ""},
		{"htb of somebody else, download cap", htb, "", nil, down1, "htb 1:", nil, ""},
		{"cake root, upload cap", cake, "", nil, up1, "", nil, addIngress},
		{"cake root, last cap removed", cake, "", down1, nil, "", nil, ""},
		{"fq_codel of the kernel, download cap", "qdisc fq_codel 0: root refcnt 2 limit 10240p \n", "", nil, down1, "", nil, addRoot},
		{"foreign ingress filter, upload cap", factory + ingress, sqm, nil, up1, "ingress filters", nil, ""},
		{"foreign ingress filter next to ours, upload cap", factory + ingress, sqm + up, up1, up1, "ingress filters", nil, ""},
		{"foreign ingress filter, download cap", factory + ingress, sqm, nil, down1, "", nil, addRoot},
		{"foreign ingress filter next to ours, cap removed", factory + ingress, sqm + up, up1, nil, "",
			[]string{"filter del dev br-lan parent ffff: prio 20"}, ""},
		{"a filter with our priority and no cap of ours", factory + ingress, up, nil, up1, "ingress filters", nil, ""},
		{"clsact, upload cap", factory + clsact, "", nil, up1, "ingress filters", nil, ""},
		{"clsact, download cap", factory + clsact, "", nil, down1, "", nil, addRoot},
		{"one of our two filters is gone already", factory + ingress, sqm + up, append(up1, up1...), nil, "",
			[]string{"filter del dev br-lan parent ffff: prio 20"}, ""},
		{"empty ingress", factory + ingress, "", nil, up1, "", []string{"qdisc del dev br-lan ingress"}, addIngress},
		{"ours", ours + ingress, up, append(down1, up1...), down1, "",
			[]string{"qdisc del dev br-lan root", "qdisc del dev br-lan ingress"}, addRoot},
		{"no root to read", "", "", nil, down1, "cannot read", nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fakeBridgeTc(t, tc.show, tc.filters)
			ops, err := planClientLimits("br-lan", tc.old, tc.limits)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) || len(ops) != 0 {
					t.Fatalf("ops = %q, err = %v, want an error with %q", ops, err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			n := len(tc.dels)
			if len(ops) < n || !slices.Equal(ops[:n], tc.dels) {
				t.Fatalf("ops = %q, want them to start with %q", ops, tc.dels)
			}
			if rest := ops[n:]; (tc.first == "" && len(rest) != 0) || (tc.first != "" && (len(rest) == 0 || rest[0] != tc.first)) {
				t.Fatalf("after the deletes: %q, want %q first", rest, tc.first)
			}
		})
	}
}

// tc cannot read the bridge: a cap is refused, removing the last one is not.
func TestPlanClientLimitsUnreadableBridge(t *testing.T) {
	fakeTcShow(t, "", true)
	if _, err := planClientLimits("lan3", nil, []clientLimit{{IP: "192.168.1.50", Up: 2}}); err == nil {
		t.Fatal("a cap on a bridge tc cannot read must fail")
	}
	if ops, err := planClientLimits("lan3", nil, nil); err != nil || len(ops) != 0 {
		t.Fatalf("ops = %q, err = %v, want nothing to do", ops, err)
	}
}

// A refused cap is not stored, and the ones already there stay.
func TestApplyClientLimitsRefusedKeepsTheStoredOnes(t *testing.T) {
	e := newSuspendEnv(t)
	before := e.saved()
	mustWrite(t, filepath.Join(e.dir, "tc.br-lan"), "qdisc cake 8005: root refcnt 2 bandwidth 100Mbit\n")
	_, _, err := ApplyClientLimits([]clientLimit{{IP: "192.168.1.77", Down: 3}})
	if err == nil || !strings.Contains(err.Error(), "cake 8005:") {
		t.Fatalf("err = %v, want the queue in the way", err)
	}
	if after := e.saved(); after != before {
		t.Fatalf("stored caps changed:\n%s\nto\n%s", before, after)
	}
	for _, l := range ProbeClientLimits().Limits {
		if l.Down > 0 && l.Active {
			t.Errorf("%s reads as active with somebody else's queue on the bridge", l.IP)
		}
	}
}

// A device capped only up is something to limit: its policer must not be
// dropped along with the empty set.
func TestClientLimitOpsUpOnly(t *testing.T) {
	ops := clientLimitOps("br-lan", 1000, []clientLimit{{IP: "192.168.1.50", Up: 2}})
	joined := strings.Join(ops, "\n")
	if strings.Contains(joined, "root") {
		t.Fatalf("up-only limits must not touch the root:\n%s", joined)
	}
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
	ops := clientLimitOps("br-lan", 1000, []clientLimit{{IP: "192.168.1.50", Down: 10}})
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
		joined := strings.Join(clientLimitOps("br-lan", 1000, limits), "\n")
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

// The upload filters on the bridge are told from foreign ones by the stored
// caps, so they are read before the new ones are written.
func TestApplyClientLimitsReplacesTheStoredUploads(t *testing.T) {
	e := newSuspendEnv(t)
	e.clearLogs()
	if _, _, err := ApplyClientLimits([]clientLimit{{IP: "192.168.1.77", Up: 3}}); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(e.changes(), "\n"); !strings.Contains(got, "qdisc del dev br-lan ingress") {
		t.Fatalf("the old upload caps were not removed:\n%s", got)
	}
}

// A cap reads as active only with its own filters on the bridge: the queue can
// be in place while the filter of one device failed.
func TestProbeClientLimitsActive(t *testing.T) {
	root, ingress, _ := strings.Cut(tcBridgeOurs, "\n")
	const (
		downs = "filter protocol ip pref 10 u32 chain 0 \nfilter protocol ip pref 11 u32 chain 0 \n"
		ups   = "filter protocol ip pref 20 u32 chain 0 \nfilter protocol ip pref 21 u32 chain 0 \n"
	)
	for _, tc := range []struct {
		name, show, filters string
		want                []bool // no address, both, down, up
	}{
		{"both", tcBridgeOurs, downs + ups, []bool{false, true, true, true}},
		{"root only", root + "\n", downs, []bool{false, false, true, false}},
		{"ingress only", qdiscNoqueue + ingress, ups, []bool{false, false, false, true}},
		{"nothing", qdiscNoqueue, "", []bool{false, false, false, false}},
		{"queues without a filter", tcBridgeOurs, "", []bool{false, false, false, false}},
		{"no upload filter", tcBridgeOurs, downs, []bool{false, false, true, false}},
		{"second download filter missing", tcBridgeOurs, "filter protocol ip pref 10 u32 chain 0 \n" + ups, []bool{false, true, false, true}},
		{"second upload filter missing", tcBridgeOurs, downs + "filter protocol ip pref 20 u32 chain 0 \n", []bool{false, true, true, false}},
	} {
		e := newSuspendEnv(t)
		writeToolFile(t, e.conf, "client-limits.json", `[{"mac":"aa:bb:cc:dd:ee:01","ip":"","down":10,"up":5},{"ip":"192.168.1.50","down":10,"up":5},{"ip":"192.168.1.51","down":10},{"ip":"192.168.1.52","up":5}]`)
		for _, dev := range []string{"br-lan", LANBridge()} {
			writeToolFile(t, e.dir, "tc."+dev, tc.show)
			writeToolFile(t, e.dir, "filters."+dev, tc.filters)
		}
		var got []bool
		for _, l := range ProbeClientLimits().Limits {
			got = append(got, l.Active)
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s: active = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// Everything without a download cap goes through the default class, so its
// rate follows the LAN ports and never drops below the 1000 Mbit it had.
func TestPlanClientLimitsDefaultClassRate(t *testing.T) {
	for _, tc := range []struct {
		name  string
		ports map[string]string // speed as sysfs prints it, "" when it cannot be read
		want  string
	}{
		{"fastest port", map[string]string{"lan1": "1000\n", "lan2": "2500\n", "lan3": "-1\n", "phy0-ap0": ""}, "2500mbit"},
		{"ten gigabit port", map[string]string{"lan1": "10000\n", "lan2": "100\n"}, "10000mbit"},
		{"only a slow device is plugged in", map[string]string{"lan1": "100\n", "lan2": "-1\n", "phy0-ap0": ""}, "1000mbit"},
		{"every port down", map[string]string{"lan1": "-1\n", "phy0-ap0": ""}, "10000mbit"},
		{"no ports to read", nil, "10000mbit"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			setForTest(t, &sysClassNet, root)
			for port, speed := range tc.ports {
				for _, dir := range []string{filepath.Join(root, "br-lan", "brif", port), filepath.Join(root, port)} {
					if err := os.MkdirAll(dir, 0o755); err != nil {
						t.Fatal(err)
					}
				}
				if speed != "" {
					mustWrite(t, filepath.Join(root, port, "speed"), speed)
				}
			}
			fakeBridgeTc(t, qdiscNoqueue, "")
			ops, err := planClientLimits("br-lan", nil, []clientLimit{{IP: "192.168.1.50", Down: 10}})
			if err != nil {
				t.Fatal(err)
			}
			want := "class add dev br-lan parent 1: classid 1:9999 htb rate " + tc.want + " ceil " + tc.want
			if len(ops) < 2 || ops[1] != want {
				t.Fatalf("ops =\n%s\nwant the default class as\n%s", strings.Join(ops, "\n"), want)
			}
			ops, err = planClientLimits("br-lan", nil, []clientLimit{{IP: "192.168.1.50", Up: 2}})
			if err != nil || strings.Contains(strings.Join(ops, "\n"), "htb") {
				t.Fatalf("upload only: ops = %q, err = %v, want no htb", ops, err)
			}
		})
	}
}

// While restrictions are suspended a cap is stored and tc is left alone.
func TestApplyClientLimitsSuspendedOnlyStores(t *testing.T) {
	e := newSuspendEnv(t)
	SuspendRestrictions()
	e.clearLogs()
	probe, failed, err := ApplyClientLimits([]clientLimit{{IP: "192.168.1.77", Down: 3}})
	if err != nil || failed {
		t.Fatalf("failed = %v, err = %v", failed, err)
	}
	if got := e.changes(); len(got) != 0 {
		t.Fatalf("tc was changed while suspended: %q", got)
	}
	if len(probe.Limits) != 1 || probe.Limits[0].Active {
		t.Fatalf("limits = %+v, want the new one stored and not active", probe.Limits)
	}
}
