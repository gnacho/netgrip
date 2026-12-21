package modules

import (
	"strings"
	"testing"

	"github.com/gnacho/netgrip/internal/executor"
)

// diffFor is wanOpsAsChanges with the error asserted away, for the cases
// whose subject is the content of the diff and not its accounting.
func diffFor(t *testing.T, ops []executor.Op, sections map[string]uciSection) wanDiff {
	t.Helper()
	diff, err := wanOpsAsChanges(ops, sections)
	if err != nil {
		t.Fatalf("wanOpsAsChanges: %v", err)
	}
	return diff
}

// changesFor runs the real planner against a recorded `uci show network` and
// indexes the diff by option, which is how the assertions can name a field
// instead of counting lines.
func changesFor(t *testing.T, show string, cfg WANConfig) map[string]UCIChange {
	t.Helper()
	sections := wanSectionsFrom(t, show)
	byKey := map[string]UCIChange{}
	for _, c := range diffFor(t, wanOps("wan", cfg, sections), sections).changes {
		key := c.Config + "." + c.Section
		if c.Option != "" {
			key += "." + c.Option
		}
		if _, dup := byKey[key]; dup {
			t.Fatalf("%s appears twice in the diff", key)
		}
		byKey[key] = c
	}
	return byKey
}

// The form posts every field it owns, so the ops include the options that are
// staying as they are. Saving the uplink exactly as it is has to read as "no
// changes", not as a twelve-line diff of the form against itself.
func TestWANPlanSavingTheSameConfigChangesNothing(t *testing.T) {
	got := changesFor(t, taggedPPPoEWAN, WANConfig{
		Proto: "pppoe", Username: "912283066@digi", MTU: "1492",
		Device: "wan", VlanID: "20",
	})
	if len(got) != 0 {
		t.Fatalf("expected an empty diff, got %+v", got)
	}
}

// What the preview is for: the one field that moves, with both sides of it.
func TestWANPlanReportsTheOptionThatChanges(t *testing.T) {
	got := changesFor(t, taggedPPPoEWAN, WANConfig{
		Proto: "pppoe", Username: "912283066@digi", MTU: "1500",
		Device: "wan", VlanID: "20",
	})
	mtu, ok := got["network.wan.mtu"]
	if !ok {
		t.Fatalf("mtu missing from %+v", got)
	}
	if mtu.Action != "set" || mtu.Staged != "1500" || mtu.Current != "1492" {
		t.Fatalf("got %+v, want set 1492 -> 1500", mtu)
	}
	if mtu.SectionType != "interface" {
		t.Fatalf("section type = %q, want interface so the panel can label it", mtu.SectionType)
	}
	if len(got) != 1 {
		t.Fatalf("only the MTU moved, diff has %d entries: %+v", len(got), got)
	}
}

// Deletions are the half of a save nobody can guess from the form: clearing a
// field writes nothing, it removes something. A proto change takes the
// credentials of the old one with it.
func TestWANPlanMarksDeletions(t *testing.T) {
	got := changesFor(t, taggedPPPoEWAN, WANConfig{Proto: "dhcp", Device: "wan", VlanID: "20"})
	for _, opt := range []string{"username", "password", "mtu"} {
		c, ok := got["network.wan."+opt]
		if !ok {
			t.Fatalf("%s missing from %+v", opt, got)
		}
		if c.Action != "delete" {
			t.Fatalf("%s action = %q, want delete", opt, c.Action)
		}
	}
	if proto := got["network.wan.proto"]; proto.Staged != "dhcp" || proto.Current != "pppoe" {
		t.Fatalf("proto = %+v, want pppoe -> dhcp", proto)
	}
}

// Clearing the VLAN drops the whole 8021q section, which is a bigger thing
// than any option and the one most worth seeing before it happens.
func TestWANPlanReportsASectionRemoval(t *testing.T) {
	got := changesFor(t, taggedPPPoEWAN, WANConfig{
		Proto: "pppoe", Username: "912283066@digi", MTU: "1492", Device: "wan",
	})
	section, ok := got["network.wan20"]
	if !ok {
		t.Fatalf("the 8021q section is missing from %+v", got)
	}
	if section.Action != "remove" {
		t.Fatalf("action = %q, want remove", section.Action)
	}
	if device := got["network.wan.device"]; device.Staged != "wan" || device.Current != "wan.20" {
		t.Fatalf("device = %+v, want wan.20 -> wan", device)
	}
}

// A credential is reported as changing without either value travelling: the
// comparison runs on the real values in Go, the verdict is what reaches the
// browser (#1397).
func TestWANPlanRedactsThePassword(t *testing.T) {
	got := changesFor(t, taggedPPPoEWAN, WANConfig{
		Proto: "pppoe", Username: "912283066@digi", Password: "otra", MTU: "1492",
		Device: "wan", VlanID: "20",
	})
	pw, ok := got["network.wan.password"]
	if !ok {
		t.Fatalf("the password change is missing from %+v", got)
	}
	if !pw.Secret {
		t.Fatal("the password change is not marked secret")
	}
	if pw.Staged != "" || pw.Current != "" {
		t.Fatalf("got staged=%q current=%q, want both empty", pw.Staged, pw.Current)
	}
}

// Retyping the stored password is not a change, and the only way to know that
// is to compare before redacting.
func TestWANPlanRetypingTheSamePasswordIsNotAChange(t *testing.T) {
	got := changesFor(t, taggedPPPoEWAN, WANConfig{
		Proto: "pppoe", Username: "912283066@digi", Password: "secret", MTU: "1492",
		Device: "wan", VlanID: "20",
	})
	if len(got) != 0 {
		t.Fatalf("expected an empty diff, got %+v", got)
	}
}

