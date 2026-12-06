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

// FleetPairResult is one peer's answer to "give this phone a token". The link
// carries the token, so it is a secret: it is returned once and never logged.
type FleetPairResult struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Address     string `json:"address"`
	URL         string `json:"url,omitempty"`
	ExternalURL string `json:"external_url,omitempty"`
	Link        string `json:"link,omitempty"`
	Error       string `json:"error,omitempty"`
}

// PairFleetNodes logs into each peer with the fleet password already stored
// for it and asks that peer for a device token. The phone then reaches every
// router of the fleet without typing a password per node.
//
// Tokens are owner by default: the caller already proved it is the owner of
// the gateway, and the gateway holds the fleet password of every peer, so a
// viewer token here would only make the phone ask for a password per node.
// "viewer" can still be requested explicitly. The requested name is used as
// is and gets a numeric suffix when the peer already has one with that name,
// so calling this twice does not fail.
func PairFleetNodes(ids []string, tokenName, role string) ([]FleetPairResult, error) {
	cfg, err := LoadFleetConfig()
	if err != nil {
		return nil, err
	}
	tokenName = strings.TrimSpace(tokenName)
	if tokenName == "" {
		tokenName = "mobile"
	}
	role = strings.TrimSpace(role)
	if role != "viewer" {
		role = "owner"
	}
	wanted := make(map[string]bool, len(ids))
	for _, id := range ids {
		wanted[id] = true
	}
	results := make([]FleetPairResult, 0, len(cfg.Nodes))
	for _, node := range cfg.Nodes {
		if len(wanted) > 0 && !wanted[node.ID] {
			continue
		}
		delete(wanted, node.ID)
		res := FleetPairResult{ID: node.ID, Name: node.Name, Address: node.Address}
		link, base, external, err := pairFleetNode(node, tokenName, role)
		if err != nil {
			res.Error = err.Error()
		} else {
			res.Link, res.URL, res.ExternalURL = link, base, external
		}
		results = append(results, res)
	}
	for id := range wanted {
		results = append(results, FleetPairResult{ID: id, Error: "node not found"})
	}
	return results, nil
}

// pairFleetNode mints one token on a peer. The peer answers with the same
// shape as POST /api/pair, including the external URL when it has one.
func pairFleetNode(node FleetNode, tokenName, role string) (link, base, external string, err error) {
	if strings.TrimSpace(node.Password) == "" {
		return "", "", "", fmt.Errorf("no fleet password stored for %s", node.Name)
	}
	client, base, err := fleetLogin(node.Address, node.Password, 10*time.Second)
	if err != nil {
		return "", "", "", err
	}
	for i := 0; i < 9; i++ {
		name := tokenName
		if i > 0 {
			name = fmt.Sprintf("%s-%d", tokenName, i+1)
		}
		body, _ := json.Marshal(map[string]string{"name": name, "role": role})
		resp, err := client.Post(base+"/api/pair", "application/json", bytes.NewReader(body))
		if err != nil {
			return "", "", "", err
		}
		data, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			var out struct {
				URL         string `json:"url"`
				ExternalURL string `json:"external_url"`
				Link        string `json:"link"`
			}
			if err := json.Unmarshal(data, &out); err != nil || out.Link == "" {
				return "", "", "", fmt.Errorf("invalid pair response from %s", node.Name)
			}
			return out.Link, out.URL, out.ExternalURL, nil
		}
		if resp.StatusCode == http.StatusBadRequest && strings.Contains(string(data), "already exists") {
			continue
		}
		return "", "", "", fmt.Errorf("%s answered HTTP %d: %s", node.Name, resp.StatusCode, strings.TrimSpace(string(data)))
	}
	return "", "", "", fmt.Errorf("token name already in use on %s", node.Name)
}
