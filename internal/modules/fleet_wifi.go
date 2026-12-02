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

// ApplyFleetWifi sends the template to each node, one at a time.
func ApplyFleetWifi(ids []string, all bool, cfg FleetWifiConfig) ([]FleetActionRow, error) {
	if err := ValidateFleetWifi(cfg); err != nil {
		return nil, err
	}
	nodes, rows, err := selectFleetNodes(ids, all)
	if err != nil {
		return nil, err
	}
	for _, node := range nodes {
		rows = append(rows, applyFleetWifiNode(node, cfg))
	}
	return rows, nil
}

func applyFleetWifiNode(node FleetNode, cfg FleetWifiConfig) FleetActionRow {
	row := FleetActionRow{ID: node.ID, Name: node.Name}
	client, base, err := fleetLogin(node.Address, node.Password, 10*time.Second)
	if err != nil {
		row.State, row.Error = fleetFailed, err.Error()
		return row
	}

	sections, err := fleetWifiSections(client, base, cfg.FromSSID)
	if err != nil {
		row.State, row.Error = fleetFailed, err.Error()
		return row
	}
	if len(sections) == 0 {
		row.State = fleetSkipped
		row.Error = fmt.Sprintf("no AP broadcasts %q on this node", cfg.FromSSID)
		return row
	}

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

	raw, status, err := fleetPost(client, base+"/api/wifi", payload)
	if err != nil {
		row.State, row.Error = fleetFailed, err.Error()
		return row
	}
	var answer struct {
		Status     string `json:"status"`
		RolledBack bool   `json:"rolled_back"`
		Error      string `json:"error"`
		Confirm    *struct {
			ID string `json:"id"`
		} `json:"confirm"`
	}
	_ = json.Unmarshal(raw, &answer)

	if answer.RolledBack || answer.Status == fleetRolledBack {
		row.State = fleetRolledBack
		row.Error = answer.Error
		if row.Error == "" {
			row.Error = "the node undid the change"
		}
		return row
	}
	if status < 200 || status >= 300 || answer.Status != fleetApplied {
		row.State = fleetFailed
		row.Error = answer.Error
		if row.Error == "" {
			row.Error = "the node did not confirm the change"
		}
		return row
	}

	// The node armed its 120 s rollback window. Keeping it now is the fleet
	// equivalent of the operator pressing Keep: the same session that sent
	// the change proves the node is reachable.
	if answer.Confirm == nil || answer.Confirm.ID == "" {
		row.State = fleetUnconfirmed
		row.Error = "applied, but the node returned no confirm id"
		return row
	}
	keepRaw, keepStatus, keepErr := fleetPost(client, base+"/api/config/confirm", map[string]any{"id": answer.Confirm.ID})
	if keepErr != nil {
		row.State = fleetUnconfirmed
		row.Error = "applied, but keeping the change failed: " + keepErr.Error()
		return row
	}
	if keepStatus < 200 || keepStatus >= 300 {
		row.State = fleetUnconfirmed
		row.Error = "applied, but keeping the change failed: " + nodeMessage(keepRaw, keepStatus)
		return row
	}

	row.State = fleetApplied
	row.Detail = fmt.Sprintf("%d %s", len(sections), pluralInterfaces(len(sections)))
	return row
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
	if err := json.NewDecoder(resp.Body).Decode(&probe); err != nil {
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
