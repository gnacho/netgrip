package modules

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gnacho/netgrip/internal/executor"
)

// fwdTestZones is the part of `uci show firewall` every case shares: a LAN
// zone and the zone the uplink is in.
const fwdTestZones = "firewall.@defaults[0]=defaults\n" +
	"firewall.@zone[0]=zone\n" +
	"firewall.@zone[0].name='lan'\n" +
	"firewall.@zone[0].network='lan'\n" +
	"firewall.@zone[1]=zone\n" +
	"firewall.@zone[1].name='wan'\n" +
	"firewall.@zone[1].network='wan' 'wan6'\n"

// fwdTestRedirect renders one redirect the way `uci show firewall` prints it.
// An empty proto leaves the option out, as a rule written by hand can. extra
// are further "option='value'" lines.
func fwdTestRedirect(section, srcDport, destIP, destPort, proto string, extra ...string) string {
	base := "firewall." + section
	lines := []string{
		base + "=redirect",
		base + ".name='netgrip-fwd-" + srcDport + "'",
		base + ".src='wan'",
		base + ".src_dport='" + srcDport + "'",
		base + ".dest='lan'",
		base + ".dest_ip='" + destIP + "'",
		base + ".dest_port='" + destPort + "'",
	}
	if proto != "" {
		lines = append(lines, base+".proto='"+proto+"'")
	}
	for _, e := range extra {
		lines = append(lines, base+"."+e)
	}
	return strings.Join(lines, "\n") + "\n"
}

