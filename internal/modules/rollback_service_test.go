package modules

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gnacho/netgrip/internal/executor"
)

// fakeService stands in for the service a change touches. The failed change
// leaves it the other way round, as a stop or a start before the error would.
type fakeService struct {
	running, stuck bool
	queue          string
	boot           string
}

func (s *fakeService) set(t *testing.T, running bool) {
	t.Helper()
	s.running = running
	if !running {
		_ = os.Remove(s.queue)
	} else if err := os.WriteFile(s.queue, nil, 0o644); err != nil {
		t.Fatal(err)
	}
}

func newFakeService(t *testing.T, enabled, running bool) *fakeService {
	t.Helper()
	dir := t.TempDir()
	for name, script := range map[string]string{
		"init": "exit 0",
		"apk":  "exit 0",
		"ubus": `[ "$2 $3" = "network.interface dump" ] || exit 4
echo '{"interface":[{"interface":"wan","up":true,"l3_device":"eth1","device":"eth1","route":[{"target":"0.0.0.0","mask":0}]}]}'`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	s := &fakeService{queue: filepath.Join(dir, "wan.state")}
	s.set(t, running)

	oldUpnp, oldBanip, oldTravelmate, oldSqm := upnpInitd, banipInitd, travelmateInit, sqmStateDir
	oldEnabled, oldRunning, oldSettle, oldRun := serviceEnabledFn, serviceRunningFn, serviceSettle, execRun
	t.Cleanup(func() {
		upnpInitd, banipInitd, travelmateInit, sqmStateDir = oldUpnp, oldBanip, oldTravelmate, oldSqm
		serviceEnabledFn, serviceRunningFn, serviceSettle, execRun = oldEnabled, oldRunning, oldSettle, oldRun
	})
	init := filepath.Join(dir, "init")
	upnpInitd, banipInitd, travelmateInit, sqmStateDir = init, init, init, dir
	serviceEnabledFn = func(string) bool { return enabled }
	serviceRunningFn = func(string) bool { return s.running }
	serviceSettle = 0
	execRun = func(op executor.Op) error {
		if op.Kind != "initd" {
			return nil
		}
		switch action := op.Args[1]; action {
		case "enable", "disable":
			s.boot = action
			s.set(t, !running)
		default:
			if !s.stuck {
				s.set(t, action != "stop")
			}
		}
		return nil
	}
	return s
}

// serviceChanges are the changes to a service that fail when uci rejects every
// "set" and "delete".
func serviceChanges() map[string]func() (bool, error) {
	return map[string]func() (bool, error){
		"sqm": func() (bool, error) {
			_, rolledBack, err := SetSQM(SQMConfig{Enabled: true, Download: "1000", Upload: "1000"})
			return rolledBack, err
		},
		"snmp": func() (bool, error) {
			_, rolledBack, err := SetSNMP(SNMPRequest{Enabled: true, CommunityRO: "office"})
			return rolledBack, err
		},
		"repeater": func() (bool, error) {
			_, rolledBack, err := SetRepeaterEnabled(true)
			return rolledBack, err
		},
		"upnp on": func() (bool, error) {
			_, rolledBack, err := UpnpAction("enable")
			return rolledBack, err
		},
		"upnp off": func() (bool, error) {
			_, rolledBack, err := UpnpAction("disable")
			return rolledBack, err
		},
		"upnp rule delete": func() (bool, error) {
			_, rolledBack, err := SetUpnpRule(false, UpnpRuleConfig{}, upnpRulePrefix+"1")
			return rolledBack, err
		},
		"banip on": func() (bool, error) {
			_, rolledBack, err := BanipAction("enable")
			return rolledBack, err
		},
		"banip off": func() (bool, error) {
			_, rolledBack, err := BanipAction("disable")
			return rolledBack, err
		},
	}
}

func TestFailedChangeLeavesTheServiceAsItWas(t *testing.T) {
	for name, change := range serviceChanges() {
		for _, running := range []bool{true, false} {
			t.Run(name+map[bool]string{true: " running", false: " stopped"}[running], func(t *testing.T) {
				fakeUCIRestore(t, "set *", "delete *")
				s := newFakeService(t, running, running)
				rolledBack, err := change()
				if !rolledBack || err == nil || strings.Contains(err.Error(), "not reloaded") {
					t.Errorf("rolledBack = %v, err = %v, want a clean rollback", rolledBack, err)
				}
				if s.running != running {
					t.Errorf("running = %v, want it as before: %v", s.running, running)
				}
				if want := map[bool]string{true: "enable", false: "disable"}[running]; s.boot != want {
					t.Errorf("start at boot = %q, want %q", s.boot, want)
				}
			})
		}
	}
}

// The init script says yes to a start that brings nothing up.
func TestServiceThatDoesNotComeBackIsReported(t *testing.T) {
	for name, change := range serviceChanges() {
		for running, want := range map[bool]string{true: "did not start again", false: "is still running"} {
			t.Run(name+" "+want, func(t *testing.T) {
				fakeUCIRestore(t, "set *", "delete *")
				newFakeService(t, running, running).stuck = true
				rolledBack, err := change()
				if rolledBack || err == nil || !strings.Contains(err.Error(), want) {
					t.Errorf("rolledBack = %v, err = %v, want %q", rolledBack, err, want)
				}
			})
		}
	}
}

// With two queues, one of them is not enough.
func TestSQMIsBackWhenEveryQueueIs(t *testing.T) {
	s := newFakeService(t, true, true)
	other := filepath.Join(filepath.Dir(s.queue), "lan.state")
	if err := os.WriteFile(other, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	was := noteSQM()
	if err := os.Remove(other); err != nil {
		t.Fatal(err)
	}
	if !was.running || was.isRunning() {
		t.Errorf("before = %v, with one queue missing = %v, want true and false", was.running, was.isRunning())
	}
}

// A service that ignores the action is undone from the saved state.
func TestActionWithoutEffectIsUndone(t *testing.T) {
	for name, verify := range map[string]func(func()) (bool, error){
		"upnp": func(undo func()) (bool, error) {
			_, rolledBack, err := upnpActionVerify("stop", true, undo)
			return rolledBack, err
		},
		"banip": func(undo func()) (bool, error) {
			_, rolledBack, err := banipActionVerify("stop", true, undo)
			return rolledBack, err
		},
	} {
		t.Run(name, func(t *testing.T) {
			fakeUCIRestore(t)
			newFakeService(t, true, true)
			undone := 0
			rolledBack, err := verify(func() { undone++ })
			if !rolledBack || err == nil || undone != 1 {
				t.Errorf("rolledBack = %v, err = %v, undone %d times", rolledBack, err, undone)
			}
		})
	}
}
