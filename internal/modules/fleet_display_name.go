package modules

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
)

// A peer's display name (#1496) is learned while the gateway already talks to
// it: every node check (check, check-all, the Fleet page on open) reads the
// peer's /api/board right after /api/selfupdate. Nothing polls for it. Until
// a node has been checked since this process started, the name stored in
// fleet.json is the one shown.
var (
	fleetDisplayMu    sync.RWMutex
	fleetDisplayNames = map[string]string{}
)

// fleetNodeLabel is the name to show for node: the peer's display name once
// known, the stored name otherwise.
func fleetNodeLabel(node FleetNode) string {
	fleetDisplayMu.RLock()
	name := fleetDisplayNames[node.ID]
	fleetDisplayMu.RUnlock()
	if name != "" {
		return name
	}
	return node.Name
}

// rememberFleetDisplayName records what a peer said. An empty name means the
// peer has no label (or it was reset), so the stored name comes back.
func rememberFleetDisplayName(id, name string) {
	name = strings.TrimSpace(name)
	fleetDisplayMu.Lock()
	defer fleetDisplayMu.Unlock()
	if name == "" {
		delete(fleetDisplayNames, id)
		return
	}
	fleetDisplayNames[id] = name
}

// fetchPeerDisplayName reads the custom display name from a peer's board.
// Only a label somebody set counts: a peer without one, or an older peer
// that does not send the field, would only offer its hostname, and the name
// typed when the node joined the fleet says more than that. ok is false when
// the board could not be read: the label is a nicety on top of a check that
// already succeeded, and an unreadable board leaves what was known alone.
func fetchPeerDisplayName(client *http.Client, base string) (name string, ok bool) {
	resp, err := client.Get(base + "/api/board")
	if err != nil {
		return "", false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", false
	}
	var board DisplayNameState
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&board); err != nil {
		return "", false
	}
	if !board.Custom {
		return "", true
	}
	return board.DisplayName, true
}