// fakeFwdRouter stands in for the gateway the forwards are written on: uci
// reads answer from the given redirects, the firewall counts as enabled, and
// the uci on PATH (the one the executor forks to snapshot and to write)
// records its arguments and fails. Failing keeps a write that should have
// been refused from going past the snapshot, so no test reaches the firewall
// init script. It returns the recorded calls, " | " separated.
func fakeFwdRouter(t *testing.T, redirects ...string) func() string {
	t.Helper()
	show := fwdTestZones + strings.Join(redirects, "")
	values := map[string]string{"network.wan": "interface", "network.lan.ipaddr": "192.168.1.1"}
	for _, line := range strings.Split(show, "\n") {
		if key, value, ok := strings.Cut(line, "="); ok {
			values[key] = strings.ReplaceAll(strings.Trim(value, "'"), "' '", " ")
		}
	}
	SetUciExecForTest(t, func(args ...string) ([]byte, error) {
		switch {
		case len(args) == 2 && args[0] == "show" && args[1] == "firewall":
			return []byte(show), nil
		case len(args) == 3 && args[0] == "-q" && args[1] == "get":
			if v, ok := values[args[2]]; ok {
				return []byte(v + "\n"), nil
			}
		}
		return nil, errors.New("uci: Entry not found")
	})

	old := firewallEnabled
	firewallEnabled = func() bool { return true }
	InvalidateKey("ucishow|firewall")
	t.Cleanup(func() {
		firewallEnabled = old
		InvalidateKey("ucishow|firewall")
	})

	dir := t.TempDir()
	log := filepath.Join(dir, "uci.log")
	script := "#!/bin/sh\necho \"$*\" >> " + log + "\nexit 1\n"
	if err := os.WriteFile(filepath.Join(dir, "uci"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return func() string {
		b, _ := os.ReadFile(log)
		return strings.Join(strings.Split(strings.TrimSpace(string(b)), "\n"), " | ")
	}
}

// checkFwdWrite reads the outcome of an add or an edit on the fake router.
// wantErr empty means the write is let through, which shows as the snapshot
// being taken; otherwise it has to be refused with that text before anything
// runs, and the caller must not be told of a rollback that never happened.
func checkFwdWrite(t *testing.T, wantErr string, before []FwdRule, probe *FwdProbe, rolledBack bool, err error, calls string) {
	t.Helper()
	if wantErr == "" {
		if calls != "export firewall" {
			t.Fatalf("a write that collides with nothing must go on to the snapshot, uci ran %q (err: %v)", calls, err)
		}
		return
	}
	if calls != "" {
		t.Errorf("the write was not refused: uci ran %q on top of %+v", calls, before)
	}
	if err == nil || !strings.Contains(err.Error(), wantErr) {
		t.Fatalf("error = %v, want one containing %q", err, wantErr)
	}
	if rolledBack {
		t.Error("a refused write reports a rollback: nothing was written, so nothing was restored")
	}
	if probe == nil || !reflect.DeepEqual(probe.Rules, before) {
		t.Errorf("the answer must still list the rules that were there: got %+v, want %+v", probe, before)
	}
}

const (
	fwdSecA = "netgrip_fwd_8080_192_168_1_10"
	fwdSecB = "netgrip_fwd_9090_192_168_1_20"

	fwdErrDuplicate = "a rule for external port 8080 already exists"
	fwdErrMerge     = "edit that rule and choose TCP+UDP"
	fwdErrTaken     = fwdSecA + " is already in use"
	fwdErrHidden    = fwdSecA + " already exists"
)

// The section of a forward is named after its port and destination, not its
// protocol. Adding the other protocol for the same port and host used to be
// written over the section of the rule already there: the first forward was
// gone and the answer was "applied".
func TestAddFwdRuleDoesNotWriteOverAnotherRule(t *testing.T) {
	tcpToHost := fwdTestRedirect(fwdSecA, "8080", "192.168.1.10", "80", "tcp")
	for _, tc := range []struct {
		name     string
		existing []string
		port     string
		ip       string
		destPort string
		proto    string
		wantErr  string
	}{
		// Refused now, written over the existing rule before.
		{"udp next to tcp on the same port and host", []string{tcpToHost},
			"8080", "192.168.1.10", "80", "udp", fwdErrMerge},
		{"tcp next to udp on the same port and host", []string{fwdTestRedirect(fwdSecA, "8080", "192.168.1.10", "80", "udp")},
			"8080", "192.168.1.10", "80", "tcp", fwdErrMerge},
		{"tcp+udp over the tcp rule of the same host", []string{tcpToHost},
			"8080", "192.168.1.10", "8081", "tcpudp", fwdErrMerge},
		{"udp over a rule of that name with no protocol option", []string{fwdTestRedirect(fwdSecA, "8080", "192.168.1.10", "80", "")},
			"8080", "192.168.1.10", "80", "udp", fwdErrDuplicate},
		{"a section of that name edited by hand to another port", []string{fwdTestRedirect(fwdSecA, "9090", "192.168.1.20", "90", "tcp")},
			"8080", "192.168.1.10", "80", "tcp", fwdErrTaken},
		{"a section of that name that is disabled", []string{fwdTestRedirect(fwdSecA, "8080", "192.168.1.10", "80", "tcp", "enabled='0'")},
			"8080", "192.168.1.10", "80", "udp", fwdErrHidden},
		// Refused now, accepted before: two rules taking the same TCP port.
		{"tcp+udp next to tcp on another host", []string{tcpToHost},
			"8080", "192.168.1.20", "80", "tcpudp", fwdErrDuplicate},
		{"tcp+udp spelled with a space next to tcp on another host", []string{tcpToHost},
			"8080", "192.168.1.20", "80", "tcp udp", fwdErrDuplicate},

		// Refused before and now, with the same message.
		{"the same rule twice", []string{tcpToHost},
			"8080", "192.168.1.10", "80", "tcp", fwdErrDuplicate},
		{"tcp when tcp+udp already goes to that host", []string{fwdTestRedirect(fwdSecA, "8080", "192.168.1.10", "80", "tcp udp")},
			"8080", "192.168.1.10", "80", "tcp", fwdErrDuplicate},
		{"udp when tcp+udp goes to another host", []string{fwdTestRedirect(fwdSecA, "8080", "192.168.1.10", "80", "tcp udp")},
			"8080", "192.168.1.20", "80", "udp", fwdErrDuplicate},
		{"the same port and protocol to another host", []string{tcpToHost},
			"8080", "192.168.1.20", "80", "tcp", fwdErrDuplicate},
		{"tcp to another host next to a rule with no protocol option", []string{fwdTestRedirect(fwdSecA, "8080", "192.168.1.10", "80", "")},
			"8080", "192.168.1.20", "80", "tcp", fwdErrDuplicate},
		{"udp to another host next to a rule with no protocol option", []string{fwdTestRedirect(fwdSecA, "8080", "192.168.1.10", "80", "")},
			"8080", "192.168.1.20", "80", "udp", fwdErrDuplicate},
		{"udp to another host next to a hand-named rule with no protocol option", []string{fwdTestRedirect("mi_regla", "8080", "192.168.1.10", "80", "")},
			"8080", "192.168.1.20", "80", "udp", fwdErrDuplicate},
		{"tcp to the same host next to a rule with no protocol option", []string{fwdTestRedirect(fwdSecA, "8080", "192.168.1.10", "80", "")},
			"8080", "192.168.1.10", "80", "tcp", fwdErrDuplicate},

		// Let through before and now: nothing is written over.
		{"no rules yet", nil,
			"8080", "192.168.1.10", "80", "tcp", ""},
		{"the other protocol to another host", []string{tcpToHost},
			"8080", "192.168.1.20", "80", "udp", ""},
		{"another port to the same host", []string{tcpToHost},
			"8443", "192.168.1.10", "443", "tcp", ""},
		{"the other protocol next to an anonymous rule for that host", []string{fwdTestRedirect("@redirect[0]", "8080", "192.168.1.10", "80", "tcp")},
			"8080", "192.168.1.10", "80", "udp", ""},
		{"the other protocol next to a rule named by hand for that host", []string{fwdTestRedirect("mi_regla", "8080", "192.168.1.10", "80", "tcp")},
			"8080", "192.168.1.10", "80", "udp", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := fakeFwdRouter(t, tc.existing...)
			before := ProbeFwd().Rules
			probe, rolledBack, err := AddFwdRule(tc.port, tc.ip, tc.destPort, tc.proto)
			checkFwdWrite(t, tc.wantErr, before, probe, rolledBack, err, calls())
		})
	}
}

// An edit that changes the port or the destination of one of NetGrip's rules
// moves it to the section named after the new pair. When another rule lived
// there, the edit deleted its own section and wrote over that one.
func TestUpdateFwdRuleDoesNotLandOnAnotherRule(t *testing.T) {
	tcpToHost := fwdTestRedirect(fwdSecA, "8080", "192.168.1.10", "80", "tcp")
	udpElsewhere := fwdTestRedirect(fwdSecB, "9090", "192.168.1.20", "90", "udp")
	for _, tc := range []struct {
		name     string
		existing []string
		section  string
		port     string
		ip       string
		destPort string
		proto    string
		wantErr  string
	}{
		// Refused now, written over the other rule before.
		{"onto the port and host of a rule with the other protocol", []string{tcpToHost, udpElsewhere},
			fwdSecB, "8080", "192.168.1.10", "80", "udp", fwdErrMerge},
		{"onto a section edited by hand to another port", []string{fwdTestRedirect(fwdSecA, "7070", "192.168.1.30", "70", "tcp"), udpElsewhere},
			fwdSecB, "8080", "192.168.1.10", "80", "udp", fwdErrTaken},
		{"onto a section that is disabled", []string{fwdTestRedirect(fwdSecA, "8080", "192.168.1.10", "80", "tcp", "enabled='0'"), udpElsewhere},
			fwdSecB, "8080", "192.168.1.10", "80", "udp", fwdErrHidden},
		// Refused now, accepted before: "tcpudp" was caught, "tcp udp" was not.
		{"tcp+udp spelled with a space onto the port of a tcp rule", []string{tcpToHost, udpElsewhere},
			fwdSecB, "8080", "192.168.1.20", "90", "tcp udp", fwdErrDuplicate},

		// Refused before and now, with the same message.
		{"onto the port and protocol of another rule", []string{tcpToHost, udpElsewhere},
			fwdSecB, "8080", "192.168.1.20", "90", "tcp", fwdErrDuplicate},
		{"tcp+udp onto the port of a tcp rule", []string{tcpToHost, udpElsewhere},
			fwdSecB, "8080", "192.168.1.20", "90", "tcpudp", fwdErrDuplicate},
		{"onto the port of a rule with no protocol option", []string{fwdTestRedirect(fwdSecA, "8080", "192.168.1.10", "80", ""), udpElsewhere},
			fwdSecB, "8080", "192.168.1.20", "90", "udp", fwdErrDuplicate},
		{"onto the port and host of a rule with no protocol option", []string{fwdTestRedirect(fwdSecA, "8080", "192.168.1.10", "80", ""), udpElsewhere},
			fwdSecB, "8080", "192.168.1.10", "80", "udp", fwdErrDuplicate},

		// Let through before and now.
		{"a rule with no protocol option edited in place", []string{fwdTestRedirect(fwdSecA, "8080", "192.168.1.10", "80", "")},
			fwdSecA, "8080", "192.168.1.10", "80", "tcp", ""},
		{"the rule itself to tcp+udp, which is what the refusal asks for", []string{tcpToHost},
			fwdSecA, "8080", "192.168.1.10", "80", "tcpudp", ""},
		{"a rule edited in place", []string{tcpToHost, udpElsewhere},
			fwdSecB, "9090", "192.168.1.20", "9091", "udp", ""},
		{"to a port and host nobody has", []string{tcpToHost, udpElsewhere},
			fwdSecB, "7070", "192.168.1.30", "70", "udp", ""},
		{"a rule named by hand keeps its section next to the other protocol", []string{tcpToHost, fwdTestRedirect("mi_regla", "9090", "192.168.1.20", "90", "udp")},
			"mi_regla", "8080", "192.168.1.10", "80", "udp", ""},
		{"an anonymous rule keeps its section next to the other protocol", []string{tcpToHost, fwdTestRedirect("@redirect[1]", "9090", "192.168.1.20", "90", "udp")},
			"@redirect[1]", "8080", "192.168.1.10", "80", "udp", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := fakeFwdRouter(t, tc.existing...)
			before := ProbeFwd().Rules
			probe, rolledBack, err := UpdateFwdRule(tc.section, "", tc.port, tc.ip, tc.destPort, tc.proto)
			checkFwdWrite(t, tc.wantErr, before, probe, rolledBack, err, calls())
		})
	}
}

