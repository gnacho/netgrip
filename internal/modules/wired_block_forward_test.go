package modules

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gnacho/netgrip/internal/executor"
	"github.com/gnacho/netgrip/internal/ubus"
)

const wiredMAC = "00:11:22:33:44:55"

// wiredWriter is one of the two writers of the wired REJECT rules, with the
// reader that lists what it wrote. Both follow the same contract.
type wiredWriter struct {
	name    string
	section string
	rule    string
	set     func(mac string, blocked bool) error
	read    func() map[string]bool
}

var wiredWriters = []wiredWriter{
	{
		name: "client block", section: "netgrip_block_001122334455", rule: "netgrip-block-" + wiredMAC,
		set: func(mac string, blocked bool) error {
			_, _, err := SetClientBlocked(mac, "cable", "", blocked)
			return err
		},
		read: cableBlockedSetImpl,
	},
	{
		name: "parental pause", section: "netgrip_parental_001122334455", rule: "netgrip-parental-" + wiredMAC,
		set: applyParentalCable, read: cableParentalSet,
	},
}

// wiredRule is one rule as `uci show firewall` prints it.
func wiredRule(section, name string, forward bool) string {
	out := "firewall." + section + "=rule\n" +
		"firewall." + section + ".name='" + name + "'\n" +
		"firewall." + section + ".src='*'\n"
	if forward {
		out += "firewall." + section + ".dest='*'\n"
	}
	return out + "firewall." + section + ".src_mac='" + wiredMAC + "'\n" +
		"firewall." + section + ".target='REJECT'\n"
}

func (w wiredWriter) inputRule() string { return wiredRule(w.section, w.rule, false) }

func (w wiredWriter) forwardRule() string { return wiredRule(w.section+"_fwd", w.rule+"-fwd", true) }

const wiredOtherRule = "firewall.other=rule\nfirewall.other.src_mac='99:88:77:66:55:44'\n"

