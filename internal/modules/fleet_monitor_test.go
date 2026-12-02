package modules

import (
	"net"
	"path/filepath"
	"strings"
	"testing"
)

// resetFleetMonitor clears the in-memory state and captures alerts, so each
// test starts from "nothing seen yet" like a fresh panel.
func resetFleetMonitor(t *testing.T) *[]string {
	t.Helper()
	alerts := &[]string{}
	fleetMonitorMu.Lock()
	fleetMonitorNodes = map[string]FleetMonitorNode{}
	fleetMonitorChecked = 0
	fleetMonitorMu.Unlock()
	fleetMonitorStatePath = filepath.Join(t.TempDir(), "fleet-monitor.json")
	oldNotify := fleetNotify
	fleetNotify = func(_, telegram, _ string, _ bool) { *alerts = append(*alerts, telegram) }
	t.Cleanup(func() { fleetNotify = oldNotify })
	return alerts
}

// listen starts a TCP listener that looks like a panel for the monitor.
func listen(t *testing.T, addr string) net.Listener {
	t.Helper()
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatalf("listen %s: %v", addr, err)
	}
	return ln
}

func TestFleetMonitorDoesNotAlertOnTheFirstObservation(t *testing.T) {
	alerts := resetFleetMonitor(t)
	ln := listen(t, "127.0.0.1:0")
	defer ln.Close()
	seedFleet(t, []FleetNode{{ID: "a", Name: "rt1", Address: ln.Addr().String()}})

	state := CheckFleetReachability()

	if len(state.Nodes) != 1 || !state.Nodes[0].Online {
		t.Fatalf("state = %+v", state)
	}
	if len(*alerts) != 0 {
		t.Fatalf("first observation alerted: %v", *alerts)
	}
}

func TestFleetMonitorAlertsOnceWhenANodeGoesDownAndOnceWhenItReturns(t *testing.T) {
	alerts := resetFleetMonitor(t)
	ln := listen(t, "127.0.0.1:0")
	addr := ln.Addr().String()
	seedFleet(t, []FleetNode{{ID: "a", Name: "rt1", Address: addr}})

	CheckFleetReachability() // baseline online
	ln.Close()

	state := CheckFleetReachability()
	if state.Nodes[0].Online {
		t.Fatal("a closed port still reads as online")
	}
	if len(*alerts) != 1 || !strings.Contains((*alerts)[0], "no responde") {
		t.Fatalf("alerts = %v", *alerts)
	}

	// Still down: no second alert.
	CheckFleetReachability()
	if len(*alerts) != 1 {
		t.Fatalf("a node that stays down alerted again: %v", *alerts)
	}

	// Back up on the same port.
	back := listen(t, addr)
	defer back.Close()
	state = CheckFleetReachability()
	if !state.Nodes[0].Online {
		t.Fatal("the node did not come back")
	}
	if len(*alerts) != 2 || !strings.Contains((*alerts)[1], "vuelve a responder") {
		t.Fatalf("alerts = %v", *alerts)
	}
}

func TestFleetMonitorDoesNotAlertForANodeThatWasAlreadyDown(t *testing.T) {
	alerts := resetFleetMonitor(t)
	// A port nobody listens on, closed immediately.
	ln := listen(t, "127.0.0.1:0")
	addr := ln.Addr().String()
	ln.Close()
	seedFleet(t, []FleetNode{{ID: "a", Name: "rt1", Address: addr}})

	CheckFleetReachability()
	CheckFleetReachability()

	if len(*alerts) != 0 {
		t.Fatalf("a node that was down from the start alerted: %v", *alerts)
	}
}

func TestFleetMonitorForgetsRemovedNodes(t *testing.T) {
	resetFleetMonitor(t)
	ln := listen(t, "127.0.0.1:0")
	defer ln.Close()
	seedFleet(t, []FleetNode{{ID: "a", Name: "rt1", Address: ln.Addr().String()}})
	CheckFleetReachability()

	// The node leaves the fleet.
	seedFleet(t, nil)
	state := CheckFleetReachability()
	if len(state.Nodes) != 0 {
		t.Fatalf("a removed node is still monitored: %+v", state.Nodes)
	}
}
