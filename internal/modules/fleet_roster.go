package modules

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/gnacho/netgrip/internal/auth"
)

// Fleet membership roster (#1303).
//
// The gateway owns fleet.json with the root password of every member and is
// the only node that may write to peers. On every membership change it pushes
// a roster to each member: every other member (the gateway included) with its
// address and a viewer token for reads. Non-gateway nodes never receive root
// passwords; they can read every peer with Authorization: Bearer, and the
// server's requireAuth refuses any write for viewer tokens.

const fleetReadTokenName = "fleet-read"

// FleetRosterNode is one member as distributed to the rest of the fleet.
type FleetRosterNode struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Address    string `json:"address"`
	FleetToken string `json:"fleet_token,omitempty"`
	Gateway    bool   `json:"gateway,omitempty"`
}

// FleetRoster is what the gateway pushes to each member.
type FleetRoster struct {
	ManagedBy string            `json:"managed_by"`
	Nodes     []FleetRosterNode `json:"nodes"`
}

// Fleet gateway seams: tests swap them for deterministic answers.
var (
	fleetGatewayFn    = func() bool { return ProbeMode().Role == "router" }
	fleetOwnIDFn      = func() (string, string) { return ownFleetIdentityProd() }
	fleetOwnAddrFn    = func() string { return ownFleetAddressProd() }
	fleetTokenCheckFn = func(address, token string) bool {
		if strings.TrimSpace(token) == "" {
			return false
		}
		_, _, err := fleetTokenLogin(address, token, 4*time.Second)
		return err == nil
	}
)

// SetFleetGatewayForTest swaps the gateway role check for the test duration.
func SetFleetGatewayForTest(t testT, fn func() bool) {
	t.Helper()
	old := fleetGatewayFn
	fleetGatewayFn = fn
	t.Cleanup(func() { fleetGatewayFn = old })
}

// SetFleetRosterSeamsForTest sets the own identity, own address and token
// validation seams for tests. Empty values keep the production default.
func SetFleetRosterSeamsForTest(t testT, identity func() (string, string), address func() string, tokenWorks func(string, string) bool) {
	t.Helper()
	oldID, oldAddr, oldCheck := fleetOwnIDFn, fleetOwnAddrFn, fleetTokenCheckFn
	t.Cleanup(func() { fleetOwnIDFn, fleetOwnAddrFn, fleetTokenCheckFn = oldID, oldAddr, oldCheck })
	if identity != nil {
		fleetOwnIDFn = identity
	}
	if address != nil {
		fleetOwnAddrFn = address
	}
	if tokenWorks != nil {
		fleetTokenCheckFn = tokenWorks
	}
}

// FleetWritesAllowed reports whether this node may change fleet membership
// and act on peers. The explicit manager flag wins (#1494); a node that
// received a roster is a member; otherwise the gateway (role router) manages,
// which is how every fleet worked before the flag existed.
func FleetWritesAllowed() bool {
	cfg, err := LoadFleetConfig()
	if err == nil {
		if cfg.Manager {
			return true
		}
		if cfg.ManagedBy != "" {
			return false
		}
	}
	return fleetGatewayFn()
}

// MintFleetReadToken replaces the reserved fleet-read viewer token on this
// node and returns the plaintext once. Previous tokens stop working.
func MintFleetReadToken() (string, error) {
	if err := auth.DeleteToken(fleetReadTokenName); err != nil {
		return "", err
	}
	return auth.AddToken(fleetReadTokenName, auth.RoleViewer)
}

func ownFleetIdentityProd() (string, string) {
	fleetDiscMu.RLock()
	id, name := fleetBeaconID, fleetBeaconName
	fleetDiscMu.RUnlock()
	if name == "" {
		name = fleetDiscoveryHostname()
	}
	if id == "" {
		id = sanitizeFleetID(name)
	}
	return id, name
}

func ownFleetAddressProd() string {
	ip := lanIPv4()
	if ip == "" {
		return ""
	}
	fleetDiscMu.RLock()
	port := fleetBeaconPort
	fleetDiscMu.RUnlock()
	if port <= 0 {
		port = 8090
	}
	return fmt.Sprintf("%s:%d", ip, port)
}

func fleetSelfTokenValid(token string) bool {
	if token == "" {
		return false
	}
	t, ok := auth.LookupToken(token)
	return ok && t.Role == auth.RoleViewer
}