// Every pair of protocols, towards the host that already has the port and
// towards another one, for an add and for an edit that moves a second rule
// there. Towards the same host the section is the one in use, so nothing new
// is ever let through; towards another host only tcp next to udp is.
func TestFwdConflict(t *testing.T) {
	const sameHost, otherHost = "192.168.1.10", "192.168.1.20"
	const merge, duplicate = fwdErrMerge, fwdErrDuplicate
	for _, tc := range []struct {
		existing string
		proto    string
		destIP   string
		want     string
	}{
		{"tcp", "tcp", sameHost, duplicate},
		{"tcp", "udp", sameHost, merge},
		{"tcp", "tcpudp", sameHost, merge},
		{"tcp", "tcp", otherHost, duplicate},
		{"tcp", "udp", otherHost, ""},
		{"tcp", "tcpudp", otherHost, duplicate},
		{"udp", "tcp", sameHost, merge},
		{"udp", "udp", sameHost, duplicate},
		{"udp", "tcpudp", sameHost, merge},
		{"udp", "tcp", otherHost, ""},
		{"udp", "udp", otherHost, duplicate},
		{"udp", "tcpudp", otherHost, duplicate},
		{"tcp udp", "tcp", sameHost, duplicate},
		{"tcp udp", "udp", sameHost, duplicate},
		{"tcp udp", "tcpudp", sameHost, duplicate},
		{"tcp udp", "tcp", otherHost, duplicate},
		{"tcp udp", "udp", otherHost, duplicate},
		{"tcp udp", "tcpudp", otherHost, duplicate},
		// No protocol option means TCP and UDP, as firewall4 reads it (#1855).
		{"", "tcp", sameHost, duplicate},
		{"", "udp", sameHost, duplicate},
		{"", "tcpudp", sameHost, duplicate},
		{"", "tcp", otherHost, duplicate},
		{"", "udp", otherHost, duplicate},
		{"", "tcpudp", otherHost, duplicate},
		{"tcp", "", sameHost, merge},
		{"tcp", "", otherHost, duplicate},
		{"udp", "", sameHost, merge},
		{"udp", "", otherHost, duplicate},
		{"tcp udp", "", sameHost, duplicate},
		{"tcp udp", "", otherHost, duplicate},
	} {
		inPlace := FwdRule{Section: fwdSecA, SrcDport: "8080", DestIP: sameHost, DestPort: "80", Proto: tc.existing, Kind: "forward", Managed: true}
		moving := FwdRule{Section: fwdSecB, SrcDport: "9090", DestIP: otherHost, DestPort: "90", Proto: "udp", Kind: "forward", Managed: true}
		target := fwdSection("8080", tc.destIP)
		for _, write := range []struct {
			kind    string
			rules   []FwdRule
			editing string
		}{
			{"add", []FwdRule{inPlace}, ""},
			{"edit", []FwdRule{inPlace, moving}, moving.Section},
		} {
			err := fwdConflict(write.rules, write.editing, target, "8080", tc.destIP, tc.proto)
			switch {
			case tc.want == "" && err != nil:
				t.Errorf("%s of %s to %s next to %s on %s: refused with %q, want it let through",
					write.kind, tc.proto, tc.destIP, tc.existing, sameHost, err)
			case tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)):
				t.Errorf("%s of %s to %s next to %s on %s: error = %v, want one containing %q",
					write.kind, tc.proto, tc.destIP, tc.existing, sameHost, err, tc.want)
			}
		}
		// The rule being edited never conflicts with itself, whatever the
		// protocol it had and the one it gets.
		if err := fwdConflict([]FwdRule{inPlace}, fwdSecA, fwdSecA, "8080", sameHost, tc.proto); err != nil {
			t.Errorf("edit of the %s rule itself to %s: refused with %q", tc.existing, tc.proto, err)
		}
	}
}

