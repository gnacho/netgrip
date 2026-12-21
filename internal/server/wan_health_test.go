package server

import (
	"testing"
	"time"

	"github.com/gnacho/netgrip/internal/modules"
)

// A link that was already down before the change cannot be judged by being
// down after it. Auto-reverting on that would undo the change most likely to
// be fixing it (#1330).
func TestWANHealthWatchable(t *testing.T) {
	cases := []struct {
		name   string
		before modules.WANLink
		want   bool
	}{
		{"healthy before is watchable", modules.WANLink{Up: true, Carries: true}, true},
		{"down before is not", modules.WANLink{}, false},
		{"up but not carrying before is not", modules.WANLink{Up: true}, false},
		{"still coming up before is not", modules.WANLink{Pending: true}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := wanHealthWatchable(c.before); got != c.want {
				t.Fatalf("got %v, want %v", got, c.want)
			}
		})
	}
}

// Nothing in the watcher may revert: the window's own timer is the single
// revert path, and a second one racing it on the same snapshot is how a
// config ends up half restored (#1326). These tests arm a real window with a
// revert closure that records being called, and assert it never is.
func armWatchedWindow(t *testing.T, s *Server) (string, *int) {
	t.Helper()
	reverts := 0
	id, _ := s.armConfirm(func() error { reverts++; return nil }, time.Hour)
	return id, &reverts
}

func withLinkProbe(t *testing.T, links ...modules.WANLink) *int {
	t.Helper()
	calls := 0
	old := probeWANLink
	probeWANLink = func(string) modules.WANLink {
		link := links[min(calls, len(links)-1)]
		calls++
		return link
	}
	t.Cleanup(func() { probeWANLink = old })
	return &calls
}

func TestWatchWANHealthKeepsAHealthyLink(t *testing.T) {
	s := &Server{}
	id, reverts := armWatchedWindow(t, s)
	withLinkProbe(t, modules.WANLink{Up: true, Carries: true, Gateway: "10.0.0.1"})

	s.watchWANHealth(id, "wan", time.Now().Add(time.Hour))

	if _, _, ok := s.confirmStatus(); ok {
		t.Fatal("window still pending, want kept")
	}
	if *reverts != 0 {
		t.Fatalf("reverted %d times, want 0: the watcher must never revert", *reverts)
	}
}

// A link that comes up late is the PPPoE case. It must be kept when it
// finally answers, not at the first look.
func TestWatchWANHealthWaitsForALateLink(t *testing.T) {
	s := &Server{}
	id, reverts := armWatchedWindow(t, s)
	old := wanHealthPoll
	wanHealthPoll = time.Millisecond
	t.Cleanup(func() { wanHealthPoll = old })
	calls := withLinkProbe(t,
		modules.WANLink{Pending: true},
		modules.WANLink{Up: true},
		modules.WANLink{Up: true, Carries: true, Gateway: "10.0.0.1"},
	)

	s.watchWANHealth(id, "wan", time.Now().Add(time.Hour))

	if *calls < 3 {
		t.Fatalf("probed %d times, want at least 3", *calls)
	}
	if _, _, ok := s.confirmStatus(); ok {
		t.Fatal("window still pending, want kept")
	}
	if *reverts != 0 {
		t.Fatalf("reverted %d times, want 0", *reverts)
	}
}

// The deadline belongs to the window, not to the watcher: past it the watcher
// walks away and leaves the window exactly as it found it.
func TestWatchWANHealthLeavesTheWindowAloneAtTheDeadline(t *testing.T) {
	s := &Server{}
	id, reverts := armWatchedWindow(t, s)
	withLinkProbe(t, modules.WANLink{})

	s.watchWANHealth(id, "wan", time.Now().Add(-time.Second))

	gotID, _, ok := s.confirmStatus()
	if !ok || gotID != id {
		t.Fatalf("window gone (ok=%v id=%q), want it left pending for its own timer", ok, gotID)
	}
	if *reverts != 0 {
		t.Fatalf("reverted %d times, want 0", *reverts)
	}
}

// Somebody pressing Keep or Revert ends the watch: otherwise the watcher
// could keep a window that a later change installed under the same server.
func TestWatchWANHealthStopsWhenTheWindowIsGone(t *testing.T) {
	s := &Server{}
	id, _ := armWatchedWindow(t, s)
	s.keepConfirm(id)
	calls := withLinkProbe(t, modules.WANLink{Up: true, Carries: true})

	s.watchWANHealth(id, "wan", time.Now().Add(time.Hour))

	if *calls != 0 {
		t.Fatalf("probed %d times with no pending window, want 0", *calls)
	}
}

// A window that was displaced by another apply must not be kept by this
// watcher: the id it was armed for is not the one pending any more.
func TestWatchWANHealthDoesNotKeepSomebodyElsesWindow(t *testing.T) {
	s := &Server{}
	id, _ := armWatchedWindow(t, s)
	other, reverts := armWatchedWindow(t, s)
	if id == other {
		t.Fatal("the second arm reused the id, test proves nothing")
	}
	withLinkProbe(t, modules.WANLink{Up: true, Carries: true})

	s.watchWANHealth(id, "wan", time.Now().Add(time.Hour))

	gotID, _, ok := s.confirmStatus()
	if !ok || gotID != other {
		t.Fatalf("pending window is (ok=%v id=%q), want the second one kept pending", ok, gotID)
	}
	if *reverts != 0 {
		t.Fatalf("reverted %d times, want 0", *reverts)
	}
}
