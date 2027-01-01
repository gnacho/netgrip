package modules

import (
	"errors"
	"strings"
	"testing"

	"github.com/gnacho/netgrip/internal/executor"
)

// failReloads makes every command that follows a restore fail.
func failReloads(t *testing.T, err error) {
	t.Helper()
	old := execRun
	execRun = func(executor.Op) error { return err }
	t.Cleanup(func() { execRun = old })
}

// The config is back but the service still runs with the failed change: that
// is not a rollback, and the error has to tell it apart from a lost config.
func TestFailedReloadIsNotReportedAsRolledBack(t *testing.T) {
	old := serviceEnabledFn
	serviceEnabledFn = func(string) bool { return true }
	t.Cleanup(func() { serviceEnabledFn = old })

	for name, change := range failingChanges() {
		t.Run(name, func(t *testing.T) {
			fakeUCIRestore(t, "set *")
			failReloads(t, errors.New("no answer from the service"))
			rolledBack, err := change()
			if rolledBack {
				t.Error("reported as rolled back, but the service was not reloaded")
			}
			if err == nil || !strings.Contains(err.Error(), "previous settings restored, but the service was not reloaded: no answer from the service") {
				t.Errorf("error = %v, want it to say that the service was not reloaded", err)
			}
			if err != nil && strings.Contains(err.Error(), "rollback incomplete") {
				t.Errorf("error = %v, but the config was restored", err)
			}
		})
	}
}

// An access point has no firewall loaded, so its reload always fails.
func TestReloadOfADisabledFirewallIsNotAFailure(t *testing.T) {
	old := serviceEnabledFn
	serviceEnabledFn = func(string) bool { return false }
	t.Cleanup(func() { serviceEnabledFn = old })
	fakeUCIRestore(t, "set *")
	failReloads(t, errors.New("the firewall does not appear to be loaded"))

	err := applyParentalCable("02:00:00:00:00:01", true)
	if err == nil || strings.Contains(err.Error(), "not reloaded") {
		t.Errorf("error = %v, want only the one of the change", err)
	}
}

// A revert that fails does not stop the restore: the config is back.
func TestStagedLeftoversAreNotAFailedUndo(t *testing.T) {
	imported := fakeUCIRestore(t, "revert *")
	var undo undoLog
	undo.restore("network", "package network")
	rolledBack, err := true, error(nil)
	undo.report(&rolledBack, &err)
	if !rolledBack || err != nil || imported("network") == "" {
		t.Errorf("rolledBack = %v, err = %v, want a clean rollback", rolledBack, err)
	}
}

func TestSetHostsFileReportsAFailedReload(t *testing.T) {
	path := writeHostsFixture(t, hostsFixture)
	rolledBack, err := setHostsFile(path, "192.168.8.9", "printer", false, func() error {
		return errors.New("dnsmasq does not answer")
	})
	if rolledBack || err == nil || !strings.Contains(err.Error(), "the service was not reloaded") {
		t.Errorf("rolledBack = %v, err = %v, want the reload reported", rolledBack, err)
	}
	if got := readHostsFixture(t, path); got != hostsFixture {
		t.Errorf("the file was not put back:\n%s", got)
	}
}