// What a new forward writes is part of what is deployed: the section name,
// the option order and the reload are the same batch as before the collision
// check existed.
func TestFwdAddOpsAreTheBatchANewForwardAlwaysWrote(t *testing.T) {
	fakeFwdRouter(t)

	want := []executor.Op{
		{Kind: "uci_set", Args: []string{"firewall.netgrip_fwd_8080_192_168_1_10", "redirect"}},
		{Kind: "uci_set", Args: []string{"firewall.netgrip_fwd_8080_192_168_1_10.name", "netgrip-fwd-8080"}},
		{Kind: "uci_set", Args: []string{"firewall.netgrip_fwd_8080_192_168_1_10.src", "wan"}},
		{Kind: "uci_set", Args: []string{"firewall.netgrip_fwd_8080_192_168_1_10.src_dport", "8080"}},
		{Kind: "uci_set", Args: []string{"firewall.netgrip_fwd_8080_192_168_1_10.dest", "lan"}},
		{Kind: "uci_set", Args: []string{"firewall.netgrip_fwd_8080_192_168_1_10.dest_ip", "192.168.1.10"}},
		{Kind: "uci_set", Args: []string{"firewall.netgrip_fwd_8080_192_168_1_10.dest_port", "80"}},
		{Kind: "uci_set", Args: []string{"firewall.netgrip_fwd_8080_192_168_1_10.proto", "tcp"}},
		{Kind: "uci_commit", Args: []string{"firewall"}},
		{Kind: "initd", Args: []string{"firewall", "reload"}},
	}
	got := fwdAddOps(fwdSection("8080", "192.168.1.10"), "8080", "192.168.1.10", "80", "tcp")
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("the batch of a new forward changed:\ngot:\n%s\nwant:\n%s", opsString(got), opsString(want))
	}

	both := fwdAddOps(fwdSection("8080", "192.168.1.10"), "8080", "192.168.1.10", "80", "tcpudp")
	want[7] = executor.Op{Kind: "uci_set", Args: []string{"firewall.netgrip_fwd_8080_192_168_1_10.proto", "tcp udp"}}
	if !reflect.DeepEqual(both, want) {
		t.Fatalf("tcp+udp is written as \"tcp udp\":\ngot:\n%s\nwant:\n%s", opsString(both), opsString(want))
	}
}

