package modules

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/gnacho/netgrip/internal/executor"
)

// fw4RuleChain mirrors how fw4 picks the base chain of a filter rule from its
// zone options (fw4.uc, parse_rule): without src and dest the rule belongs to
// the router's own output chain; a source with a destination is forwarded
// traffic; a source alone is traffic for the router itself.
func fw4RuleChain(opts map[string]string) string {
	src, hasSrc := opts["src"]
	dest, hasDest := opts["dest"]
	switch {
	case hasSrc && hasDest:
		if src == "*" {
			return "forward"
		}
		return "forward_" + src
	case hasSrc:
		if src == "*" {
			return "input"
		}
		return "input_" + src
	case hasDest && dest != "*":
		return "output_" + dest
	}
	return "output"
}

// applyRuleOps replays the uci_set/uci_delete ops of one batch over the
// options a section already has, and fails on any op aimed at another
// section: a batch for one rule never rewrites a different one.
func applyRuleOps(t *testing.T, section string, have map[string]string, ops []executor.Op) map[string]string {
	t.Helper()
	got := map[string]string{}
	for k, v := range have {
		got[k] = v
	}
	base := "firewall." + section
	for _, op := range ops {
		if op.Kind != "uci_set" && op.Kind != "uci_delete" {
			continue
		}
		key := op.Args[0]
		if key == base {
			continue
		}
		if !strings.HasPrefix(key, base+".") {
			t.Fatalf("op outside %s: %+v", base, op)
		}
		opt := strings.TrimPrefix(key, base+".")
		if op.Kind == "uci_delete" {
			delete(got, opt)
			continue
		}
		got[opt] = op.Args[1]
	}
	return got
}

// A rule created in the panel has to land in fw4's forward chain, which is
// the one that sees the traffic of the devices on the network (#1698).
func TestTrafficRuleOpsMatchesForwardedTraffic(t *testing.T) {
	cases := []FirewallRuleAdd{
		{Name: "Block TV", SrcIP: "192.168.1.50", Target: "DROP"},
		{Name: "No HTTPS", Proto: "tcp", DestPort: "443", Target: "REJECT"},
		{Name: "Allow NAS", SrcIP: "192.168.1.0/24", DestIP: "192.168.2.9", Target: "ACCEPT"},
		{Name: "Night", SrcIP: "192.168.1.51", Target: "DROP", StartTime: "22:00", StopTime: "07:00", Weekdays: "Mon Tue"},
	}
	for _, rule := range cases {
		opts := applyRuleOps(t, "netgrip_fw_7", nil, trafficRuleOps("netgrip_fw_7", rule))
		if chain := fw4RuleChain(opts); chain != "forward" {
			t.Errorf("%s: fw4 files the rule under chain %q, want forward (src=%q dest=%q)",
				rule.Name, chain, opts["src"], opts["dest"])
		}
	}
}

// Rules saved by earlier versions next to one written with zones, one whose
// zones were changed elsewhere, and a rule created outside the panel.
const fwZonesFixture = `firewall.netgrip_fw_1=rule
firewall.netgrip_fw_1.name='Block TV'
firewall.netgrip_fw_1.src_ip='192.168.1.51'
firewall.netgrip_fw_1.target='DROP'
firewall.netgrip_fw_2=rule
firewall.netgrip_fw_2.name='Block printer'
firewall.netgrip_fw_2.src='*'
firewall.netgrip_fw_2.dest='*'
firewall.netgrip_fw_2.src_ip='192.168.1.60'
firewall.netgrip_fw_2.target='DROP'
firewall.netgrip_fw_3=rule
firewall.netgrip_fw_3.name='Guests to NAS'
firewall.netgrip_fw_3.src='guest'
firewall.netgrip_fw_3.dest='lan'
firewall.netgrip_fw_3.dest_ip='192.168.1.9'
firewall.netgrip_fw_3.target='ACCEPT'
firewall.netgrip_fw_4=rule
firewall.netgrip_fw_4.name='Router SSH'
firewall.netgrip_fw_4.src='*'
firewall.netgrip_fw_4.proto='tcp'
firewall.netgrip_fw_4.dest_port='22'
firewall.netgrip_fw_4.target='REJECT'
firewall.byhand=rule
firewall.byhand.name='Router NTP out'
firewall.byhand.proto='udp'
firewall.byhand.dest_port='123'
firewall.byhand.target='ACCEPT'
`

func fwZonesRules() []FWRule {
	return applyStockRules(parseFWRulesFrom(fwZonesFixture))
}

