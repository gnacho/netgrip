package modules

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

// Shared pieces of a fleet-wide transaction (#1356).
//
// Fleet settings changes used to apply each node and keep it right away, so a
// failure halfway left part of the fleet on the new config and part on the
// old one. A transaction reads every selected node first, applies each one
// under its 30 s confirm window without keeping it, reverts the armed nodes
// if any fails, and only keeps all of them when every node applied.
//
// If keeping one fails after earlier nodes were kept, those nodes are undone
// through their change journal: the apply response carries the change id for
// exactly that compensation.

type fleetSession struct {
	node   FleetNode
	client *http.Client
	base   string
}

func openFleetSession(node FleetNode, timeout time.Duration) (fleetSession, error) {
	client, base, err := fleetLogin(node.Address, node.Password, timeout)
	if err != nil {
		return fleetSession{}, err
	}
	return fleetSession{node: node, client: client, base: base}, nil
}

type fleetApplyAnswer struct {
	Status     string `json:"status"`
	RolledBack bool   `json:"rolled_back"`
	Error      string `json:"error"`
	Confirm    *struct {
		ID string `json:"id"`
	} `json:"confirm"`
	Change string `json:"change"`
}

func parseFleetApplyAnswer(raw []byte) fleetApplyAnswer {
	var answer fleetApplyAnswer
	_ = json.Unmarshal(raw, &answer)
	return answer
}

func fleetConfirmKeep(s fleetSession, id string) error {
	raw, status, err := fleetPost(s.client, s.base+"/api/config/confirm", map[string]any{"id": id})
	if err != nil {
		return err
	}
	if status < 200 || status >= 300 {
		return fmt.Errorf("%s", nodeMessage(raw, status))
	}
	return nil
}

func fleetConfirmRollback(s fleetSession, id string) error {
	raw, status, err := fleetPost(s.client, s.base+"/api/config/confirm/rollback", map[string]any{"id": id})
	if err != nil {
		return err
	}
	if status < 200 || status >= 300 {
		return fmt.Errorf("%s", nodeMessage(raw, status))
	}
	return nil
}

// fleetUndoKeptChange puts back the config a kept change overwrote and keeps
// the undo at once. Used when a later keep fails and the fleet has to go
// back as a whole after part of it was already committed.
func fleetUndoKeptChange(s fleetSession, changeID string) error {
	raw, status, err := fleetPost(s.client, s.base+"/api/changes/undo", map[string]any{"id": changeID})
	if err != nil {
		return err
	}
	if status < 200 || status >= 300 {
		return fmt.Errorf("%s", nodeMessage(raw, status))
	}
	var answer struct {
		Confirm *struct {
			ID string `json:"id"`
		} `json:"confirm"`
	}
	if err := json.Unmarshal(raw, &answer); err != nil {
		return fmt.Errorf("undo decode: %w", err)
	}
	if answer.Confirm == nil || answer.Confirm.ID == "" {
		return fmt.Errorf("node applied the undo without arming a confirm window")
	}
	return fleetConfirmKeep(s, answer.Confirm.ID)
}

// fleetPreflightAbort builds the rows for a transaction refused before any
// write: the node that failed is named, and every node that would have been
// touched says explicitly that it was not.
func fleetPreflightAbort(rows []FleetActionRow, nodes []FleetNode, failed FleetNode, err error) []FleetActionRow {
	seen := map[string]bool{}
	for _, row := range rows {
		seen[row.ID] = true
	}
	for _, node := range nodes {
		if seen[node.ID] {
			continue
		}
		if node.ID == failed.ID {
			rows = append(rows, FleetActionRow{ID: node.ID, Name: node.Name, State: fleetFailed, Error: err.Error()})
			continue
		}
		rows = append(rows, FleetActionRow{
			ID:    node.ID,
			Name:  node.Name,
			State: fleetSkipped,
			Error: "not applied: preflight failed on " + failed.Name,
		})
	}
	return rows
}
