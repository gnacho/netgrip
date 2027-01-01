package modules

import (
	"errors"
	"strings"
	"testing"
)

// failingChanges are the changes that fail, and have to be undone, when uci
// rejects every "set".
func failingChanges() map[string]func() (bool, error) {
	const mac = "02:00:00:00:00:01"
	return map[string]func() (bool, error){
		"ipv6": func() (bool, error) {
			_, rolledBack, err := SetIPv6(true)
			return rolledBack, err
		},
		"wired client block": func() (bool, error) {
			_, rolledBack, err := setCableBlocked(mac, true, false)
			return rolledBack, err
		},
		"wifi schedule":     func() (bool, error) { return reconcileWifiSchedule("default_radio0", true) },
		"parental firewall": func() (bool, error) { return false, applyParentalCable(mac, true) },
		"panel address":     func() (bool, error) { return false, ApplyWebState(WebState{}) },
	}
}

// A change that fails and cannot be undone must not be reported as rolled
// back: the router is left with half of it.
func TestFailedUndoIsNotReportedAsRolledBack(t *testing.T) {
	old := serviceEnabledFn
	serviceEnabledFn = func(string) bool { return true }
	t.Cleanup(func() { serviceEnabledFn = old })

	for name, change := range failingChanges() {
		t.Run(name, func(t *testing.T) {
			fakeUCIRestore(t, "set *", "import *")
			rolledBack, err := change()
			if rolledBack {
				t.Error("reported as rolled back, but nothing was restored")
			}
			if err == nil || !strings.Contains(err.Error(), "rollback incomplete") {
				t.Errorf("error = %v, want it to say that the rollback is incomplete", err)
			}
		})
	}
}

func TestUndoneChangeIsReportedAsRolledBack(t *testing.T) {
	fakeUCIRestore(t, "set *")
	_, rolledBack, err := SetIPv6(true)
	if !rolledBack || err == nil || strings.Contains(err.Error(), "incomplete") {
		t.Fatalf("rolledBack = %v, err = %v, want a clean rollback", rolledBack, err)
	}
}

func TestUndoLogReport(t *testing.T) {
	undo := undoLog{err: errors.New("firewall: I/O error")}
	for cause, want := range map[string]string{
		"":                                     "rollback incomplete: firewall: I/O error",
		"no answer":                            "no answer; rollback incomplete: firewall: I/O error",
		"healthcheck failed, rolled back":      "healthcheck failed; rollback incomplete: firewall: I/O error",
		"no LAN; previous config restored":     "no LAN; rollback incomplete: firewall: I/O error",
		"no answer; configuration rolled back": "no answer; rollback incomplete: firewall: I/O error",
	} {
		rolledBack, err := true, error(nil)
		if cause != "" {
			err = errors.New(cause)
		}
		undo.report(&rolledBack, &err)
		if rolledBack || err == nil || err.Error() != want {
			t.Errorf("%q: rolledBack = %v, err = %v, want %q", cause, rolledBack, err, want)
		}
	}
}

func TestUndoLogTellsALostConfigFromAFailedReload(t *testing.T) {
	lost, reload := errors.New("firewall: I/O error"), errors.New("firewall reload: exit status 1")
	for want, undo := range map[string]undoLog{
		"no answer; previous settings restored, but the service was not reloaded: firewall reload: exit status 1": {reloadErr: reload},
		"no answer; rollback incomplete: firewall: I/O error\nfirewall reload: exit status 1":                     {err: lost, reloadErr: reload},
	} {
		rolledBack, err := true, errors.New("no answer, rolled back")
		undo.report(&rolledBack, &err)
		if rolledBack || err.Error() != want {
			t.Errorf("rolledBack = %v, err = %q, want %q", rolledBack, err, want)
		}
	}
}
