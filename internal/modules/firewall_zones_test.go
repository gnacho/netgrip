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

// zoneOps lists the ops of a batch that write or delete a zone option, as
// "set src=*" or "delete dest".
func zoneOps(section string, ops []executor.Op) []string {
	var out []string
	for _, op := range ops {
		for _, opt := range []string{"src", "dest"} {
			if len(op.Args) == 0 || op.Args[0] != "firewall."+section+"."+opt {
				continue
			}
			switch op.Kind {
			case "uci_set":
				out = append(out, "set "+opt+"="+op.Args[1])
			case "uci_delete":
				out = append(out, "delete "+opt)
			}
		}
	}
	return out
}

// A deny or reject rule created in the panel has to land in fw4's forward
// chain, which is the one that sees the traffic of the devices on the
// network (#1698).
func TestTrafficRuleOpsMatchesForwardedTraffic(t *testing.T) {
	cases := []FirewallRuleAdd{
		{Name: "Block TV", SrcIP: "192.168.1.50", Target: "DROP"},
		{Name: "No HTTPS", Proto: "tcp", DestPort: "443", Target: "REJECT"},
		{Name: "Block all", Target: "DROP"},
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

// An allow rule is written with the LAN zone on both sides (#1717): it
// applies to forwarded traffic between LAN devices only. With * and * it
// would match traffic between every pair of zones, wan included.
func TestAllowRuleOpsUseTheLANZonePair(t *testing.T) {
	cases := []FirewallRuleAdd{
		{Name: "Any", Proto: "tcp", DestPort: "8080", Target: "ACCEPT"},
		{Name: "One host", SrcIP: "192.168.1.50", Target: "ACCEPT"},
		{Name: "LAN", SrcIP: "192.168.1.0/24", DestIP: "192.168.2.9", Target: "ACCEPT"},
		{Name: "All IPv4", SrcIP: "0.0.0.0/0", Target: "ACCEPT"},
		{Name: "All IPv6", SrcIP: "::/0", Target: "ACCEPT"},
	}
	for _, rule := range cases {
		ops := trafficRuleOps("netgrip_fw_7", rule)
		if got := strings.Join(zoneOps("netgrip_fw_7", ops), ","); got != "set src=lan,set dest=lan" {
			t.Errorf("%s: allow rule zones = %q, want set src=lan,set dest=lan", rule.Name, got)
		}
		if chain := fw4RuleChain(applyRuleOps(t, "netgrip_fw_7", nil, ops)); chain != "forward_lan" {
			t.Errorf("%s: fw4 files the rule under chain %q, want forward_lan", rule.Name, chain)
		}
	}
}

// Rules saved by earlier versions next to the shapes the panel writes now,
// rules whose zones were changed elsewhere, and rules created outside the
// panel.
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
firewall.netgrip_fw_5=rule
firewall.netgrip_fw_5.name='Router NTP'
firewall.netgrip_fw_5.proto='udp'
firewall.netgrip_fw_5.dest_port='123'
firewall.netgrip_fw_5.target='ACCEPT'
firewall.netgrip_fw_6=rule
firewall.netgrip_fw_6.name='Opened by hand'
firewall.netgrip_fw_6.src='*'
firewall.netgrip_fw_6.dest='*'
firewall.netgrip_fw_6.proto='tcp'
firewall.netgrip_fw_6.dest_port='8080'
firewall.netgrip_fw_6.target='ACCEPT'
firewall.byhand=rule
firewall.byhand.name='Router DNS out'
firewall.byhand.proto='udp'
firewall.byhand.dest_port='53'
firewall.byhand.target='ACCEPT'
firewall.byhand_any=rule
firewall.byhand_any.name='No telnet'
firewall.byhand_any.src='*'
firewall.byhand_any.dest='*'
firewall.byhand_any.proto='tcp'
firewall.byhand_any.dest_port='23'
firewall.byhand_any.target='DROP'
firewall.netgrip_fw_7=rule
firewall.netgrip_fw_7.name='Printer port'
firewall.netgrip_fw_7.src='lan'
firewall.netgrip_fw_7.dest='lan'
firewall.netgrip_fw_7.proto='tcp'
firewall.netgrip_fw_7.dest_port='9100'
firewall.netgrip_fw_7.target='ACCEPT'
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
		// The shape the panel writes for a deny rule: nothing to flag, and
		// its own zones are not reported as conditions the editor does not
		// know.
		"netgrip_fw_2": {false, ""},
		// Zones changed elsewhere stay visible, as on any other rule.
		"netgrip_fw_3": {false, "dest=lan,src=guest"},
		"netgrip_fw_4": {false, "src=*"},
		// An allow rule saved without zones before #1717: flagged too.
		"netgrip_fw_5": {true, ""},
		// An allow rule with * and * was set elsewhere (the panel writes LAN
		// on both sides now): shown like any other condition.
		"netgrip_fw_6": {false, "dest=*,src=*"},
		// The shape the panel writes for an allow rule: nothing to flag, and
		// its own zones are not reported either.
		"netgrip_fw_7": {false, ""},
		// Not created by the panel: never flagged, whatever it carries.
		"byhand":     {false, ""},
		"byhand_any": {false, "dest=*,src=*"},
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

// What saving a rule from the editor does to its zones depends on what the
// rule has and on the action it is saved with. A deny or reject rule of the
// panel's own that has none gets them, which is what makes it apply to
// forwarded traffic. Turning one of those into an allow rule takes them away
// again. Every other rule keeps the zones it has, or the lack of them.
func TestUpdateZoneTransitions(t *testing.T) {
	cases := []struct {
		note      string
		section   string
		edited    FirewallRuleAdd
		wantChain string
		wantZones string
	}{
		{"saved without zones, deny, no field changes", "netgrip_fw_1",
			FirewallRuleAdd{Name: "Block TV", SrcIP: "192.168.1.51", Target: "DROP"}, "forward", "set src=*,set dest=*"},
		{"saved without zones, deny to reject", "netgrip_fw_1",
			FirewallRuleAdd{Name: "Block TV", SrcIP: "192.168.1.52", Target: "REJECT"}, "forward", "set src=*,set dest=*"},
		{"saved without zones, deny to allow", "netgrip_fw_1",
			FirewallRuleAdd{Name: "Block TV", SrcIP: "192.168.1.51", Target: "ACCEPT"}, "forward_lan", "set src=lan,set dest=lan"},
		{"allow stays allow", "netgrip_fw_5",
			FirewallRuleAdd{Name: "Router NTP", Proto: "udp", DestPort: "123", Target: "ACCEPT"}, "forward_lan", "set src=lan,set dest=lan"},
		{"allow renamed", "netgrip_fw_5",
			FirewallRuleAdd{Name: "NTP", Proto: "udp", DestPort: "123", Target: "ACCEPT"}, "forward_lan", "set src=lan,set dest=lan"},
		{"allow to deny", "netgrip_fw_5",
			FirewallRuleAdd{Name: "Router NTP", Proto: "udp", DestPort: "123", Target: "DROP"}, "forward", "set src=*,set dest=*"},
		{"panel zones, deny stays deny", "netgrip_fw_2",
			FirewallRuleAdd{Name: "Block printer", SrcIP: "192.168.1.61", Target: "DROP"}, "forward", ""},
		{"panel zones, deny to reject", "netgrip_fw_2",
			FirewallRuleAdd{Name: "Block printer", SrcIP: "192.168.1.60", Target: "REJECT"}, "forward", ""},
		{"panel zones, deny to allow", "netgrip_fw_2",
			FirewallRuleAdd{Name: "Block printer", SrcIP: "192.168.1.60", Target: "ACCEPT"}, "forward_lan", "set src=lan,set dest=lan"},
		{"panel allow stays allow", "netgrip_fw_7",
			FirewallRuleAdd{Name: "Printer port", Proto: "tcp", DestPort: "9100", Target: "ACCEPT"}, "forward_lan", ""},
		{"panel allow to deny", "netgrip_fw_7",
			FirewallRuleAdd{Name: "Printer port", Proto: "tcp", DestPort: "9100", Target: "DROP"}, "forward", "set src=*,set dest=*"},
		{"panel allow to reject", "netgrip_fw_7",
			FirewallRuleAdd{Name: "Printer port", Proto: "tcp", DestPort: "9100", Target: "REJECT"}, "forward", "set src=*,set dest=*"},
		{"zones set elsewhere, allow", "netgrip_fw_3",
			FirewallRuleAdd{Name: "Guests to NAS", DestIP: "192.168.1.10", Target: "ACCEPT"}, "forward_guest", ""},
		{"zones set elsewhere, allow to deny", "netgrip_fw_3",
			FirewallRuleAdd{Name: "Guests to NAS", DestIP: "192.168.1.9", Target: "DROP"}, "forward_guest", ""},
		{"source zone only, reject", "netgrip_fw_4",
			FirewallRuleAdd{Name: "Router SSH", Proto: "tcp", DestPort: "2222", Target: "REJECT"}, "input", ""},
		{"source zone only, reject to allow", "netgrip_fw_4",
			FirewallRuleAdd{Name: "Router SSH", Proto: "tcp", DestPort: "22", Target: "ACCEPT"}, "input", ""},
		{"allow with zones set elsewhere", "netgrip_fw_6",
			FirewallRuleAdd{Name: "Opened", Proto: "tcp", DestPort: "8080", Target: "ACCEPT"}, "forward", ""},
		{"allow with zones set elsewhere, deny", "netgrip_fw_6",
			FirewallRuleAdd{Name: "Opened", Proto: "tcp", DestPort: "8080", Target: "DROP"}, "forward", ""},
		{"allow with zones set elsewhere, to deny", "netgrip_fw_6",
			FirewallRuleAdd{Name: "Opened by hand", Proto: "tcp", DestPort: "8080", Target: "DROP"}, "forward", ""},
		{"not the panel's, no zones, allow to deny", "byhand",
			FirewallRuleAdd{Name: "Router DNS out", Proto: "udp", DestPort: "53", Target: "DROP"}, "output", ""},
		{"not the panel's, any zones, deny to allow", "byhand_any",
			FirewallRuleAdd{Name: "No telnet", Proto: "tcp", DestPort: "23", Target: "ACCEPT"}, "forward", ""},
		{"not the panel's, any zones, deny to reject", "byhand_any",
			FirewallRuleAdd{Name: "No telnet", Proto: "tcp", DestPort: "23", Target: "REJECT"}, "forward", ""},
	}
	for _, c := range cases {
		ops, err := planFWRuleUpdate(fwZonesRules(), c.section, c.edited)
		if err != nil {
			t.Fatalf("%s (%s): %v", c.section, c.note, err)
		}
		after := applyRuleOps(t, c.section, fixtureZoneOptions(c.section), ops)
		if chain := fw4RuleChain(after); chain != c.wantChain {
			t.Errorf("%s (%s): after the edit fw4 files it under %q, want %q", c.section, c.note, chain, c.wantChain)
		}
		if got := strings.Join(zoneOps(c.section, ops), ","); got != c.wantZones {
			t.Errorf("%s (%s): zone ops = %q, want %q", c.section, c.note, got, c.wantZones)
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
