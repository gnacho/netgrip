package server

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gnacho/netgrip/internal/modules"
)

// TestASecondChangeDoesNotMakeTheFirstPermanent is the bug #1326 is about.
// The old armConfirm dropped the pending window and kept its change, on the
// reasoning that a second change proves the operator is still connected. The
// second window's snapshots were taken after the first change was already on
// the router, so reverting them restored the first change rather than undoing
// it: a change nobody confirmed became permanent.
func TestASecondChangeDoesNotMakeTheFirstPermanent(t *testing.T) {
	pendingTestbed(t)
	logPath, importDir := fakeUCI(t)
	s := &Server{}

	// Where the router started.
	original := "config interface 'lan'\n\toption ipaddr '192.168.1.1'\n"
	// What a snapshot taken after the first change would see.
	afterFirst := "config interface 'lan'\n\toption ipaddr '192.168.5.1'\n"

	s.armConfirmSnapshots(map[string]string{"network": original}, []string{"network"}, time.Minute)
	second, _ := s.armConfirmSnapshots(map[string]string{"network": afterFirst}, []string{"network"}, time.Minute)

	if !s.revertConfirm(second) {
		t.Fatal("the second window could not be reverted")
	}

	restored, err := os.ReadFile(filepath.Join(importDir, "network"))
	if err != nil {
		t.Fatalf("nothing was imported: %v", err)
	}
	if string(restored) != original {
		t.Fatalf("the revert restored:\n%s\nwant the state from before the first change:\n%s",
			restored, original)
	}
	// The revert still has to go through uci revert first, or the staged
	// delta of the displaced change survives the import (#1323).
	if calls := readCalls(t, logPath); !strings.Contains(calls, "revert network") {
		t.Fatalf("no uci revert before the import: %q", calls)
	}
}

// The window written to flash has to carry the chain too, or a panel that
// dies mid-chain comes back with a watchdog that restores the wrong state.
func TestTheChainReachesTheMarkerOnFlash(t *testing.T) {
	pendingTestbed(t)
	fakeUCI(t)
	s := &Server{}

	s.armConfirmSnapshots(map[string]string{"network": "original\n"}, []string{"network"}, time.Minute)
	s.armConfirmSnapshots(map[string]string{"wireless": "wifi-after-first\n"}, []string{"wireless"}, time.Minute)

	p, ok := readApplyPending()
	if !ok {
		t.Fatal("no marker on flash")
	}
	if len(p.Blobs) != 2 {
		t.Fatalf("the marker carries %v, want both configs", p.Blobs)
	}
	if len(p.Reloads) != 2 || p.Reloads[0] != "network" || p.Reloads[1] != "wireless" {
		t.Fatalf("the marker reloads %v, want both", p.Reloads)
	}
	blob, err := os.ReadFile(modules.SnapshotBlobPath(p.Blobs["network"]))
	if err != nil {
		t.Fatalf("the first config is not recoverable from the marker: %v", err)
	}
	if string(blob) != "original\n" {
		t.Fatalf("the marker holds %q for network, want the original", blob)
	}
}

// The closure form is what the tests use and it has the same hole: displacing
// a window must not throw away its revert.
func TestDisplacingAClosureWindowStillUndoesBoth(t *testing.T) {
	pendingTestbed(t)
	s := &Server{}

	var order []string
	s.armConfirm(func() error { order = append(order, "first"); return nil }, time.Minute)
	second, _ := s.armConfirm(func() error { order = append(order, "second"); return nil }, time.Minute)

	if !s.revertConfirm(second) {
		t.Fatal("the second window could not be reverted")
	}
	if len(order) != 2 || order[0] != "second" || order[1] != "first" {
		t.Fatalf("reverts ran %v, want the newest undone first", order)
	}
}

// A kept window is kept: chaining must not resurrect a change the operator
// already accepted.
func TestKeepingAWindowEndsTheChain(t *testing.T) {
	pendingTestbed(t)
	fakeUCI(t)
	s := &Server{}

	first, _ := s.armConfirmSnapshots(map[string]string{"network": "original\n"}, []string{"network"}, time.Minute)
	if !s.keepConfirm(first) {
		t.Fatal("the first window could not be kept")
	}
	s.armConfirmSnapshots(map[string]string{"network": "after-the-kept-one\n"}, []string{"network"}, time.Minute)

	p, ok := readApplyPending()
	if !ok {
		t.Fatal("no marker for the second window")
	}
	blob, err := os.ReadFile(modules.SnapshotBlobPath(p.Blobs["network"]))
	if err != nil {
		t.Fatal(err)
	}
	if string(blob) != "after-the-kept-one\n" {
		t.Fatalf("the second window restores %q, want the state the operator accepted", blob)
	}
}

