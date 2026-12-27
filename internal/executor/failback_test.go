package executor

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeUCILog installs a fake uci that appends its argv to a log file and runs
// body afterwards; it returns a reader for the log.
func fakeUCILog(t *testing.T, body string) func() []string {
	t.Helper()
	log := filepath.Join(t.TempDir(), "uci.log")
	fakeUCI(t, `echo "$*" >> `+log+"\n"+body)
	return func() []string {
		b, err := os.ReadFile(log)
		if err != nil {
			return nil
		}
		return strings.Split(strings.TrimSpace(string(b)), "\n")
	}
}

// An invalid op anywhere in the batch must stop it before the first op runs,
// so nothing is left staged.
func TestApplyValidatesWholeBatchFirst(t *testing.T) {
	calls := fakeUCILog(t, "exit 0\n")
	err := Apply([]Op{
		{Kind: "uci_set", Args: []string{"network.wan.proto", "static"}},
		{Kind: "uci_set", Args: []string{"network.wan.mtu", "1500;reboot"}},
		{Kind: "uci_commit", Args: []string{"network"}},
	}, nil)
	if err == nil {
		t.Fatal("a batch with an invalid op must be rejected")
	}
	if got := calls(); len(got) != 0 {
		t.Fatalf("no uci call may run for a rejected batch, got %q", got)
	}
}

// A failure halfway must drop what the earlier ops staged, before the
// rollback ops run.
func TestApplyRevertsStagedOnFailure(t *testing.T) {
	calls := fakeUCILog(t, `case "$1" in commit) echo "uci: I/O error" >&2; exit 1;; esac
exit 0
`)
	err := Apply([]Op{
		{Kind: "uci_set", Args: []string{"network.wan.proto", "static"}},
		{Kind: "uci_set", Args: []string{"firewall.@zone[1].masq", "1"}},
		{Kind: "uci_commit", Args: []string{"network"}},
	}, nil)
	if err == nil {
		t.Fatal("the failing commit must be reported")
	}
	got := strings.Join(calls(), "|")
	want := "set network.wan.proto=static|set firewall.@zone[1].masq=1|commit network|revert network|revert firewall"
	if got != want {
		t.Fatalf("uci calls = %q, want %q", got, want)
	}
}

// Restore must drop staged deltas before importing, or the commit that
// follows the import merges them back on top of the snapshot.
func TestRestoreRevertsBeforeImport(t *testing.T) {
	calls := fakeUCILog(t, "cat >/dev/null; exit 0\n")
	if err := Restore("network", "config interface 'lan'\n"); err != nil {
		t.Fatal(err)
	}
	got := strings.Join(calls(), "|")
	if want := "revert network|import network|commit network"; got != want {
		t.Fatalf("uci calls = %q, want %q", got, want)
	}
}

// A Restore that could not drop the staged changes still imports and commits.
// Its error has to say so in a way a caller can test, or a config that is
// back gets reported as one that is not.
func TestRestoreMarksStagedNotDropped(t *testing.T) {
	calls := fakeUCILog(t, `case "$1" in revert) echo "uci: Entry not found" >&2; exit 1;; esac
cat >/dev/null; exit 0
`)
	err := Restore("sqm", "config queue 'eth1'\n")
	if got, want := strings.Join(calls(), "|"), "revert sqm|import sqm|commit sqm"; got != want {
		t.Fatalf("uci calls = %q, want %q", got, want)
	}
	if !errors.Is(err, ErrStagedNotDropped) {
		t.Fatalf("the config was restored: the error must wrap ErrStagedNotDropped, got %v", err)
	}
	if want := "restore sqm applied, but staged changes could not be dropped first: "; !strings.HasPrefix(err.Error(), want) {
		t.Fatalf("error = %q, want it to start with %q", err, want)
	}
}

// The mark is only for a restore that went through.
func TestRestoreFailureIsNotMarkedAsRestored(t *testing.T) {
	for _, failing := range []string{"import", "commit"} {
		fakeUCILog(t, `case "$1" in revert|`+failing+`) echo "uci: I/O error" >&2; exit 1;; esac
cat >/dev/null; exit 0
`)
		err := Restore("sqm", "config queue 'eth1'\n")
		if err == nil {
			t.Fatalf("a failing %s must be reported", failing)
		}
		if errors.Is(err, ErrStagedNotDropped) {
			t.Fatalf("%s failed, so the config is not restored, got %v", failing, err)
		}
	}
}

func TestStagedConfigs(t *testing.T) {
	got := stagedConfigs([]Op{
		{Kind: "uci_set", Args: []string{"network.lan.ipaddr", "10.0.0.1"}},
		{Kind: "initd", Args: []string{"network", "reload"}},
		{Kind: "uci_delete", Args: []string{"wireless.default_radio0.hidden"}},
		{Kind: "uci_add_list", Args: []string{"network.lan.dns", "1.1.1.1"}},
		{Kind: "uci_commit", Args: []string{"dhcp"}},
	})
	if strings.Join(got, ",") != "network,wireless" {
		t.Fatalf("stagedConfigs = %v", got)
	}
}

func TestValidateUCIRevert(t *testing.T) {
	if err := Validate(Op{Kind: "uci_revert", Args: []string{"network"}}); err != nil {
		t.Fatalf("valid uci_revert rejected: %v", err)
	}
	for _, args := range [][]string{nil, {"network.lan"}, {"net work"}, {"a", "b"}} {
		if err := Validate(Op{Kind: "uci_revert", Args: args}); err == nil {
			t.Fatalf("uci_revert %v should be rejected", args)
		}
	}
}
