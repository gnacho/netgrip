package modules

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Fleet-wide actions (batch reboot, shared SQM). They run one node at a time
// on purpose: ten routers rebooting at once is a LAN storm, and a sequential
// run is the only way to give an honest answer per node.
//
// Every row has a state, not a boolean: "applied" (the node said yes),
// "rolled_back" (the node applied and undid it, with its reason),
// "unconfirmed" (the connection died right after the request, which is what a
// reboot looks like), "failed" and "skipped" (no password stored).
type FleetActionRow struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	State string `json:"state"`
	Error string `json:"error,omitempty"`
	// Detail is what the node reported doing (e.g. "2 interfaces"), when the
	// action has something more specific to say than its state.
	Detail string `json:"detail,omitempty"`
}

const (
	fleetApplied     = "applied"
	fleetRolledBack  = "rolled_back"
	fleetUnconfirmed = "unconfirmed"
	fleetFailed      = "failed"
	fleetSkipped     = "skipped"
)

// selectFleetNodes resolves the request into nodes plus the rows for the ones
// that cannot be attempted.
func selectFleetNodes(ids []string, all bool) ([]FleetNode, []FleetActionRow, error) {
	cfg, err := LoadFleetConfig()
	if err != nil {
		return nil, nil, err
	}
	wanted := map[string]bool{}
	for _, id := range ids {
		wanted[id] = true
	}

	var nodes []FleetNode
	var skipped []FleetActionRow
	for _, node := range cfg.Nodes {
		if !all && !wanted[node.ID] {
			continue
		}
		if strings.TrimSpace(node.Password) == "" {
			skipped = append(skipped, FleetActionRow{
				ID:    node.ID,
				Name:  node.Name,
				State: fleetSkipped,
				Error: "no root password stored for this node",
			})
			continue
		}
		nodes = append(nodes, node)
	}
	if !all && len(nodes) == 0 && len(skipped) == 0 {
		return nil, nil, fmt.Errorf("none of the requested nodes are in the fleet")
	}
	return nodes, skipped, nil
}

// RebootFleetNodes asks each node to reboot and reports what each one said.
func RebootFleetNodes(ids []string, all bool) ([]FleetActionRow, error) {
	nodes, rows, err := selectFleetNodes(ids, all)
	if err != nil {
		return nil, err
	}

	for _, node := range nodes {
		rows = append(rows, rebootFleetNode(node))
	}
	return rows, nil
}

func rebootFleetNode(node FleetNode) FleetActionRow {
	row := FleetActionRow{ID: node.ID, Name: node.Name}
	client, base, err := fleetLogin(node.Address, node.Password, 8*time.Second)
	if err != nil {
		row.State, row.Error = fleetFailed, err.Error()
		return row
	}
	resp, err := client.Post(base+"/api/reboot", "application/json", nil)
	if err != nil {
		// The router may already be restarting: the request went out and the
		// socket died. Saying "failed" here would be a guess in the other
		// direction, so the row says the truth: it could not be confirmed.
		row.State = fleetUnconfirmed
		row.Error = "no answer after the request: it may be rebooting"
		return row
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, io.LimitReader(resp.Body, fleetReplyMaxBytes))
	if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusAccepted {
		row.State = fleetApplied
		return row
	}
	row.State = fleetFailed
	row.Error = fmt.Sprintf("HTTP %d", resp.StatusCode)
	return row
}

type fleetSQMRequest struct {
	SQMConfig
	Confirm bool `json:"confirm,omitempty"`
}

