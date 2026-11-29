package server

import (
	"testing"
	"time"
)

// A mode change is exclusive: a second one while the first is running would
// fight over the same snapshots, so it is refused instead of queued.
func TestModeApplyIsSingleFlight(t *testing.T) {
	modeApply = modeApplyTracker{}
	if !modeApply.begin("ap") {
		t.Fatal("the first change must be accepted")
	}
	if modeApply.begin("router") {
		t.Fatal("a second change must be refused while one is running")
	}
	modeApply.finish(false, nil)
	if !modeApply.begin("router") {
		t.Fatal("once finished, a new change must be accepted")
	}
	modeApply.finish(false, nil)
}

// The state has to distinguish "changed" from "changed and undone", because
// the panel shows different words and the user acts differently.
func TestModeApplyStates(t *testing.T) {
	cases := []struct {
		name       string
		rolledBack bool
		err        error
		want       string
	}{
		{"applied", false, nil, "applied"},
		{"failed without revert", false, errFake{}, "failed"},
		{"rolled back", true, errFake{}, "rolled_back"},
	}
	for _, c := range cases {
		modeApply = modeApplyTracker{}
		modeApply.begin("ap")
		modeApply.finish(c.rolledBack, c.err)
		got := modeApply.snapshot()
		if got.Status != c.want {
			t.Errorf("%s: status = %q, want %q", c.name, got.Status, c.want)
		}
		if got.Running {
			t.Errorf("%s: must not be running after finish", c.name)
		}
		if c.err != nil && got.Error == "" {
			t.Errorf("%s: the error must be carried to the panel", c.name)
		}
		if c.err == nil && got.Error != "" {
			t.Errorf("%s: a success must not carry an error", c.name)
		}
	}
}

// The snapshot is what the poller reads; it must not be mutated by a later
// begin, or a poll racing a new run would see the new target with the old
// status.
func TestModeApplySnapshotIsStable(t *testing.T) {
	modeApply = modeApplyTracker{}
	modeApply.begin("ap")
	modeApply.finish(false, nil)
	got := modeApply.snapshot()
	_ = time.Now()
	modeApply.begin("router")
	if got.Target != "ap" || got.Status != "applied" {
		t.Fatalf("a taken snapshot changed under the caller: %+v", got)
	}
	modeApply.finish(false, nil)
}

type errFake struct{}

func (errFake) Error() string { return "fake failure" }
