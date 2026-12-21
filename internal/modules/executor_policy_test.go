package modules

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gnacho/netgrip/internal/executor"
)

// TestTheRemoteBatchCannotCloseTheDoor is the reason the policy exists: the
// token orchestrates Wi-Fi, SQM, DAWN and the like, and the same token could
// stop ssh, stop the panel or rewrite the panel's own port - after which
// nothing was left that could undo it.
func TestTheRemoteBatchCannotCloseTheDoor(t *testing.T) {
	for _, tc := range []struct {
		name string
		ops  []executor.Op
		want string
	}{
		{"stop ssh", []executor.Op{{Kind: "service", Args: []string{"dropbear", "stop"}}}, "dropbear"},
		{"disable the panel", []executor.Op{{Kind: "service", Args: []string{"netgrip", "disable"}}}, "netgrip"},
		{"stop the network", []executor.Op{{Kind: "service", Args: []string{"network", "stop"}}}, "network"},
		{"disable the firewall", []executor.Op{{Kind: "service", Args: []string{"firewall", "disable"}}}, "firewall"},
		{"move the ssh port", []executor.Op{{Kind: "uci_set", Args: []string{"dropbear.@dropbear[0].Port", "2223"}}}, "dropbear"},
		{"rewrite the panel config", []executor.Op{{Kind: "uci_set", Args: []string{"netgrip.main.port", "9999"}}}, "netgrip"},
		{"commit a protected config", []executor.Op{{Kind: "uci_commit", Args: []string{"rpcd"}}}, "rpcd"},
		{"hide it behind a legitimate op", []executor.Op{
			{Kind: "uci_set", Args: []string{"wireless.radio0.channel", "6"}},
			{Kind: "service", Args: []string{"dropbear", "stop"}},
		}, "dropbear"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := fakeUCIBatch(t)
			resp := ExecuteOps(ExecutorRequest{Ops: tc.ops})
			if resp.Ok {
				t.Fatalf("the batch was accepted")
			}
			if !strings.Contains(resp.Error, tc.want) {
				t.Fatalf("the error does not say what was refused (%s): %s", tc.want, resp.Error)
			}
			// "nothing applied" has to be literally true, including for the
			// batch whose first op was fine: a plan that gets its Wi-Fi
			// change applied and its sabotage refused is worse than useless.
			if got := calls(); got != "" {
				t.Fatalf("something ran before the batch was refused: %q", got)
			}
		})
	}
}

// TestTheRemoteBatchStillDoesItsJob: the policy is worth nothing if it breaks
// the orchestrator. These are the ops NetPulse actually sends, taken from its
// scenarios (wireless/network/firewall/dhcp/sqm/ddns/usteer/dawn, and
// reloading network and firewall on nearly every plan).
func TestTheRemoteBatchStillDoesItsJob(t *testing.T) {
	for _, tc := range []struct {
		name string
		op   executor.Op
	}{
		{"wifi channel", executor.Op{Kind: "uci_set", Args: []string{"wireless.radio0.channel", "6"}}},
		{"mobility domain", executor.Op{Kind: "uci_set", Args: []string{"wireless.default_radio0.mobility_domain", "4f57"}}},
		{"lan address", executor.Op{Kind: "uci_set", Args: []string{"network.lan.ipaddr", "192.168.1.1"}}},
		{"firewall zone", executor.Op{Kind: "uci_set", Args: []string{"firewall.@zone[0].input", "ACCEPT"}}},
		{"dhcp range", executor.Op{Kind: "uci_set", Args: []string{"dhcp.lan.start", "100"}}},
		{"sqm", executor.Op{Kind: "uci_set", Args: []string{"sqm.eth1.enabled", "1"}}},
		{"dawn", executor.Op{Kind: "uci_set", Args: []string{"dawn.global.kicking", "1"}}},
		{"usteer", executor.Op{Kind: "uci_set", Args: []string{"usteer.@usteer[0].roam_kick_delay", "100"}}},
		{"ddns", executor.Op{Kind: "uci_set", Args: []string{"ddns.myddns.enabled", "1"}}},
		{"reload the network", executor.Op{Kind: "service", Args: []string{"network", "reload"}}},
		{"reload the firewall", executor.Op{Kind: "service", Args: []string{"firewall", "reload"}}},
		{"restart dnsmasq", executor.Op{Kind: "service", Args: []string{"dnsmasq", "restart"}}},
		{"stop dawn", executor.Op{Kind: "service", Args: []string{"dawn", "stop"}}},
		{"disable ddns", executor.Op{Kind: "service", Args: []string{"ddns", "disable"}}},
		{"stop adguard", executor.Op{Kind: "service", Args: []string{"adguardhome", "stop"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			internal, ok, err := translateExecutorOp(tc.op)
			if err != nil || !ok {
				t.Fatalf("translate: %v (ok=%v)", err, ok)
			}
			if err := checkRemoteOpPolicy(internal); err != nil {
				t.Fatalf("the policy refuses an op the orchestrator sends: %v", err)
			}
		})
	}
}

// TestARemoteBatchLeavesSomethingToUndoItWith: before this, a batch wrote to
// flash and the History page showed nothing at all, so a change nobody in the
// house made by hand had no entry and no way back.
func TestARemoteBatchLeavesSomethingToUndoItWith(t *testing.T) {
	t.Cleanup(SetChangesDirForTest(t.TempDir()))
	calls := fakeUCIOK(t)

	resp := ExecuteOps(ExecutorRequest{Ops: []executor.Op{
		{Kind: "uci_set", Args: []string{"wireless.radio0.channel", "6"}},
		{Kind: "uci_commit", Args: []string{"wireless"}},
	}})
	if !resp.Ok {
		t.Fatalf("the batch failed: %s", resp.Error)
	}
	if got := calls(); !strings.HasPrefix(got, "export wireless|") {
		t.Fatalf("the snapshot was not taken before the write: %q", got)
	}

	journal := ListChanges()
	if len(journal.Changes) != 1 {
		t.Fatalf("the remote batch left %d journal entries, want 1", len(journal.Changes))
	}
	entry := journal.Changes[0]
	if len(entry.Configs) != 1 || entry.Configs[0] != "wireless" {
		t.Fatalf("the entry names %v, want [wireless]", entry.Configs)
	}
	// The snapshot has to be retrievable, or the entry is a promise the
	// journal cannot keep.
	snaps, reloads, err := PrepareUndo(entry.ID)
	if err != nil {
		t.Fatalf("the entry cannot be undone: %v", err)
	}
	if _, ok := snaps["wireless"]; !ok {
		t.Fatalf("no snapshot of wireless in the entry: %v", snaps)
	}
	if len(reloads) != 1 || reloads[0] != "wireless" {
		t.Fatalf("the entry reloads %v, want [wireless]", reloads)
	}
}

// fakeUCIOK is fakeUCIBatch without the failing commit: it answers a snapshot
// to export and succeeds at everything.
func fakeUCIOK(t *testing.T) func() string {
	t.Helper()
	dir := t.TempDir()
	log := filepath.Join(dir, "uci.log")
	script := "#!/bin/sh\necho \"$*\" >> " + log + "\n" +
		"case \"$1\" in export) echo \"config wifi-device 'radio0'\";; esac\nexit 0\n"
	if err := os.WriteFile(filepath.Join(dir, "uci"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return func() string {
		b, _ := os.ReadFile(log)
		return strings.Join(strings.Fields(strings.ReplaceAll(string(b), "\n", "|")), " ")
	}
}