// The checks before a write leave the firewall config cached for two seconds,
// and the check after it has to see the new one (#1675).
func TestFreshFwdSeesAWriteRightAfterARead(t *testing.T) {
	fakeFwdRouter(t)
	if n := len(ProbeFwd().Rules); n != 0 {
		t.Fatalf("%d rules before the write", n)
	}
	written := uciExec
	SetUciExecForTest(t, func(args ...string) ([]byte, error) {
		rule := fwdTestRedirect(fwdSecA, "8080", "192.168.1.10", "80", "tcp")
		if args[0] == "show" {
			return []byte(fwdTestZones + rule), nil
		}
		for _, line := range strings.Split(rule, "\n") {
			if key, value, ok := strings.Cut(line, "="); ok && key == args[len(args)-1] {
				return []byte(strings.Trim(value, "'") + "\n"), nil
			}
		}
		return written(args...)
	})
	if rules := freshFwd().Rules; len(rules) != 1 || rules[0].Section != fwdSecA {
		t.Errorf("rules after the write: %+v", rules)
	}
}

func TestFwRuleDeleteSections(t *testing.T) {
	var rules []FWRule
	for _, s := range []string{"netgrip_block_aa", "netgrip_block_aa_fwd", "netgrip_block_bb", "netgrip_parental_aa", "netgrip_parental_aa_fwd", "mine", "mine_fwd"} {
		rules = append(rules, FWRule{Section: s})
	}
	for section, want := range map[string][]string{
		"netgrip_block_aa":        {"netgrip_block_aa", "netgrip_block_aa_fwd"},
		"netgrip_block_aa_fwd":    {"netgrip_block_aa", "netgrip_block_aa_fwd"},
		"netgrip_block_bb":        {"netgrip_block_bb"},
		"netgrip_parental_aa_fwd": {"netgrip_parental_aa", "netgrip_parental_aa_fwd"},
		"mine":                    {"mine"},
		"mine_fwd":                {"mine_fwd"},
	} {
		if got := fwRuleDeleteSections(rules, section); !reflect.DeepEqual(got, want) {
			t.Errorf("%s removes %v, want %v", section, got, want)
		}
	}
}