// The commit and the network reload are how an apply happens, not what it
// changes. Listing them would put two lines nobody can act on at the end of
// every diff.
func TestWANPlanLeavesOutTheApplyMechanics(t *testing.T) {
	sections := wanSectionsFrom(t, taggedPPPoEWAN)
	cfg := WANConfig{Proto: "dhcp", Device: "wan"}
	for _, c := range diffFor(t, wanOps("wan", cfg, sections), sections).changes {
		if c.Config != "network" {
			t.Fatalf("unexpected config %q in the diff", c.Config)
		}
		if c.Action != "set" && c.Action != "delete" && c.Action != "remove" && c.Action != "add" {
			t.Fatalf("unexpected action %q", c.Action)
		}
	}
}

// Adding a VLAN to an untagged uplink declares a device section. It is
// reported once, as an addition, and not as a set of a section that is not
// there yet.
func TestWANPlanReportsANewVLANSection(t *testing.T) {
	const untagged = `network.wan=interface
network.wan.device='wan'
network.wan.proto='dhcp'
`
	got := changesFor(t, untagged, WANConfig{Proto: "dhcp", Device: "wan", VlanID: "30"})
	section, ok := got["network.wan30"]
	if !ok {
		t.Fatalf("the new 8021q section is missing from %+v", got)
	}
	if section.Action != "add" || section.SectionType != "device" {
		t.Fatalf("got %+v, want an added device section", section)
	}
	vid, ok := got["network.wan30.vid"]
	if !ok || vid.Staged != "30" || vid.Current != "" {
		t.Fatalf("vid = %+v, want a new 30", vid)
	}
	// The options of a section that does not exist yet still carry its type,
	// taken from the plan's own declaration, so the panel can label them.
	if vid.SectionType != "device" {
		t.Fatalf("vid section type = %q, want device", vid.SectionType)
	}
	if device := got["network.wan.device"]; device.Staged != "wan.30" || device.Current != "wan" {
		t.Fatalf("device = %+v, want wan -> wan.30", device)
	}
}

// The invariant that makes the preview worth reading (#1404): every write the
// apply performs comes out the other side as something. A converter with a
// case missing drops a line and no assertion about the content of the diff
// can see it - the save writes one more thing than the dialog showed.
func TestWANPlanAccountsForEveryWrite(t *testing.T) {
	sections := wanSectionsFrom(t, taggedPPPoEWAN)
	for _, cfg := range []WANConfig{
		{Proto: "dhcp", Device: "wan"},
		{Proto: "dhcp", Device: "wan", VlanID: "20"},
		{Proto: "static", IPAddr: "10.0.0.2", Netmask: "255.255.255.0", Gateway: "10.0.0.1", Device: "wan", VlanID: "30"},
		{Proto: "pppoe", Username: "u", Password: "p", MTU: "1492", Device: "wan", VlanID: "20"},
	} {
		ops := wanOps("wan", cfg, sections)
		diff := diffFor(t, ops, sections)
		writes := 0
		for _, op := range ops {
			if op.Kind == "uci_set" || op.Kind == "uci_delete" {
				writes++
			}
		}
		if got := len(diff.changes) + diff.skipped; got != writes {
			t.Fatalf("%s: plan writes %d, diff accounts for %d (%d listed + %d unchanged)",
				cfg.Proto, writes, got, len(diff.changes), diff.skipped)
		}
	}
}

// An op the converter has no case for stops the plan. Dropping it would make
// the preview list one write fewer than the save performs, which is the drift
// the whole plan/apply split exists to rule out - arrived at from the other
// side.
func TestWANPlanRefusesAnOpItCannotRead(t *testing.T) {
	sections := wanSectionsFrom(t, taggedPPPoEWAN)
	cases := []struct {
		name string
		op   executor.Op
	}{
		// Not hypothetical: acme.go and parental.go already write lists, and
		// dns is a list option.
		{"a list write", executor.Op{Kind: "uci_add_list", Args: []string{"network.wan.dns", "1.1.1.1"}}},
		{"no target", executor.Op{Kind: "uci_set"}},
		{"not a uci key", executor.Op{Kind: "uci_set", Args: []string{"network", "x"}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := wanOpsAsChanges([]executor.Op{c.op}, sections)
			if err == nil {
				t.Fatalf("%+v planned without complaint, want an error", c.op)
			}
			if !strings.Contains(err.Error(), "plan") {
				t.Fatalf("error = %q, want it to say the plan is what failed", err)
			}
		})
	}
}

// The restart is the part a list of option writes cannot show, and the part
// that drops the link. It is named once, from the plan's own ops.
func TestWANPlanNamesTheServiceItRestarts(t *testing.T) {
	sections := wanSectionsFrom(t, taggedPPPoEWAN)
	diff := diffFor(t, wanOps("wan", WANConfig{Proto: "dhcp", Device: "wan"}, sections), sections)
	if len(diff.reload) != 1 || diff.reload[0] != "network" {
		t.Fatalf("reload = %v, want [network]", diff.reload)
	}
	for _, c := range diff.changes {
		if c.Section == "network" && c.Option == "" && c.Action != "remove" {
			t.Fatalf("the restart leaked into the diff as %+v", c)
		}
	}
}

// A plan with no restart does not claim one: the line is derived, not
// hardcoded next to the dialog.
func TestWANPlanWithoutARestartClaimsNone(t *testing.T) {
	sections := wanSectionsFrom(t, taggedPPPoEWAN)
	diff := diffFor(t, []executor.Op{
		{Kind: "uci_set", Args: []string{"network.wan.mtu", "1500"}},
		{Kind: "uci_commit", Args: []string{"network"}},
	}, sections)
	if len(diff.reload) != 0 {
		t.Fatalf("reload = %v, want none", diff.reload)
	}
}
