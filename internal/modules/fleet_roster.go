package modules

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gnacho/netgrip/internal/auth"
)

// Fleet membership roster (#1303).
//
// The gateway owns fleet.json with an owner credential of every member and is
// the only node that may write to peers. On every membership change it pushes
// a roster to each member: every other member (the gateway included) with its
// address and a viewer token for reads. Non-gateway nodes never receive those
// credentials; they can read every peer with Authorization: Bearer, and the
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
	// Takeover marks a push that follows an operator action with this
	// member's own root password or owner token on the manager (#1494): the
	// owner authentication is the member's consent to change manager. A
	// routine sync never sets it, so a manager the fleet moved away from
	// cannot take a member back by syncing.
	Takeover bool `json:"takeover,omitempty"`
}

// FleetManagedByError is a member refusing a roster from a manager it no
// longer follows. Self is set when the refusing node manages a fleet itself.
type FleetManagedByError struct {
	ID   string `json:"managed_by"`
	Name string `json:"manager_name"`
	Self bool   `json:"-"`
}

func (e *FleetManagedByError) Error() string {
	name := e.Name
	if name == "" {
		name = e.ID
	}
	if e.Self {
		return "managed by " + name + " (it manages its own fleet)"
	}
	return "managed by " + name
}

// Is keeps errors.Is(err, ErrFleetIsManager) working for a manager's refusal.
func (e *FleetManagedByError) Is(target error) bool { return e.Self && target == ErrFleetIsManager }

// FleetRosterApplied tells the caller whether a push changed the manager.
type FleetRosterApplied struct {
	PreviousManager string
	TookOver        bool
}

// Fleet gateway seams: tests swap them for deterministic answers.
var (
	fleetGatewayFn    = func() bool { return ProbeMode().Role == "router" }
	fleetOwnIDFn      = func() (string, string) { return ownFleetIdentityProd() }
	fleetOwnAddrFn    = func() string { return ownFleetAddressProd() }
	fleetTokenCheckFn = func(n FleetNode) bool {
		if strings.TrimSpace(n.FleetToken) == "" {
			return false
		}
		_, _, err := fleetTokenLogin(n.Address, n.FleetToken, n.cert(), 4*time.Second)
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
		fleetTokenCheckFn = func(n FleetNode) bool { return tokenWorks(n.Address, n.FleetToken) }
	}
}

// FleetWritesAllowed reports whether this node may change fleet membership
// and act on peers. The explicit manager flag wins (#1494); a node that
// received a roster is a member; otherwise the gateway (role router) manages,
// which is how every fleet worked before the flag existed.
func FleetWritesAllowed() bool {
	cfg, err := LoadFleetConfig()
	if err == nil {
		// A manager the fleet moved away from stays read only until its
		// owner leaves (#1494): no fighting over the members.
		if cfg.SupersededBy != "" {
			return false
		}
		if cfg.Manager {
			return true
		}
		if cfg.ManagedBy != "" {
			return false
		}
	}
	return fleetGatewayFn()
}

var (
	// fleetReadTokenMu makes the delete and the add of MintFleetReadToken one
	// step: a second call in between failed with "already exists".
	fleetReadTokenMu sync.Mutex
	// fleetSyncMu lets one roster sync run at a time. Two at once each replace
	// the read token the other has just handed out. It is held while talking
	// to the members, so never take it with fleetConfigMu held.
	fleetSyncMu sync.Mutex
)

// MintFleetReadToken replaces the reserved fleet-read viewer token on this
// node and returns the plaintext once. Previous tokens stop working.
func MintFleetReadToken() (string, error) {
	fleetReadTokenMu.Lock()
	defer fleetReadTokenMu.Unlock()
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
	client, base, err := fleetManagerLogin(node, 8*time.Second)
	if err != nil {
		return "", err
	}
	resp, err := client.Post(base+"/api/fleet/read-token", "application/json", bytes.NewReader([]byte("{}")))
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, fleetReplyMaxBytes))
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
	client, base, err := fleetManagerLogin(node, 8*time.Second)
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
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode == http.StatusForbidden {
		var other FleetManagedByError
		if json.Unmarshal(data, &other) == nil && other.ID != "" {
			return &other
		}
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("roster HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(data)))
	}
	return nil
}