// Without the router's clock, what depends on a time window is not decided on
// the process clock, which runs in UTC.
func TestParentalActiveNowWithoutAClock(t *testing.T) {
	dir := t.TempDir()
	clock := &testClock{now: time.Date(2027, 8, 2, 22, 0, 0, 0, time.UTC)}
	SetClientsSeamsForTest(t, ClientsSeams{RouterClock: clock.read, ParentalPath: filepath.Join(dir, "parental.json")})
	days := []int{0, 1, 2, 3, 4, 5, 6}
	if err := saveParentalRules(map[string]ParentalRule{
		"aa:bb:cc:dd:ee:01": {MAC: "aa:bb:cc:dd:ee:01", Enabled: true, Days: days, Start: "21:00", End: "23:00"},
		"aa:bb:cc:dd:ee:02": {MAC: "aa:bb:cc:dd:ee:02", Paused: true, Days: days, Start: "21:00", End: "23:00"},
	}); err != nil {
		t.Fatal(err)
	}
	for _, ok := range []bool{true, false} {
		clock.ok = ok
		active, _ := parentalActiveNow()
		if active["aa:bb:cc:dd:ee:01"] != ok || !active["aa:bb:cc:dd:ee:02"] {
			t.Errorf("clock ok=%v: active %v", ok, active)
		}
	}
}