// mintPeerFleetToken logs into a member with its stored password and asks it
// to mint a fresh fleet-read viewer token.
func mintPeerFleetToken(node FleetNode) (string, error) {
	client, base, err := fleetLogin(node.Address, node.Password, 8*time.Second)
	if err != nil {
		return "", err
	}
	resp, err := client.Post(base+"/api/fleet/read-token", "application/json", bytes.NewReader([]byte("{}")))
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("read-token HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(data)))
	}
	var out struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(data, &out); err != nil || out.Token == "" {
		return "", fmt.Errorf("invalid read-token response")
	}
	return out.Token, nil
}

func pushFleetRoster(node FleetNode, roster FleetRoster) error {
	client, base, err := fleetLogin(node.Address, node.Password, 8*time.Second)
	if err != nil {
		return err
	}
	body, err := json.Marshal(roster)
	if err != nil {
		return err
	}
	resp, err := client.Post(base+"/api/fleet/roster", "application/json", bytes.NewReader(body))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("roster HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(data)))
	}
	return nil
}

// ApplyFleetRoster stores the gateway-pushed membership on a member. Root
// passwords are never part of a roster; only viewer tokens are kept.
func ApplyFleetRoster(r FleetRoster) error {
	managedBy := strings.TrimSpace(r.ManagedBy)
	if managedBy == "" {
		return fmt.Errorf("managed_by is required")
	}
	// An explicit manager only becomes a member through a handover: a stale
	// manager pushing its roster must not take the fleet back silently.
	if cur, err := LoadFleetConfig(); err == nil && cur.Manager && !fleetHandoverInFlight() {
		return ErrFleetIsManager
	}
	nodes := make([]FleetNode, 0, len(r.Nodes))
	for _, n := range r.Nodes {
		id := strings.TrimSpace(n.ID)
		address := strings.TrimSpace(n.Address)
		if id == "" || address == "" {
			return fmt.Errorf("roster node needs id and address")
		}
		name := strings.TrimSpace(n.Name)
		if name == "" {
			name = address
		}
		nodes = append(nodes, FleetNode{
			ID:         id,
			Name:       name,
			Address:    address,
			FleetToken: strings.TrimSpace(n.FleetToken),
		})
	}
	cfg := FleetConfig{Nodes: nodes, ManagedBy: managedBy}
	if err := SaveFleetConfig(cfg); err != nil {
		return err
	}
	resetUsteerPreflightCache()
	return nil
}

// SyncFleetRoster makes every member aware of the whole membership. Only the
// gateway calls it (after adding, removing or moving a node): it ensures each
// member has a reader token, then pushes the roster (every other member plus
// the gateway itself) to each of them.
func SyncFleetRoster() error {
	cfg, err := LoadFleetConfig()
	if err != nil {
		return err
	}
	if cfg.ManagedBy != "" || len(cfg.Nodes) == 0 {
		return nil
	}
	ownID, ownName := fleetOwnIDFn()
	ownAddr := fleetOwnAddrFn()
	changed := false
	if !fleetSelfTokenValid(cfg.SelfToken) {
		tok, err := MintFleetReadToken()
		if err != nil {
			return fmt.Errorf("gateway fleet-read token: %w", err)
		}
		cfg.SelfToken = tok
		changed = true
	}
	roster := []FleetRosterNode{{
		ID: ownID, Name: ownName, Address: ownAddr, FleetToken: cfg.SelfToken, Gateway: true,
	}}
	targets := make([]FleetNode, 0, len(cfg.Nodes))
	for i := range cfg.Nodes {
		n := &cfg.Nodes[i]
		if strings.TrimSpace(n.Password) == "" {
			continue
		}
		if !fleetTokenCheckFn(n.Address, n.FleetToken) {
			tok, err := mintPeerFleetToken(*n)
			if err != nil {
				log.Printf("fleet roster: could not mint read token on %s: %v", n.Name, err)
			} else {
				n.FleetToken = tok
				changed = true
			}
		}
		roster = append(roster, FleetRosterNode{
			ID: n.ID, Name: n.Name, Address: n.Address, FleetToken: n.FleetToken,
		})
		targets = append(targets, *n)
	}
	if changed {
		if err := SaveFleetConfig(cfg); err != nil {
			log.Printf("fleet roster: save gateway config: %v", err)
		}
	}
	for _, n := range targets {
		subset := make([]FleetRosterNode, 0, len(roster)-1)
		for _, r := range roster {
			if r.ID != n.ID {
				subset = append(subset, r)
			}
		}
		if err := pushFleetRoster(n, FleetRoster{ManagedBy: ownID, Nodes: subset}); err != nil {
			log.Printf("fleet roster: push to %s: %v", n.Name, err)
		}
	}
	return nil
}
