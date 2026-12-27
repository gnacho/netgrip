package modules

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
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
//
// With replace, a peer token with exactly that name and the same role is
// deleted and minted again instead, so a phone that pairs again keeps one
// token per name (#1516). The fleet's own read token is never replaced.
func PairFleetNodes(ids []string, tokenName, role string, replace bool) ([]FleetPairResult, error) {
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
	filtered := len(wanted) > 0
	for _, node := range cfg.Nodes {
		if filtered && !wanted[node.ID] {
			continue
		}
		delete(wanted, node.ID)
		res := FleetPairResult{ID: node.ID, Name: node.Name, Address: node.Address}
		link, base, external, err := pairFleetNode(node, tokenName, role, replace)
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
func pairFleetNode(node FleetNode, tokenName, role string, replace bool) (link, base, external string, err error) {
	if strings.TrimSpace(node.Password) == "" {
		return "", "", "", fmt.Errorf("no fleet password stored for %s", node.Name)
	}
	client, base, err := fleetLogin(node.Address, node.Password, 10*time.Second)
	if err != nil {
		return "", "", "", err
	}
	replaced := !replace || tokenName == fleetReadTokenName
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
		data, _ := io.ReadAll(io.LimitReader(resp.Body, fleetReplyMaxBytes))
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
			if !replaced {
				replaced = true
				if dropPeerToken(client, base, name, role) {
					i--
				}
			}
			continue
		}
		return "", "", "", fmt.Errorf("%s answered HTTP %d: %s", node.Name, resp.StatusCode, strings.TrimSpace(string(data)))
	}
	return "", "", "", fmt.Errorf("token name already in use on %s", node.Name)
}

// dropPeerToken deletes the peer token called name when it has the wanted
// role. Any other role, or a peer that cannot list or delete, leaves it in
// place and the caller falls back to a suffixed name.
func dropPeerToken(client *http.Client, base, name, role string) bool {
	resp, err := client.Get(base + "/api/tokens")
	if err != nil {
		return false
	}
	var list struct {
		Tokens []struct {
			Name string `json:"name"`
			Role string `json:"role"`
		} `json:"tokens"`
	}
	ok := resp.StatusCode == http.StatusOK && json.NewDecoder(io.LimitReader(resp.Body, fleetReplyMaxBytes)).Decode(&list) == nil
	resp.Body.Close()
	if !ok {
		return false
	}
	found := false
	for _, tok := range list.Tokens {
		if tok.Name == name {
			if tok.Role != role {
				return false
			}
			found = true
		}
	}
	if !found {
		return false
	}
	req, err := http.NewRequest(http.MethodDelete, base+"/api/tokens/"+url.PathEscape(name), nil)
	if err != nil {
		return false
	}
	del, err := client.Do(req)
	if err != nil {
		return false
	}
	del.Body.Close()
	return del.StatusCode == http.StatusNoContent || del.StatusCode == http.StatusOK
}