// ApplyFleetRoster stores the manager-pushed membership on a member. Root
// passwords are never part of a roster; only viewer tokens are kept.
//
// The route needs an owner session on this node. A push from another manager
// than the one this node follows is accepted only as a takeover (the
// operator gave the new manager this node's owner credentials) or when it
// comes from the same host (the manager was renamed). Anything else is a
// stale manager syncing: refused with FleetManagedByError, so it learns who
// manages now and never takes the member back silently.
func ApplyFleetRoster(r FleetRoster) (FleetRosterApplied, error) {
	managedBy := strings.TrimSpace(r.ManagedBy)
	if managedBy == "" {
		return FleetRosterApplied{}, fmt.Errorf("managed_by is required")
	}
	fleetConfigMu.Lock()
	defer fleetConfigMu.Unlock()
	cur, err := LoadFleetConfig()
	if err != nil {
		return FleetRosterApplied{}, err
	}
	applied := FleetRosterApplied{PreviousManager: cur.ManagedBy}
	// A legacy gateway with members manages as much as an explicit manager.
	managing := cur.Manager || (cur.ManagedBy == "" && len(cur.Nodes) > 0 && fleetGatewayFn())
	switch {
	case managing && fleetHandoverInFlight():
	case managing && r.Takeover:
		applied.TookOver = true
	case managing:
		id, name := fleetOwnIDFn()
		return FleetRosterApplied{}, &FleetManagedByError{ID: id, Name: name, Self: true}
	case cur.ManagedBy != "" && cur.ManagedBy != managedBy:
		if !r.Takeover && !fleetSameManagerHost(cur, r) {
			m := fleetManagerOf(cur)
			return FleetRosterApplied{}, &FleetManagedByError{ID: m.ID, Name: m.Name}
		}
		applied.TookOver = r.Takeover
	}
	if managing {
		applied.PreviousManager, _ = fleetOwnIDFn()
	}
	nodes := make([]FleetNode, 0, len(r.Nodes))
	for _, n := range r.Nodes {
		id := strings.TrimSpace(n.ID)
		address := strings.TrimSpace(n.Address)
		if id == "" || address == "" {
			return FleetRosterApplied{}, fmt.Errorf("roster node needs id and address")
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
	cfg := FleetConfig{Nodes: nodes, ManagedBy: managedBy, PendingRevocations: cur.PendingRevocations}
	if err := SaveFleetConfig(cfg); err != nil {
		return FleetRosterApplied{}, err
	}
	resetUsteerPreflightCache()
	return applied, nil
}

// fleetSameManagerHost reports whether a push under a new manager id comes
// from the host and port this member already follows: a renamed manager,
// not another.
func fleetSameManagerHost(cur FleetConfig, r FleetRoster) bool {
	hostPort := func(a string) string { return strings.ToLower(fleetHost(a)) }
	var known string
	for _, n := range cur.Nodes {
		if n.ID == cur.ManagedBy {
			known = hostPort(n.Address)
		}
	}
	if known == "" {
		return false
	}
	for _, n := range r.Nodes {
		if n.Gateway && hostPort(n.Address) == known {
			return true
		}
	}
	return false
}

// SyncFleetRoster makes every member aware of the whole membership. Only the
// manager calls it (after adding, removing or moving a node): it ensures each
// member has a reader token, then pushes the roster (every other member plus
// the manager itself) to each of them.
func SyncFleetRoster() error {
	retryPendingFleetRevocations()
	_, err := syncFleetRoster()
	return err
}

// loadFleetToSync returns the fleet with a working read token for this node.
// A new one is stored before the lock goes, so nobody else replaces it.
func loadFleetToSync() (FleetConfig, error) {
	fleetConfigMu.Lock()
	defer fleetConfigMu.Unlock()
	cfg, err := LoadFleetConfig()
	if err != nil || !fleetToSync(cfg) || fleetSelfTokenValid(cfg.SelfToken) {
		return cfg, err
	}
	if cfg.SelfToken, err = MintFleetReadToken(); err != nil {
		return cfg, fmt.Errorf("gateway fleet-read token: %w", err)
	}
	if err := SaveFleetConfig(cfg); err != nil {
		log.Printf("fleet roster: save gateway config: %v", err)
	}
	return cfg, nil
}

// fleetToSync reports whether this node has members of its own to sync.
func fleetToSync(cfg FleetConfig) bool {
	return cfg.ManagedBy == "" && cfg.SupersededBy == "" && len(cfg.Nodes) > 0
}

// saveMintedFleetTokens stores the tokens a sync minted, by node id, on the
// fleet as it is now: nodes may have been added, removed or moved while the
// sync was talking to the members.
func saveMintedFleetTokens(minted map[string]string) error {
	fleetConfigMu.Lock()
	defer fleetConfigMu.Unlock()
	cfg, err := LoadFleetConfig()
	if err != nil {
		return err
	}
	for i := range cfg.Nodes {
		if tok, ok := minted[cfg.Nodes[i].ID]; ok {
			cfg.Nodes[i].FleetToken = tok
		}
	}
	return SaveFleetConfig(cfg)
}

// syncFleetRoster returns the push result per member id. A member that
// answers "managed by X" means the fleet moved to X while this node was
// away: it is recorded and this node stops managing (FleetWritesAllowed)
// until its owner leaves. It never pushes again on its own, so a returning
// manager and the new one cannot ping-pong the members.
func syncFleetRoster() (map[string]error, error) {
	fleetSyncMu.Lock()
	defer fleetSyncMu.Unlock()
	cfg, err := loadFleetToSync()
	if err != nil {
		return nil, err
	}
	if !fleetToSync(cfg) {
		return nil, nil
	}
	ownID, ownName := fleetOwnIDFn()
	ownAddr := fleetOwnAddrFn()
	minted := map[string]string{}
	roster := []FleetRosterNode{{
		ID: ownID, Name: ownName, Address: ownAddr, FleetToken: cfg.SelfToken, Gateway: true,
	}}
	targets := make([]FleetNode, 0, len(cfg.Nodes))
	for i := range cfg.Nodes {
		n := &cfg.Nodes[i]
		if strings.TrimSpace(n.Password) == "" {
			continue
		}
		if !fleetTokenCheckFn(*n) {
			tok, err := mintPeerFleetToken(*n)
			if err != nil {
				log.Printf("fleet roster: could not mint read token on %s: %v", n.Name, err)
			} else {
				n.FleetToken = tok
				minted[n.ID] = tok
			}
		}
		roster = append(roster, FleetRosterNode{
			ID: n.ID, Name: n.Name, Address: n.Address, FleetToken: n.FleetToken,
		})
		targets = append(targets, *n)
	}
	if len(minted) > 0 {
		if err := saveMintedFleetTokens(minted); err != nil {
			log.Printf("fleet roster: save gateway config: %v", err)
		}
	}
	results := make(map[string]error, len(targets))
	var superseded *FleetManagedByError
	for _, n := range targets {
		subset := make([]FleetRosterNode, 0, len(roster)-1)
		for _, r := range roster {
			if r.ID != n.ID {
				subset = append(subset, r)
			}
		}
		err := pushFleetRoster(n, FleetRoster{ManagedBy: ownID, Nodes: subset, Takeover: n.TakeOver})
		results[n.ID] = err
		var other *FleetManagedByError
		switch {
		case err == nil:
		case errors.As(err, &other):
			log.Printf("fleet roster: %s is managed by %s now", n.Name, other.Error())
			if superseded == nil {
				superseded = other
			}
		default:
			log.Printf("fleet roster: push to %s: %v", n.Name, err)
		}
	}
	fleetConfigMu.Lock()
	after, err := LoadFleetConfig()
	if err != nil {
		fleetConfigMu.Unlock()
		return results, nil
	}
	dirty := false
	for i := range after.Nodes {
		if after.Nodes[i].TakeOver && results[after.Nodes[i].ID] == nil {
			if _, pushed := results[after.Nodes[i].ID]; pushed {
				after.Nodes[i].TakeOver = false
				dirty = true
			}
		}
	}
	newlySuperseded := false
	if superseded != nil && after.SupersededBy == "" {
		after.SupersededBy, after.SupersededName = superseded.ID, superseded.Name
		dirty = true
		newlySuperseded = true
		log.Printf("fleet roster: the fleet is now managed by %s; this node stops managing until its owner makes it a member (POST /api/fleet/leave)", superseded.Error())
	}
	if dirty {
		if err := SaveFleetConfig(after); err != nil {
			log.Printf("fleet roster: save after sync: %v", err)
		}
	}
	var revoke []FleetNode
	if newlySuperseded {
		// It knows who manages now; its owner tokens on the members are no
		// longer needed (#1723).
		for _, n := range after.Nodes {
			if isFleetToken(n.Password) {
				revoke = append(revoke, n)
			}
		}
	}
	fleetConfigMu.Unlock()
	for _, n := range revoke {
		revokeFleetManagerToken(n)
	}
	return results, nil
}
