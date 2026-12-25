package executor

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestDropInterruptedDiscardsAHalfAppliedBatch(t *testing.T) {
	configDir := statefulUCI(t, map[string]string{"network": fakeNetworkConfig})
	before, _ := os.ReadFile(filepath.Join(configDir, "network"))
	old := applyMarkerDir
	applyMarkerDir = t.TempDir()
	t.Cleanup(func() { applyMarkerDir = old })

	// The process dies after staging one change: the marker stays.
	markApplying([]string{"network"})
	if err := Run(Op{Kind: "uci_set", Args: []string{"network.lan.device", "br-lan.1"}}); err != nil {
		t.Fatal(err)
	}
	if got := DropInterrupted(); !slices.Equal(got, []string{"network"}) {
		t.Fatalf("dropped %v, want network", got)
	}
	if err := Run(Op{Kind: "uci_commit", Args: []string{"network"}}); err != nil {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(filepath.Join(configDir, "network"))
	if string(after) != string(before) || strings.Contains(string(after), "br-lan.1") {
		t.Fatalf("the half applied change was committed:\n%s", after)
	}

	// A batch that ends leaves nothing behind.
	if err := Apply([]Op{{Kind: "uci_set", Args: []string{"network.lan.device", "br0"}}}, nil); err != nil {
		t.Fatal(err)
	}
	if got := DropInterrupted(); len(got) != 0 {
		t.Fatalf("dropped %v after a finished batch", got)
	}
}
