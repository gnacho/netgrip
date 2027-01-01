package modules

import (
	"errors"
	"strings"
	"testing"
)

// A change that fails and cannot be undone must not be reported as rolled
// back: the router is left with half of it.
func TestFailedUndoIsNotReportedAsRolledBack(t *testing.T) {
	old := serviceEnabledFn
	serviceEnabledFn = func(string) bool { return true }
	t.Cleanup(func() { serviceEnabledFn = old })

	const mac = "02:00:00:00:00:01"
	changes := map[string]func() (bool, error){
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
	for name, change := range changes {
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
