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

// Fleet WiFi template (#969). Second slice of the fleet settings templates,
// after SQM: standardise the SSID, the security and the key of the network
// every node already broadcasts.
//
// It never guesses which interfaces to touch: the caller names the SSID that
// is being standardised ("from"), and only the AP interfaces currently
// broadcasting that SSID are edited. A node without it is skipped with the
// reason, not silently rewritten (guest and IoT networks keep their SSIDs).
type FleetWifiConfig struct {
	// FromSSID picks the interfaces: those currently broadcasting this SSID.
	FromSSID string `json:"from_ssid"`
	// SSID is the new name. Empty keeps the current one (only security
	// changes), which is legal but rarely what a template is for.
	SSID       string `json:"ssid,omitempty"`
	Encryption string `json:"encryption,omitempty"`
	// Key is write-only. Empty keeps each node's stored key.
	Key    string `json:"key,omitempty"`
	Hidden *bool  `json:"hidden,omitempty"`
}

type fleetWifiIface struct {
	Section  string `json:"section"`
	SSID     string `json:"ssid"`
	Disabled bool   `json:"disabled"`
}

// ValidateFleetWifi is what the endpoint runs before touching any node.
func ValidateFleetWifi(cfg FleetWifiConfig) error {
	if strings.TrimSpace(cfg.FromSSID) == "" {
		return fmt.Errorf("from_ssid is required: it picks the interfaces to edit")
	}
	if strings.TrimSpace(cfg.SSID) == "" && cfg.Encryption == "" && cfg.Hidden == nil && cfg.Key == "" {
		return fmt.Errorf("nothing to change: set ssid, encryption, key or hidden")
	}
	return nil
}

type preparedFleetWifi struct {
	session  fleetSession
	sections []string
}

type armedFleetWifi struct {
	session   fleetSession
	confirmID string
	changeID  string
}