// TestTwoApplesDoNotInterleave covers the second half of #1326: confirmMu
// only guarded the entry, so snapshot, write and arm were not atomic. The
// gate is wired on the risky routes, which is what this asserts through a
// real one.
func TestTwoApplesDoNotInterleave(t *testing.T) {
	old := applyGateWait
	applyGateWait = 50 * time.Millisecond
	t.Cleanup(func() { applyGateWait = old })

	s := New("http://127.0.0.1/ubus", "test", false, "", 8090)
	// Hold the gate as an apply in flight would.
	s.applyGate <- struct{}{}
	t.Cleanup(func() { <-s.applyGate })

	rec := authedRequest(t, s, http.MethodPost, "/api/wifi", `{"ssid":"x"}`)
	if rec.Code != http.StatusConflict {
		t.Fatalf("a second apply = %d, want 409 while one is in flight: %s",
			rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "another change is being applied") {
		t.Fatalf("the refusal does not say why: %s", rec.Body.String())
	}
}

// Keep and revert stay outside the gate on purpose: an operator confirming
// must not queue behind an apply, or the window can expire while their click
// waits.
func TestConfirmingIsNotBlockedByAnApplyInFlight(t *testing.T) {
	pendingTestbed(t)
	old := applyGateWait
	applyGateWait = 50 * time.Millisecond
	t.Cleanup(func() { applyGateWait = old })

	s := New("http://127.0.0.1/ubus", "test", false, "", 8090)
	id, _ := s.armConfirm(func() error { return nil }, time.Minute)
	s.applyGate <- struct{}{}
	t.Cleanup(func() { <-s.applyGate })

	done := make(chan int, 1)
	go func() {
		rec := authedRequest(t, s, http.MethodPost, "/api/config/confirm", `{"id":"`+id+`"}`)
		done <- rec.Code
	}()
	select {
	case code := <-done:
		if code != http.StatusOK && code != http.StatusNoContent {
			t.Fatalf("keep answered %d with an apply in flight", code)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("keep is queued behind the apply gate")
	}
}

// TestArmingRoutesTakeTheApplyGate walks every route that arms a confirm window
// and holds the gate as an apply in flight would. Each one has to answer 409
// rather than snapshot and write over the apply that holds it. A new arming
// route added without the gate fails here instead of in the field (#1597).
func TestArmingRoutesTakeTheApplyGate(t *testing.T) {
	old := applyGateWait
	applyGateWait = 50 * time.Millisecond
	t.Cleanup(func() { applyGateWait = old })

	cases := []struct {
		name   string
		method string
		path   string
		body   string
	}{
		{"mode", http.MethodPost, "/api/mode", `{"target":"router","confirm":true}`},
		{"mode apply", http.MethodPost, "/api/mode/apply", `{"target":"router","confirm":true}`},
		{"sqm", http.MethodPost, "/api/sqm", `{"enabled":true,"confirm":true}`},
		{"usteer config", http.MethodPost, "/api/usteer/config", `{"confirm":true}`},
		{"ports mac", http.MethodPost, "/api/ports/mac", `{"port":"lan1","mac":"00:11:22:33:44:55","confirm":true}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := New("http://127.0.0.1/ubus", "test", false, "", 8090)
			s.applyGate <- struct{}{}
			t.Cleanup(func() { <-s.applyGate })

			rec := authedRequest(t, s, c.method, c.path, c.body)
			if rec.Code != http.StatusConflict {
				t.Fatalf("%s %s = %d, want 409 while an apply holds the gate: %s",
					c.method, c.path, rec.Code, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), "another change is being applied") {
				t.Fatalf("the refusal does not say why: %s", rec.Body.String())
			}
		})
	}
}

// A request the caller gave up on must not hold the gate, or one abandoned
// apply locks every later one out for as long as the wait lasts.
func TestAnAbandonedRequestReleasesTheGate(t *testing.T) {
	s := New("http://127.0.0.1/ubus", "test", false, "", 8090)
	started := make(chan struct{})
	release := make(chan struct{})
	h := s.oneApplyAtATime(func(http.ResponseWriter, *http.Request) {
		close(started)
		<-release
	})

	go h(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/x", nil))
	<-started
	close(release)
	// The handler returned, so the gate has to be free for the next one.
	deadline := time.Now().Add(time.Second)
	for {
		select {
		case s.applyGate <- struct{}{}:
			<-s.applyGate
			return
		default:
			if time.Now().After(deadline) {
				t.Fatal("the gate was never released")
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
}
