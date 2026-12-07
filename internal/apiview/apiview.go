// Package apiview holds the response envelopes shared by the panel's
// endpoints. They live here, not in internal/server, so tools/tsgen can
// import them without dragging in the embedded frontend (#1049).
package apiview

import "encoding/json"

// ModuleResult is what every mutating endpoint answers: the probe after the
// change, whether it was rolled back, and the error when it failed. tools/tsgen
// generates `ModuleResult<T>` from this struct, with T standing for State.
type ModuleResult struct {
	Status     string          `json:"status" tsenum:"applied|rolled_back|failed"`
	RolledBack bool            `json:"rolled_back"`
	State      json.RawMessage `json:"state"`
	Error      string          `json:"error,omitempty"`
	// Confirm is set by the endpoints that arm a revert timer: the change is
	// applied but not kept until the panel calls back with this id.
	Confirm *ModuleConfirm `json:"confirm,omitempty"`
}

// ModuleConfirm identifies an armed revert timer.
type ModuleConfirm struct {
	ID      string `json:"id"`
	Expires int64  `json:"expires"`
}
