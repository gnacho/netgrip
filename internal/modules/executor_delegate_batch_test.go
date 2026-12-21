package modules

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gnacho/netgrip/internal/executor"
)

// fakeUCIBatch puts a uci on PATH that logs its argv and fails on commit.
func fakeUCIBatch(t *testing.T) func() string {
	t.Helper()
	dir := t.TempDir()
	log := filepath.Join(dir, "uci.log")
	script := "#!/bin/sh\necho \"$*\" >> " + log + "\ncase \"$1\" in commit) echo 'uci: I/O error' >&2; exit 1;; esac\nexit 0\n"
	if err := os.WriteFile(filepath.Join(dir, "uci"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return func() string {
		b, _ := os.ReadFile(log)
		return strings.Join(strings.Fields(strings.ReplaceAll(string(b), "\n", "|")), " ")
	}
}

func TestExecuteOpsRejectsBatchBeforeRunning(t *testing.T) {
	calls := fakeUCIBatch(t)
	resp := ExecuteOps(ExecutorRequest{Ops: []executor.Op{
		{Kind: "uci_set", Args: []string{"network.wan.proto", "dhcp"}},
		{Kind: "service", Args: []string{"network", "explode"}},
	}})
	if resp.Ok {
		t.Fatal("a batch with an invalid op must be rejected")
	}
	if got := calls(); got != "" {
		t.Fatalf("nothing may run for a rejected batch, got %q", got)
	}
}

func TestExecuteOpsDropsStagedOnFailure(t *testing.T) {
	calls := fakeUCIBatch(t)
	resp := ExecuteOps(ExecutorRequest{Ops: []executor.Op{
		{Kind: "uci_set", Args: []string{"network.wan.proto", "dhcp"}},
		{Kind: "uci_commit", Args: []string{"network"}},
	}})
	if resp.Ok {
		t.Fatal("the failing commit must be reported")
	}
	// The export at the front is the snapshot the batch is recorded against,
	// so a remote change can be undone from the panel (#1329). It has to come
	// before the first write or it would capture the change itself.
	if got, want := calls(), "export network|set network.wan.proto=dhcp|commit network|revert network|"; got != want {
		t.Fatalf("uci calls = %q, want %q", got, want)
	}
}