// ApplyFleetWifi standardises one SSID across the fleet as one change: every
// selected node is read first, all of them arm a confirm window before any
// is kept, and a failure on one reverts the ones already applied (#1356).
func ApplyFleetWifi(ids []string, all bool, cfg FleetWifiConfig) ([]FleetActionRow, error) {
	if err := ValidateFleetWifi(cfg); err != nil {
		return nil, err
	}
	nodes, rows, err := selectFleetNodes(ids, all)
	if err != nil {
		return nil, err
	}

	prepared := []preparedFleetWifi{}
	for _, node := range nodes {
		session, err := openFleetSession(node, 10*time.Second)
		if err != nil {
			return fleetPreflightAbort(rows, nodes, node, err), nil
		}
		sections, err := fleetWifiSections(session.client, session.base, cfg.FromSSID)
		if err != nil {
			return fleetPreflightAbort(rows, nodes, node, err), nil
		}
		if len(sections) == 0 {
			rows = append(rows, FleetActionRow{
				ID:    node.ID,
				Name:  node.Name,
				State: fleetSkipped,
				Error: fmt.Sprintf("no AP broadcasts %q on this node", cfg.FromSSID),
			})
			continue
		}
		prepared = append(prepared, preparedFleetWifi{session: session, sections: sections})
	}
	if len(prepared) == 0 {
		return rows, nil
	}

	out := make([]FleetActionRow, len(prepared))
	for i, p := range prepared {
		out[i] = FleetActionRow{ID: p.session.node.ID, Name: p.session.node.Name}
	}
	armed := make([]armedFleetWifi, len(prepared))

	fail := func(i int, row FleetActionRow, reason string) []FleetActionRow {
		failedName := prepared[i].session.node.Name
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

	// Phase 1: apply every node and leave its 30 s window armed.
	for i, p := range prepared {
		payload := fleetWifiPayload(cfg, p.sections)
		raw, status, err := fleetPost(p.session.client, p.session.base+"/api/wifi", payload)
		if err != nil {
			return fail(i, FleetActionRow{ID: p.session.node.ID, Name: p.session.node.Name, State: fleetFailed, Error: err.Error()}, err.Error()), nil
		}
		answer := parseFleetApplyAnswer(raw)
		if answer.RolledBack || answer.Status == fleetRolledBack {
			msg := answer.Error
			if msg == "" {
				msg = "the node undid the change"
			}
			return fail(i, FleetActionRow{ID: p.session.node.ID, Name: p.session.node.Name, State: fleetRolledBack, Error: msg}, msg), nil
		}
		if status < 200 || status >= 300 || answer.Status != fleetApplied {
			msg := answer.Error
			if msg == "" {
				msg = "the node did not confirm the change"
			}
			return fail(i, FleetActionRow{ID: p.session.node.ID, Name: p.session.node.Name, State: fleetFailed, Error: msg}, msg), nil
		}
		if answer.Confirm == nil || answer.Confirm.ID == "" {
			msg := "applied, but the node returned no confirm id"
			return fail(i, FleetActionRow{ID: p.session.node.ID, Name: p.session.node.Name, State: fleetUnconfirmed, Error: msg}, msg), nil
		}
		armed[i] = armedFleetWifi{session: p.session, confirmID: answer.Confirm.ID, changeID: answer.Change}
		out[i].Detail = fmt.Sprintf("%d %s", len(p.sections), pluralInterfaces(len(p.sections)))
	}

	// Phase 2: every node is applied and armed; keep them all. If a keep
	// fails, undo the nodes already kept and roll back the remaining armed
	// ones so none of the fleet is left split.
	for i, p := range prepared {
		if err := fleetConfirmKeep(p.session, armed[i].confirmID); err != nil {
			failedName := p.session.node.Name
			out[i] = FleetActionRow{
				ID:    p.session.node.ID,
				Name:  p.session.node.Name,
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
					if rbErr := fleetConfirmRollback(p.session, armed[i].confirmID); rbErr == nil {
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

func fleetWifiPayload(cfg FleetWifiConfig, sections []string) map[string]any {
	payload := map[string]any{
		"section":  sections[0],
		"sections": sections,
		"confirm":  true,
	}
	if cfg.SSID != "" {
		payload["ssid"] = cfg.SSID
	}
	if cfg.Encryption != "" {
		payload["encryption"] = cfg.Encryption
	}
	if cfg.Key != "" {
		payload["key"] = cfg.Key
	}
	if cfg.Hidden != nil {
		payload["hidden"] = *cfg.Hidden
	}
	return payload
}

func pluralInterfaces(n int) string {
	if n == 1 {
		return "interface"
	}
	return "interfaces"
}

// fleetWifiSections lists the AP sections currently broadcasting ssid.
func fleetWifiSections(client *http.Client, base, ssid string) ([]string, error) {
	resp, err := client.Get(base + "/api/wifi")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("wifi read: HTTP %d", resp.StatusCode)
	}
	var probe struct {
		Interfaces []fleetWifiIface `json:"interfaces"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, fleetReplyMaxBytes)).Decode(&probe); err != nil {
		return nil, fmt.Errorf("wifi decode: %w", err)
	}
	var sections []string
	for _, iface := range probe.Interfaces {
		if iface.Section == "" {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(iface.SSID), strings.TrimSpace(ssid)) {
			sections = append(sections, iface.Section)
		}
	}
	return sections, nil
}

// fleetPost posts a JSON body and returns the answer with its status. A
// non-2xx is not a transport error: the node reports a rolled back change with
// a 500 that carries the reason, and that body is what the row has to show.
func fleetPost(client *http.Client, url string, payload any) ([]byte, int, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, 0, err
	}
	resp, err := client.Post(url, "application/json", bytes.NewReader(body))
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	return raw, resp.StatusCode, nil
}

// nodeMessage extracts the node's {"error":"..."} or falls back to the code.
func nodeMessage(raw []byte, status int) string {
	var answer struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(raw, &answer)
	if answer.Error != "" {
		return answer.Error
	}
	return fmt.Sprintf("HTTP %d", status)
}