// The list has to tell which of the panel's own rules carry no zones, so the
// card can say they do not reach the devices. Read through the JSON the UI
// gets, which is the contract.
func TestProbeFlagsUnzonedManagedRules(t *testing.T) {
	raw, err := json.Marshal(fwZonesRules())
	if err != nil {
		t.Fatal(err)
	}
	var rules []struct {
		Section      string     `json:"section"`
		Unzoned      bool       `json:"unzoned"`
		ExtraOptions []FWOption `json:"extra_options"`
	}
	if err := json.Unmarshal(raw, &rules); err != nil {
		t.Fatal(err)
	}
	want := map[string]struct {
		unzoned bool
		extra   string
	}{
		// Saved without zones: flagged.
		"netgrip_fw_1": {true, ""},
		// The shape the panel writes: nothing to flag, and its own zones are
		// not reported as conditions the editor does not know.
		"netgrip_fw_2": {false, ""},
		// Zones changed elsewhere stay visible, as on any other rule.
		"netgrip_fw_3": {false, "dest=lan,src=guest"},
		"netgrip_fw_4": {false, "src=*"},
		// Not created by the panel: never flagged, whatever it carries.
		"byhand": {false, ""},
	}
	if len(rules) != len(want) {
		t.Fatalf("got %d rules, want %d", len(rules), len(want))
	}
	for _, r := range rules {
		w, ok := want[r.Section]
		if !ok {
			t.Fatalf("unexpected section %q", r.Section)
		}
		if r.Unzoned != w.unzoned {
			t.Errorf("%s: unzoned = %v, want %v", r.Section, r.Unzoned, w.unzoned)
		}
		var extra []string
		for _, o := range r.ExtraOptions {
			extra = append(extra, o.Name+"="+o.Value)
		}
		if got := strings.Join(extra, ","); got != w.extra {
			t.Errorf("%s: extra_options = %q, want %q", r.Section, got, w.extra)
		}
	}
}

// fixtureZoneOptions returns the zone options one section has in the fixture.
func fixtureZoneOptions(section string) map[string]string {
	opts := map[string]string{}
	for _, line := range strings.Split(fwZonesFixture, "\n") {
		for _, opt := range []string{"src", "dest"} {
			prefix := "firewall." + section + "." + opt + "="
			if strings.HasPrefix(line, prefix) {
				opts[opt] = strings.Trim(strings.TrimPrefix(line, prefix), "'")
			}
		}
	}
	return opts
}

// Saving one of the panel's own rules that has no zones writes them, so the
// rule starts to apply to forwarded traffic from that edit on. Every other
// rule keeps the zones it has, or the lack of them.
func TestUpdateWritesZonesOnlyOnUnzonedManagedRules(t *testing.T) {
	cases := []struct {
		section   string
		edited    FirewallRuleAdd
		wantChain string
	}{
		// No field changes: saving is enough.
		{"netgrip_fw_1", FirewallRuleAdd{Name: "Block TV", SrcIP: "192.168.1.51", Target: "DROP"}, "forward"},
		{"netgrip_fw_1", FirewallRuleAdd{Name: "Block TV", SrcIP: "192.168.1.52", Target: "REJECT"}, "forward"},
		{"netgrip_fw_2", FirewallRuleAdd{Name: "Block printer", SrcIP: "192.168.1.61", Target: "DROP"}, "forward"},
		{"netgrip_fw_3", FirewallRuleAdd{Name: "Guests to NAS", DestIP: "192.168.1.10", Target: "ACCEPT"}, "forward_guest"},
		{"netgrip_fw_4", FirewallRuleAdd{Name: "Router SSH", Proto: "tcp", DestPort: "2222", Target: "REJECT"}, "input"},
		{"byhand", FirewallRuleAdd{Name: "Router NTP out", Proto: "udp", DestPort: "123", Target: "DROP"}, "output"},
	}
	for _, c := range cases {
		ops, err := planFWRuleUpdate(fwZonesRules(), c.section, c.edited)
		if err != nil {
			t.Fatalf("%s: %v", c.section, err)
		}
		before := fixtureZoneOptions(c.section)
		after := applyRuleOps(t, c.section, before, ops)
		if chain := fw4RuleChain(after); chain != c.wantChain {
			t.Errorf("%s: after the edit fw4 files it under %q, want %q (ops=%+v)", c.section, chain, c.wantChain, ops)
		}
		if c.section == "netgrip_fw_1" {
			continue
		}
		for _, opt := range []string{"src", "dest"} {
			if after[opt] != before[opt] {
				t.Errorf("%s: %s went from %q to %q, zones of this rule are not the editor's to change",
					c.section, opt, before[opt], after[opt])
			}
		}
	}
}

// Saved rules are not turned on behind the owner's back: neither creating a
// rule nor editing another one writes anything to a rule saved without zones.
func TestSavedUnzonedRuleIsLeftAloneByOtherWrites(t *testing.T) {
	existing := []string{}
	for _, r := range fwZonesRules() {
		existing = append(existing, r.Section)
	}
	section := nextTrafficRuleSection(existing)
	if section == "netgrip_fw_1" {
		t.Fatalf("new rule reuses the saved section %q", section)
	}
	// applyRuleOps fails on any op aimed at a section other than its own.
	applyRuleOps(t, section, nil, trafficRuleOps(section, FirewallRuleAdd{Name: "New", SrcIP: "192.168.1.70", Target: "DROP"}))

	ops, err := planFWRuleUpdate(fwZonesRules(), "netgrip_fw_2", FirewallRuleAdd{Name: "Printer", SrcIP: "192.168.1.60", Target: "DROP"})
	if err != nil {
		t.Fatal(err)
	}
	applyRuleOps(t, "netgrip_fw_2", nil, ops)

	// Reading the list is a pure parse: the flag stays until the rule is saved.
	for _, r := range fwZonesRules() {
		if r.Section == "netgrip_fw_1" && len(r.ExtraOptions) != 0 {
			t.Errorf("reading gave the saved rule options it does not have: %+v", r.ExtraOptions)
		}
	}
}
