package modules

import (
	"bytes"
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
	io.Copy(io.Discard, resp.Body)
	if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusAccepted {
		row.State = fleetApplied
		return row
	}
	row.State = fleetFailed
	row.Error = fmt.Sprintf("HTTP %d", resp.StatusCode)
	return row
}

// ApplyFleetSQM sends one SQM configuration to each node and reports the
// router's own answer per node.
func ApplyFleetSQM(ids []string, all bool, cfg SQMConfig) ([]FleetActionRow, error) {
	nodes, rows, err := selectFleetNodes(ids, all)
	if err != nil {
		return nil, err
	}
	for _, node := range nodes {
		rows = append(rows, applyFleetSQMNode(node, cfg))
	}
	return rows, nil
}

func applyFleetSQMNode(node FleetNode, cfg SQMConfig) FleetActionRow {
	row := FleetActionRow{ID: node.ID, Name: node.Name}
	client, base, err := fleetLogin(node.Address, node.Password, 10*time.Second)
	if err != nil {
		row.State, row.Error = fleetFailed, err.Error()
		return row
	}
	body, _ := json.Marshal(cfg)
	resp, err := client.Post(base+"/api/sqm", "application/json", bytes.NewReader(body))
	if err != nil {
		row.State, row.Error = fleetFailed, err.Error()
		return row
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))

	var answer struct {
		Status     string `json:"status"`
		RolledBack bool   `json:"rolled_back"`
		Error      string `json:"error"`
	}
	_ = json.Unmarshal(raw, &answer)

	switch {
	case answer.RolledBack || answer.Status == fleetRolledBack:
		row.State = fleetRolledBack
		if answer.Error != "" {
			row.Error = answer.Error
		} else {
			row.Error = "the node undid the change"
		}
	case resp.StatusCode == http.StatusOK && answer.Status == fleetApplied:
		row.State = fleetApplied
	case resp.StatusCode == http.StatusOK:
		row.State = fleetApplied
	default:
		row.State = fleetFailed
		if answer.Error != "" {
			row.Error = answer.Error
		} else {
			row.Error = fmt.Sprintf("HTTP %d", resp.StatusCode)
		}
	}
	return row
}
