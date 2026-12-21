package modules

import (
	"fmt"
	"slices"
	"strings"

	"github.com/gnacho/netgrip/internal/executor"
)

// What a WAN save is about to write, before it writes it (#1351).
//
// The form says "Save" and the next thing that happens is the change. For the
// network page that is a leap of faith: the only way to know what a save is
// about to do is to know the module. The pending-changes banner reads the
// other direction - it reports what somebody else already staged - so it
// cannot answer this one.
//
// The plan is not a second implementation of the form. It is the ops
// planWANConfig already builds for the apply, read back as the option-level
// diff `uci changes` would print, which is the only version of this that
// cannot drift away from what the button does.

// WANPlan is what POST /api/wan/config/plan returns.
type WANPlan struct {
	// Iface is the interface the change would land on, which with more than
	// one uplink is not a given and is half of what the operator is checking.
	Iface string `json:"iface,omitempty"`
	// Changes is the diff, in the order the apply would write it, carrying
	// only the options whose value would actually change. Deletions are
	// marked, and a credential travels with its values redacted, exactly as
	// in the pending-changes list (#1397) - the panel renders both with the
	// same component.
	Changes []UCIChange `json:"changes"`
	// Reload names the services the apply would restart, which is the part a
	// list of option writes cannot show and the part that drops the link
	// (#1404). Taken from the plan's own ops, so a plan that somehow needs no
	// restart does not claim one.
	Reload []string `json:"reload,omitempty"`
}

// PlanWANConfig resolves the diff a save of cfg would produce. It writes
// nothing: the apply path is not entered, no snapshot is taken, and the only
// uci call is the same read the form already does to draw itself.
func PlanWANConfig(cfg WANConfig) (WANPlan, error) {
	iface, sections, ops, err := planWANConfig(cfg)
	if err != nil {
		return WANPlan{}, err
	}
	diff, err := wanOpsAsChanges(ops, sections)
	if err != nil {
		return WANPlan{}, err
	}
	return WANPlan{Iface: iface, Changes: diff.changes, Reload: diff.reload}, nil
}

// wanDiff is the accounting of a plan: what it changes, what it restarts, and
// how many writes were left out for saying nothing new. The three together
// have to add up to every op the apply would run - that is the invariant a
// preview has to hold to be worth reading (#1404).
type wanDiff struct {
	changes []UCIChange
	reload  []string
	// skipped counts the writes deliberately not listed because the value is
	// not changing. Without it, "the diff is shorter than the plan" has two
	// possible explanations and no way to tell them apart.
	skipped int
}

// wanOpsAsChanges turns the planned ops into the option-level diff, already
// redacted. Redacting here rather than in the caller is the point: a function
// that hands back credentials and trusts whoever receives them to clear the
// fields is a leak waiting for its second caller.
//
// Every op has to come out the other side as something. An op this does not
// understand is an error, not a line left out: a preview that silently lists
// one write fewer than the save performs has drifted from the apply just as
// surely as one that invented its own ops, and it does it without anybody
// editing anything.
func wanOpsAsChanges(ops []executor.Op, sections map[string]uciSection) (wanDiff, error) {
	diff := wanDiff{changes: []UCIChange{}}
	changes := []UCIChange{}
	// Section types the plan itself declares. A section that does not exist
	// yet has no type to look up, and without one the panel labels its
	// options by their raw UCI name - so the one diff where every line is new
	// would be the one hardest to read.
	declared := map[string]string{}
	for _, op := range ops {
		switch op.Kind {
		case "uci_commit", "uci_revert":
			// Mechanics: committing is how the writes above become real, and
			// saying so adds a line nobody can act on.
			continue
		case "initd", "uci_init":
			// Mechanics too, but the one the operator pays for: this is the
			// restart that drops the link. Named, not listed as a change.
			if len(op.Args) > 0 && !slices.Contains(diff.reload, op.Args[0]) {
				diff.reload = append(diff.reload, op.Args[0])
			}
			continue
		case "uci_set", "uci_delete":
		default:
			return wanDiff{}, fmt.Errorf("cannot plan op %q", op.Kind)
		}
		if len(op.Args) == 0 {
			return wanDiff{}, fmt.Errorf("cannot plan a %q with no target", op.Kind)
		}
		parts := strings.SplitN(op.Args[0], ".", 3)
		if len(parts) < 2 {
			return wanDiff{}, fmt.Errorf("cannot plan %q: %q is not a uci key", op.Kind, op.Args[0])
		}
		change := UCIChange{
			Config:      parts[0],
			Section:     parts[1],
			SectionType: sections[parts[1]].Type,
		}
		if change.SectionType == "" {
			change.SectionType = declared[parts[1]]
		}
		switch {
		case len(parts) == 3:
			// An option of a section.
			change.Option = parts[2]
			change.Current = sections[parts[1]].Option(parts[2])
			if op.Kind == "uci_delete" {
				change.Action = "delete"
				break
			}
			change.Action = "set"
			if len(op.Args) > 1 {
				change.Staged = op.Args[1]
			}
		case op.Kind == "uci_delete":
			// The whole section goes, which is how an 8021q device that
			// nothing else uses disappears when the VLAN is cleared.
			change.Action = "remove"
		default:
			// `uci set network.foo=device` declares a section. Saying "the
			// section appears" once is useful; saying it when the section is
			// already there is noise, and the options that follow carry the
			// detail either way.
			if _, ok := sections[parts[1]]; ok {
				diff.skipped++
				continue
			}
			change.Action = "add"
			if len(op.Args) > 1 {
				change.SectionType = op.Args[1]
				declared[parts[1]] = op.Args[1]
			}
		}
		// A form posts every field it owns, so the ops always include the
		// options that are staying as they are - proto above all, which is
		// set on every apply. Listing those turns the diff into the form
		// again, and a preview that shows twelve lines when one thing
		// changed is one nobody reads.
		if change.Action == "set" && change.Staged == change.Current {
			diff.skipped++
			continue
		}
		changes = append(changes, change)
	}
	// After the comparison above, which needed the real values: whether the
	// PPPoE password would change is decided in Go and only the verdict
	// travels. Retyping the stored one shows nothing at all; a changed one
	// shows that it changes, with neither value on screen (#1397).
	redactSecrets(changes)
	diff.changes = changes
	return diff, nil
}