// ApplyFleetSQM sends one SQM configuration to each node as one change:
// preflight every node, apply under its confirm window, revert the armed
// nodes if one fails, and keep them all only when every node succeeded
// (#1356).
func ApplyFleetSQM(ids []string, all bool, cfg SQMConfig) ([]FleetActionRow, error) {
	nodes, rows, err := selectFleetNodes(ids, all)
	if err != nil {
		return nil, err
	}

	prepared := []fleetSession{}
	for _, node := range nodes {
		session, err := openFleetSession(node, 10*time.Second)
		if err != nil {
			return fleetPreflightAbort(rows, nodes, node, err), nil
		}
		if err := fleetSQMPreflight(session, cfg); err != nil {
			return fleetPreflightAbort(rows, nodes, node, err), nil
		}
		prepared = append(prepared, session)
	}
	if len(prepared) == 0 {
		return rows, nil
	}

	out := make([]FleetActionRow, len(prepared))
	for i, s := range prepared {
		out[i] = FleetActionRow{ID: s.node.ID, Name: s.node.Name}
	}
	type armedSQM struct {
		session   fleetSession
		confirmID string
		changeID  string
	}
	armed := make([]armedSQM, len(prepared))

	fail := func(i int, row FleetActionRow, reason string) []FleetActionRow {
		failedName := prepared[i].node.Name
		out[i] = row
		for j := range prepared {
			switch {
			case j == i:
			case j < i && armed[j].confirmID != "":
				if rbErr := fleetConfirmRollback(armed[j].session, armed[j].confirmID); rbErr != nil {
					out[j].State = fleetUnconfirmed
					out[j].Error = "rollback failed after " + failedName + " failed: " + rbErr.Error()
				} else {
					out[j].State = fleetRolledBack
					out[j].Error = "reverted because " + failedName + " failed: " + reason
				}
			case j > i:
				out[j].State = fleetSkipped
				out[j].Error = "not applied: " + failedName + " failed"
			}
		}
		return append(rows, out...)
	}

	for i, s := range prepared {
		raw, status, err := fleetPost(s.client, s.base+"/api/sqm", fleetSQMRequest{SQMConfig: cfg, Confirm: true})
		if err != nil {
			return fail(i, FleetActionRow{ID: s.node.ID, Name: s.node.Name, State: fleetFailed, Error: err.Error()}, err.Error()), nil
		}
		answer := parseFleetApplyAnswer(raw)
		if answer.RolledBack || answer.Status == fleetRolledBack {
			msg := answer.Error
			if msg == "" {
				msg = "the node undid the change"
			}
			return fail(i, FleetActionRow{ID: s.node.ID, Name: s.node.Name, State: fleetRolledBack, Error: msg}, msg), nil
		}
		if status < 200 || status >= 300 || answer.Status != fleetApplied {
			msg := answer.Error
			if msg == "" {
				msg = fmt.Sprintf("HTTP %d", status)
			}
			return fail(i, FleetActionRow{ID: s.node.ID, Name: s.node.Name, State: fleetFailed, Error: msg}, msg), nil
		}
		if answer.Confirm == nil || answer.Confirm.ID == "" {
			msg := "applied, but the node returned no confirm id (update this node first)"
			return fail(i, FleetActionRow{ID: s.node.ID, Name: s.node.Name, State: fleetUnconfirmed, Error: msg}, msg), nil
		}
		armed[i] = armedSQM{session: s, confirmID: answer.Confirm.ID, changeID: answer.Change}
	}

	for i, s := range prepared {
		if err := fleetConfirmKeep(s, armed[i].confirmID); err != nil {
			failedName := s.node.Name
			out[i] = FleetActionRow{
				ID:    s.node.ID,
				Name:  s.node.Name,
				State: fleetUnconfirmed,
				Error: "applied, but keeping the change failed: " + err.Error(),
			}
			for j := range prepared {
				switch {
				case j < i:
					if armed[j].changeID == "" {
						out[j].State = fleetUnconfirmed
						out[j].Error = "kept, but could not undo: the node returned no change id"
						continue
					}
					if undoErr := fleetUndoKeptChange(armed[j].session, armed[j].changeID); undoErr != nil {
						out[j].State = fleetUnconfirmed
						out[j].Error = "kept, but undoing failed: " + undoErr.Error()
					} else {
						out[j].State = fleetRolledBack
						out[j].Error = "reverted because keeping failed on " + failedName
					}
				case j == i:
					if rbErr := fleetConfirmRollback(s, armed[i].confirmID); rbErr == nil {
						out[i].State = fleetRolledBack
						out[i].Error = "reverted because keeping failed: " + err.Error()
					} else {
						out[i].Error += "; rollback failed: " + rbErr.Error()
					}
				case j > i:
					if rbErr := fleetConfirmRollback(armed[j].session, armed[j].confirmID); rbErr != nil {
						out[j].State = fleetUnconfirmed
						out[j].Error = "rollback failed after keeping failed on " + failedName + ": " + rbErr.Error()
					} else {
						out[j].State = fleetRolledBack
						out[j].Error = "reverted because keeping failed on " + failedName
					}
				}
			}
			return append(rows, out...), nil
		}
		out[i].State = fleetApplied
	}
	return append(rows, out...), nil
}

func fleetSQMPreflight(s fleetSession, cfg SQMConfig) error {
	resp, err := s.client.Get(s.base + "/api/sqm")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("sqm read: HTTP %d", resp.StatusCode)
	}
	var probe struct {
		HasWan bool `json:"has_wan"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, fleetReplyMaxBytes)).Decode(&probe); err != nil {
		return fmt.Errorf("sqm decode: %w", err)
	}
	if cfg.Enabled && !probe.HasWan {
		return fmt.Errorf("no WAN interface on this router (dumb AP): SQM does not apply")
	}
	return nil
}
