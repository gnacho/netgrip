package server

import (
	"sync/atomic"
	"testing"
	"time"
)

func TestArmConfirmAutoRevertsAfterTimeout(t *testing.T) {
	s := &Server{}
	reverted := make(chan struct{}, 1)
	revert := func() error {
		reverted <- struct{}{}
		return nil
	}

	id, expires := s.armConfirm(revert, 20*time.Millisecond)
	if id == "" {
		t.Fatal("expected a non-empty confirm id")
	}
	if !expires.After(time.Now()) {
		t.Fatal("expected expires in the future")
	}

	select {
	case <-reverted:
	case <-time.After(2 * time.Second):
		t.Fatal("expected revert to fire after timeout")
	}

	if _, _, ok := s.confirmStatus(); ok {
		t.Fatal("expected confirm to be cleared after auto-revert")
	}
}

func TestKeepConfirmCancelsAutoRevert(t *testing.T) {
	s := &Server{}
	reverted := make(chan struct{}, 1)
	revert := func() error {
		reverted <- struct{}{}
		return nil
	}

	id, _ := s.armConfirm(revert, 20*time.Millisecond)
	if !s.keepConfirm(id) {
		t.Fatal("expected keep to find the pending confirm")
	}

	select {
	case <-reverted:
		t.Fatal("revert fired after keep, expected it to be cancelled")
	case <-time.After(80 * time.Millisecond):
	}

	if _, _, ok := s.confirmStatus(); ok {
		t.Fatal("expected confirm cleared after keep")
	}
}

func TestRevertConfirmRunsImmediately(t *testing.T) {
	s := &Server{}
	reverted := make(chan struct{}, 1)
	revert := func() error {
		reverted <- struct{}{}
		return nil
	}

	id, _ := s.armConfirm(revert, time.Minute)
	if !s.revertConfirm(id) {
		t.Fatal("expected revert to find the pending confirm")
	}
	select {
	case <-reverted:
	case <-time.After(time.Second):
		t.Fatal("expected revert to run immediately")
	}
}

func TestKeepUnknownConfirmReturnsFalse(t *testing.T) {
	s := &Server{}
	if s.keepConfirm("does-not-exist") {
		t.Fatal("keep on unknown id should return false")
	}
	if s.revertConfirm("does-not-exist") {
		t.Fatal("revert on unknown id should return false")
	}
}

func TestArmConfirmIsSingleFlight(t *testing.T) {
	s := &Server{}
	firstReverted := make(chan struct{}, 1)
	secondReverted := make(chan struct{}, 1)

	firstID, _ := s.armConfirm(func() error {
		firstReverted <- struct{}{}
		return nil
	}, time.Minute)
	secondID, _ := s.armConfirm(func() error {
		secondReverted <- struct{}{}
		return nil
	}, time.Minute)

	// Only the second confirm should remain active.
	id, _, ok := s.confirmStatus()
	if !ok || id != secondID {
		t.Fatalf("expected active confirm to be %q, got %q (ok=%v)", secondID, id, ok)
	}

	// The first confirm must have been finalised as kept, never reverted.
	select {
	case <-firstReverted:
		t.Fatal("first confirm reverted, expected it to be kept by single-flight")
	case <-time.After(30 * time.Millisecond):
	}

	// Reverting the second must not touch the first.
	if !s.revertConfirm(secondID) {
		t.Fatal("expected to revert the second confirm")
	}
	select {
	case <-secondReverted:
	case <-time.After(time.Second):
		t.Fatal("expected second confirm to revert")
	}
	_ = firstID
}

// A timer that belongs to an earlier window must not revert a newer one: the
// id is what tells them apart, and it is checked before the closure runs.
func TestAStaleTimerDoesNotRevertANewerWindow(t *testing.T) {
	s := New("", "test", false, "", 0)
	firstReverted := make(chan struct{}, 1)
	secondReverted := make(chan struct{}, 1)

	if _, _, ok := s.confirmStatus(); ok {
		t.Fatal("a fresh server already has a pending confirm")
	}
	s.armConfirm(func() error { firstReverted <- struct{}{}; return nil }, 20*time.Millisecond)
	id, _ := s.armConfirm(func() error { secondReverted <- struct{}{}; return nil }, 2*time.Second)
	// Left open, it expires in the middle of a later test.
	t.Cleanup(func() { s.keepConfirm(id) })

	select {
	case <-firstReverted:
		t.Fatal("the timer of the replaced window reverted the newer one")
	case <-time.After(120 * time.Millisecond):
	}
	if _, _, ok := s.confirmStatus(); !ok {
		t.Fatal("the newer window was dropped by the stale timer")
	}

	select {
	case <-secondReverted:
		t.Fatal("the newer window reverted before its own timeout")
	case <-time.After(20 * time.Millisecond):
	}
}

// Reverting and letting the timer expire are two paths to the same closure.
// It must run once: a second run would restore a snapshot twice, which is
// noise at best and a wrong restore at worst.
func TestTheRevertClosureRunsAtMostOnce(t *testing.T) {
	s := New("", "test", false, "", 0)
	var runs int32
	id, _ := s.armConfirm(func() error {
		atomic.AddInt32(&runs, 1)
		return nil
	}, 40*time.Millisecond)

	if !s.revertConfirm(id) {
		t.Fatal("revertConfirm refused the pending id")
	}
	time.Sleep(120 * time.Millisecond)

	if got := atomic.LoadInt32(&runs); got != 1 {
		t.Fatalf("revert closure ran %d times, want 1", got)
	}
}

// Keeping the change cancels the timer: nothing may revert afterwards.
func TestKeepStopsTheTimer(t *testing.T) {
	s := New("", "test", false, "", 0)
	var runs int32
	id, _ := s.armConfirm(func() error {
		atomic.AddInt32(&runs, 1)
		return nil
	}, 30*time.Millisecond)

	if !s.keepConfirm(id) {
		t.Fatal("keepConfirm refused the pending id")
	}
	time.Sleep(100 * time.Millisecond)

	if got := atomic.LoadInt32(&runs); got != 0 {
		t.Fatalf("revert closure ran %d times after keep, want 0", got)
	}
}
