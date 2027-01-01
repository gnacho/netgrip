package modules

import (
	"strings"
	"testing"

	"github.com/gnacho/netgrip/internal/executor"
)

// "Rolled back" is only true when the old settings could be written again.
func TestWGApplyReportsWhetherTheRollbackWorked(t *testing.T) {
	for _, c := range []struct {
		name    string
		failing []string
		want    string
	}{
		{"restored", nil, "previous settings restored"},
		{"network not restored", []string{"import network"}, "rollback incomplete"},
		{"firewall not restored", []string{"import firewall"}, "rollback incomplete"},
	} {
		t.Run(c.name, func(t *testing.T) {
			imported := fakeUCIRestore(t, c.failing...)
			oldRun := execRun
			t.Cleanup(func() { execRun = oldRun })
			reloads := 0
			execRun = func(executor.Op) error { reloads++; return nil }

			rolledBack, err := wgApply(nil, "package network\n", "package firewall\n", func() bool { return false })
			if !rolledBack || err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("rolledBack=%v err=%v, want %q", rolledBack, err, c.want)
			}
			if reloads != 2 {
				t.Errorf("%d services reloaded, want network and firewall whatever failed", reloads)
			}
			if len(c.failing) == 0 && imported("network") == "" {
				t.Error("network was not restored")
			}
		})
	}
}