// fakeWiredFirewall puts a uci on PATH that keeps the firewall config as
// `uci show` lines, staged and committed apart, and refuses what the real one
// refuses: options of an undeclared section and deletes of a missing entry.
// Batches go through the real executor except for the init script. It returns
// the committed config and the batches that were applied. A set whose argument
// contains failOn is an I/O error.
func fakeWiredFirewall(t *testing.T, initial, failOn string) (config func() string, batches *[][]executor.Op) {
	t.Helper()
	bin, dir := t.TempDir(), t.TempDir()
	for name, body := range map[string]string{"firewall": initial, "wireless": ""} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	script := `#!/bin/sh
dir='` + dir + `'
fail='` + failOn + `'
missing() { echo 'uci: Entry not found' >&2; exit 1; }
[ "$1" = -q ] && shift
cmd=$1
key=${2%%=*}
cfg=${key%%.*}
cur="$dir/$cfg"
[ -f "$cur.staged" ] && cur="$cur.staged"
[ -f "$cur" ] || missing
has() { awk -v k="$1" 'index($0, k "=") == 1 { f = 1 } END { exit !f }' "$cur"; }
case $cmd in
show|export) cat "$cur" ;;
get)
	has "$key" || missing
	awk -v k="$key" 'index($0, k "=") == 1 { v = substr($0, length(k) + 2); gsub(/\047/, "", v); print v }' "$cur" ;;
add_list)
	awk -v k="$key" -v v="${2#*=}" 'index($0, k "=") == 1 { print $0 " \047" v "\047"; f = 1; next } { print } END { if (!f) print k "=\047" v "\047" }' "$cur" > "$dir/tmp"
	mv "$dir/tmp" "$dir/$cfg.staged" ;;
del_list)
	awk -v k="$key" -v v="${2#*=}" 'index($0, k "=") == 1 {
		n = split(substr($0, length(k) + 2), a, " "); out = ""
		for (i = 1; i <= n; i++) if (a[i] != "\047" v "\047") out = out (out == "" ? "" : " ") a[i]
		if (out != "") print k "=" out
		next } { print }' "$cur" > "$dir/tmp"
	mv "$dir/tmp" "$dir/$cfg.staged" ;;
set)
	if [ -n "$fail" ]; then case $2 in *"$fail"*) echo 'uci: I/O error' >&2; exit 1 ;; esac; fi
	line="$key='${2#*=}'"
	case $key in
	*.*.*) has "${key%.*}" || missing ;;
	*) line="$2" ;;
	esac
	awk -v k="$key" -v l="$line" 'index($0, k "=") == 1 { print l; f = 1; next } { print } END { if (!f) print l }' "$cur" > "$dir/tmp"
	mv "$dir/tmp" "$dir/$cfg.staged" ;;
delete)
	has "$key" || missing
	awk -v k="$key" 'index($0, k "=") != 1 && index($0, k ".") != 1' "$cur" > "$dir/tmp"
	mv "$dir/tmp" "$dir/$cfg.staged" ;;
commit) [ ! -f "$dir/$cfg.staged" ] || mv "$dir/$cfg.staged" "$dir/$cfg" ;;
revert) rm -f "$dir/$cfg.staged" ;;
import) cat > "$dir/$cfg" ;;
*) exit 1 ;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "uci"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	SetClientsSeamsForTest(t, ClientsSeams{
		ServiceEnabled:      func(name string) bool { return name == "firewall" },
		ParentalPath:        filepath.Join(dir, "parental.json"),
		ParentalAppliedPath: filepath.Join(dir, "parental-applied.json"),
	})
	ubus.SetBackendForTest(t, &fakeClientsBackend{})
	invalidateClients()
	t.Cleanup(invalidateClients)

	batches = &[][]executor.Op{}
	old := execOps
	execOps = func(ops, rollback []executor.Op) error {
		*batches = append(*batches, ops)
		var run []executor.Op
		for _, op := range ops {
			if err := executor.Validate(op); err != nil {
				return err
			}
			if op.Kind != "initd" {
				run = append(run, op)
			}
		}
		return executor.Apply(run, rollback)
	}
	t.Cleanup(func() { execOps = old })
	return func() string {
		b, err := os.ReadFile(filepath.Join(dir, "firewall"))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}, batches
}

func forEachWiredWriter(t *testing.T, run func(t *testing.T, w wiredWriter)) {
	for _, w := range wiredWriters {
		t.Run(w.name, func(t *testing.T) { run(t, w) })
	}
}

// fw4 puts a rule without dest in the input chain, so a block needs a second
// one with dest for the traffic the router forwards (#1608). Both go in one
// batch.
func TestWiredBlockOps(t *testing.T) {
	forEachWiredWriter(t, func(t *testing.T, w wiredWriter) {
		_, batches := fakeWiredFirewall(t, "", "")
		if err := w.set(wiredMAC, true); err != nil {
			t.Fatal(err)
		}
		if err := w.set(wiredMAC, false); err != nil {
			t.Fatal(err)
		}
		base := "firewall." + w.section
		set := func(key, value string) executor.Op {
			return executor.Op{Kind: "uci_set", Args: []string{key, value}}
		}
		apply := []executor.Op{
			{Kind: "uci_commit", Args: []string{"firewall"}},
			{Kind: "initd", Args: []string{"firewall", "reload"}},
		}
		want := [][]executor.Op{
			append([]executor.Op{
				set(base, "rule"),
				set(base+".name", w.rule),
				set(base+".src", "*"),
				set(base+".src_mac", wiredMAC),
				set(base+".target", "REJECT"),
				set(base+"_fwd", "rule"),
				set(base+"_fwd.name", w.rule+"-fwd"),
				set(base+"_fwd.src", "*"),
				set(base+"_fwd.dest", "*"),
				set(base+"_fwd.src_mac", wiredMAC),
				set(base+"_fwd.target", "REJECT"),
			}, apply...),
			append([]executor.Op{
				{Kind: "uci_delete", Args: []string{base}},
				{Kind: "uci_delete", Args: []string{base + "_fwd"}},
			}, apply...),
		}
		if !reflect.DeepEqual(*batches, want) {
			t.Fatalf("batches:\n got %v\nwant %v", *batches, want)
		}
	})
}

// Whatever mix of the two rules is there, blocking ends with exactly both and
// unblocking with none. Blocks set before #1608 only have the first.
func TestWiredBlockFromAnyState(t *testing.T) {
	forEachWiredWriter(t, func(t *testing.T, w wiredWriter) {
		for _, tc := range []struct{ name, rules string }{
			{"not blocked", ""},
			{"block from an older version", w.inputRule()},
			{"both rules", w.inputRule() + w.forwardRule()},
			{"only the forward rule left", w.forwardRule()},
		} {
			t.Run(tc.name, func(t *testing.T) {
				config, _ := fakeWiredFirewall(t, wiredOtherRule+tc.rules, "")
				if got := w.read()[wiredMAC]; got != (tc.rules != "") {
					t.Fatalf("listed as blocked = %v before touching anything", got)
				}
				if err := w.set(wiredMAC, true); err != nil {
					t.Fatalf("block: %v", err)
				}
				got := config()
				for _, rule := range []string{wiredOtherRule, w.inputRule(), w.forwardRule()} {
					if strings.Count(got, rule) != 1 {
						t.Fatalf("after blocking, want exactly one of:\n%s\ngot:\n%s", rule, got)
					}
				}
				if n := strings.Count(got, "=rule\n"); n != 3 {
					t.Fatalf("after blocking there are %d rules, want 3:\n%s", n, got)
				}
			})
			t.Run(tc.name+", unblock", func(t *testing.T) {
				config, _ := fakeWiredFirewall(t, wiredOtherRule+tc.rules, "")
				if err := w.set(wiredMAC, false); err != nil {
					t.Fatalf("unblock: %v", err)
				}
				if got := config(); got != wiredOtherRule {
					t.Fatalf("after unblocking the config is:\n%s\nwant only the unrelated rule", got)
				}
				if got := w.read(); len(got) != 0 {
					t.Fatalf("still listed as blocked: %v", got)
				}
			})
		}
	})
}

// A failure while writing the second rule must not leave the first one behind.
func TestWiredBlockIsAllOrNothing(t *testing.T) {
	forEachWiredWriter(t, func(t *testing.T, w wiredWriter) {
		config, _ := fakeWiredFirewall(t, wiredOtherRule, "_fwd.target=")
		if err := w.set(wiredMAC, true); err == nil {
			t.Fatal("the failed write was not reported")
		}
		if got := config(); got != wiredOtherRule {
			t.Fatalf("a failed block left:\n%s", got)
		}
	})
}

// Two rules are still one blocked client for everything that lists them.
func TestWiredBlockCountsOnce(t *testing.T) {
	block, pause := wiredWriters[0], wiredWriters[1]
	_, _ = fakeWiredFirewall(t, block.inputRule()+block.forwardRule()+pause.inputRule()+pause.forwardRule(), "")

	for _, w := range wiredWriters {
		if got := w.read(); len(got) != 1 || !got[wiredMAC] {
			t.Errorf("%s: read %v, want only %s", w.name, got, wiredMAC)
		}
	}
	if got := BlockedClients(); len(got) != 1 || got[0].MAC != wiredMAC || got[0].Type != "cable" {
		t.Errorf("BlockedClients() = %+v, want one wired entry", got)
	}

	SetGatewaySSHForTest(t, func(string) (string, error) { return "", os.ErrNotExist })
	dir := t.TempDir()
	SetClientsSeamsForTest(t, ClientsSeams{
		LeaseFile:       filepath.Join(dir, "leases"),
		ArpFile:         filepath.Join(dir, "arp"),
		BridgeFdb:       func() map[string][]string { return map[string][]string{"lan1": {wiredMAC}} },
		ProbeMode:       func() *ModeProbe { return &ModeProbe{Mode: "router"} },
		RouterClock:     func() (time.Time, bool) { return time.Date(2026, 10, 7, 12, 0, 0, 0, time.UTC), true },
		ClientMetaPath:  filepath.Join(dir, "clients.json"),
		QuotaConfigFile: filepath.Join(dir, "quota.json"),
		QuotaStateFile:  filepath.Join(dir, "quota-state.json"),
	})
	if got := ListClients(""); len(got) != 1 || !got[0].Blocked {
		t.Errorf("ListClients() = %+v, want one blocked client", got)
	}
}

// The scheduler runs every 30 seconds: a pause that is already applied is not
// written again, with one rule (older version) or two, and lifting it removes
// whatever is there.
func TestReconcileParentalWiredTransitions(t *testing.T) {
	w := wiredWriters[1]
	for name, rules := range map[string]string{
		"older version": w.inputRule(),
		"both rules":    w.inputRule() + w.forwardRule(),
		"forward only":  w.forwardRule(),
	} {
		t.Run(name, func(t *testing.T) {
			config, batches := fakeWiredFirewall(t, rules, "")
			reconcileParental(wiredMAC, true)
			if len(*batches) != 0 || config() != rules {
				t.Fatalf("an applied pause was rewritten: %v", *batches)
			}
			reconcileParental(wiredMAC, false)
			if got := config(); got != "" {
				t.Fatalf("lifting the pause left:\n%s", got)
			}
		})
	}
}
