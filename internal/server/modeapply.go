package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"time"
)

// Mode changes restart the network, and in AP that restart takes the
// management connection with it. A synchronous POST therefore has to survive,
// as a held connection, a window in which the router is answering nothing, and
// the client often gives up before the answer arrives (#819). The asynchronous
// path answers 202 at once and lets the caller poll GET /api/mode/apply.
//
// It is additive: POST /api/mode keeps its synchronous contract, and
// GET /api/mode advertises "async_apply": true so a client that understands it
// can opt in. Nothing switches over on its own.

// modeApplyState is the last (or running) asynchronous mode change.
type modeApplyState struct {
	Running  bool      `json:"running"`
	Target   string    `json:"target,omitempty"`
	Status   string    `json:"status"` // running | applied | rolled_back | failed
	Error    string    `json:"error,omitempty"`
	Started  time.Time `json:"started,omitempty"`
	Finished time.Time `json:"finished,omitempty"`
}

type modeApplyTracker struct {
	mu    sync.Mutex
	state modeApplyState
}

// modeApply is the process-wide tracker. One at a time is enough and
// deliberate: a second mode change while one is running would fight over the
// same snapshots.
var modeApply modeApplyTracker

// begin marks a run as started, or reports false when one is already going.
func (t *modeApplyTracker) begin(target string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.state.Running {
		return false
	}
	t.state = modeApplyState{Running: true, Target: target, Status: "running", Started: time.Now()}
	return true
}

func (t *modeApplyTracker) finish(rolledBack bool, err error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.state.Running = false
	t.state.Finished = time.Now()
	switch {
	case err != nil && rolledBack:
		t.state.Status = "rolled_back"
		t.state.Error = err.Error()
	case err != nil:
		t.state.Status = "failed"
		t.state.Error = err.Error()
	default:
		t.state.Status = "applied"
	}
}

func (t *modeApplyTracker) snapshot() modeApplyState {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.state
}

// handleModeApplyGet reports the state of the asynchronous mode change.
func (s *Server) handleModeApplyGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modeApply.snapshot())
}

// handleModeApplySet starts the change and answers 202 with the current state.
// The caller polls until Running is false.
func (s *Server) handleModeApplySet(w http.ResponseWriter, r *http.Request) {
	var req modeSetRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if !req.Confirm {
		writeError(w, http.StatusBadRequest, "explicit confirmation required")
		return
	}
	if req.Target != "router" && req.Target != "ap" {
		writeError(w, http.StatusBadRequest, "target must be router or ap")
		return
	}
	if !modeApply.begin(req.Target) {
		writeError(w, http.StatusConflict, "a mode change is already running")
		return
	}
	// After begin(), so a poll during the wait sees this change and not the
	// result of the previous one. A job that cannot get in is closed here, or
	// it would stay "running" and refuse every later attempt.
	if !s.takeApplyGate(w, r) {
		modeApply.finish(false, errors.New("another change was being applied"))
		return
	}
	// Captured before the change and used by the window if nobody confirms:
	// the same snapshots the synchronous path takes.
	snapshots, ok := s.snapshotOrFail(w, "network", "dhcp", "firewall")
	if !ok {
		// begin() already marked a change as running; it has to be let go of
		// or the next attempt is refused with 409 forever.
		s.releaseApplyGate()
		modeApply.finish(false, errors.New("could not snapshot the configs this change would be undone with"))
		return
	}
	go func() {
		// Held until the window is armed, which is after the 202 went out.
		defer s.releaseApplyGate()
		_, rolledBack, err := setModeFn(req.Target)
		modeApply.finish(rolledBack, err)
		if err == nil {
			s.armConfirmSnapshots(snapshots, []string{"network"}, confirmTimeout)
		}
	}()
	w.Header().Set("X-NetGrip-Slow-Apply", "mode")
	writeJSONStatus(w, http.StatusAccepted, modeApply.snapshot())
}

// writeJSONStatus writes v with an explicit status code.
func writeJSONStatus(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
