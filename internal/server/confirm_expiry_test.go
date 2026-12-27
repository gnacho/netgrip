package server

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
	"unsafe"
)

// expireDuringApply arms A, takes the gate as B would, and lets A run out. The
// channel is closed once the expiry of A is over.
func expireDuringApply(t *testing.T, s *Server) (idA string, done chan struct{}) {
	t.Helper()
	idA, _ = s.armConfirmSnapshots(map[string]string{"network": "original\n"}, []string{"network"}, time.Hour)
	s.applyGate <- struct{}{}
	s.confirmMu.Lock()
	s.confirm.expires = time.Now().Add(-time.Millisecond)
	s.confirmMu.Unlock()
	done = make(chan struct{})
	go func() {
		defer close(done)
		s.expireConfirm(idA)
	}()
	select {
	case <-done:
	case <-time.After(100 * time.Millisecond):
	}
	return idA, done
}

func waitExpiry(t *testing.T, done chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the expiry never finished")
	}
}

func restoredNetwork(t *testing.T, imports string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(imports, "network"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(b)
}

// The copy B took has A inside. If A goes back on its own meanwhile, undoing B
// brings A back with nobody having confirmed it.
func TestExpiryWaitsForTheChangeInProgress(t *testing.T) {
	pendingTestbed(t)
	_, imports := fakeUCI(t)
	s := &Server{applyGate: make(chan struct{}, 1)}

	_, done := expireDuringApply(t, s)
	if got := restoredNetwork(t, imports); got != "" {
		t.Errorf("the expiry wrote %q in the middle of another change", got)
	}
	idB, _ := s.armConfirmSnapshots(map[string]string{"network": "with A\n"}, []string{"network"}, time.Minute)
	s.releaseApplyGate()
	waitExpiry(t, done)

	if id, _, ok := s.confirmStatus(); !ok || id != idB {
		t.Fatal("the expiry of A closed the window of B")
	}
	if p, ok := readApplyPending(); !ok || p.ID != idB {
		t.Error("the expiry of A removed the marker of B")
	}
	if !s.revertConfirm(idB) {
		t.Fatal("the window of B could not be reverted")
	}
	if got := restoredNetwork(t, imports); got != "original\n" {
		t.Errorf("after undoing B the router has %q, want the state before A", got)
	}
}

// B may end without a window: it failed, or nobody asked for one.
func TestExpiryRunsOnceTheOtherChangeEnds(t *testing.T) {
	pendingTestbed(t)
	_, imports := fakeUCI(t)
	s := &Server{applyGate: make(chan struct{}, 1)}

	_, done := expireDuringApply(t, s)
	s.releaseApplyGate()
	waitExpiry(t, done)

	if got := restoredNetwork(t, imports); got != "original\n" {
		t.Errorf("the expired change left %q, want the state before it", got)
	}
	if _, _, ok := s.confirmStatus(); ok {
		t.Error("the expired window is still pending")
	}
	if len(s.applyGate) != 0 {
		t.Error("the expiry did not release the gate")
	}
}

// While the expiry waits the watchdog may have put the change back already, so
// a Keep that arrives late is refused, as it was when nothing had to wait.
func TestAnExpiredWindowCannotBeKeptWhileItWaits(t *testing.T) {
	pendingTestbed(t)
	_, imports := fakeUCI(t)
	s := &Server{applyGate: make(chan struct{}, 1)}

	idA, done := expireDuringApply(t, s)
	if s.keepConfirm(idA) {
		t.Error("a window past its deadline was kept")
	}
	s.releaseApplyGate()
	waitExpiry(t, done)
	if got := restoredNetwork(t, imports); got != "original\n" {
		t.Errorf("the expired change left %q, want the state before it", got)
	}
}

// The fleet change holds the gate while its own window is open.
func TestFleetUsteerPastItsOwnWindowIsNotReportedAsKept(t *testing.T) {
	b := newUsteerBench(t)
	done := make(chan struct{})
	expired := false
	b.keep = func(w http.ResponseWriter) {
		defer func() { _, _ = w.Write([]byte(`{"status":"kept"}`)) }()
		if expired {
			return // the member keeping the undo
		}
		expired = true
		b.s.confirmMu.Lock()
		id := b.s.confirm.id
		b.s.confirm.expires = time.Now().Add(-time.Millisecond)
		b.s.confirmMu.Unlock()
		go func() {
			defer close(done)
			b.s.expireConfirm(id)
		}()
	}
	_, report, body := b.apply(`["local","ap"]`)
	if report.OK || b.undone != 1 {
		t.Errorf("undone = %d, report = %s, want the fleet back", b.undone, body)
	}
	waitExpiry(t, done)
	if _, _, pending := b.s.confirmStatus(); pending || !b.reverted() {
		t.Errorf("pending = %v, reverted = %v, want this node back", pending, b.reverted())
	}
}

// stepped returns t as it would be had it been taken with the wall clock off by
// d: the wall reading moves and the monotonic one stays, which no function of
// the time package does. The wall seconds start at bit 30 of the first word.
func stepped(t *testing.T, at time.Time, d time.Duration) time.Time {
	t.Helper()
	left, wall := time.Until(at), at.Unix()
	*(*uint64)(unsafe.Pointer(&at)) += uint64(int64(d/time.Second)) << 30
	if at.Unix() != wall+int64(d/time.Second) || (left-time.Until(at)).Abs() > time.Second {
		t.Fatal("the layout of time.Time changed: this no longer steps the wall clock alone")
	}
	return at
}

func TestConfirmStatusCountsOnTheMonotonicClock(t *testing.T) {
	for _, tc := range []struct {
		name string
		step time.Duration
		left time.Duration
		want float64
	}{
		{"clock in step", 0, 20 * time.Second, 20},
		{"router set an hour ahead", -time.Hour, 20 * time.Second, 20},
		{"router set an hour back", time.Hour, 20 * time.Second, 20},
		{"the last fraction is not 0", 0, 500 * time.Millisecond, 1},
		{"past the deadline", 0, -5 * time.Second, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pendingTestbed(t)
			s := newTokenServer(t)
			s.armConfirm(func() error { return nil }, time.Hour)
			expires := stepped(t, time.Now().Add(tc.left), tc.step)
			s.confirmMu.Lock()
			s.confirm.expires = expires
			s.confirmMu.Unlock()

			rec := doAs(t, s, http.MethodGet, "/api/config/confirm", "", "")
			var got map[string]any
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			if got["remaining"] != tc.want {
				t.Errorf("remaining = %v, want %v", got["remaining"], tc.want)
			}
			if got["expires"] != float64(expires.Unix()) {
				t.Errorf("expires = %v, want %d: the mobile app reads it", got["expires"], expires.Unix())
			}
		})
	}
}
