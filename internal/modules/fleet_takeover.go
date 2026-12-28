package modules

import (
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"
)

// Forced takeover (#1494): the manager is gone (replaced, broken, moved) and
// cannot hand the fleet over. The double confirmation still holds, split:
//
//  1. On the new node its owner makes a claim and confirms the takeover by
//     typing the current manager's name. It only works while that manager
//     does not answer; if it does, the handover is the way.
//  2. Each member confirms on its own: the new manager takes a member over
//     only with that member's root password or owner token, which the
//     operator enters on the new manager. The roster push that follows
//     carries Takeover, and the member accepts it because the request is
//     authenticated as its owner. Members nobody re-authenticates keep
//     following the old manager, read only for the new one.
//
// When the old manager comes back it still believes it manages. Its next
// sync hits members that follow the new manager: they answer 403 "managed by
// X" and it records the conflict and stops managing (read only). It becomes
// a member only by an owner action on it (POST /api/fleet/leave), never on
// its own: a member answering for another manager is evidence, not consent,
// and a node that could step down by itself could be talked out of managing
// by anyone holding one member's password. No side pushes again on its own,
// so there is no ping-pong.

var (
	ErrFleetManagerReachable = errors.New("the fleet manager answers: hand the fleet over from it instead")
	ErrFleetNoManager        = errors.New("nobody manages this fleet: confirm the claim instead")
	ErrFleetTakeoverConfirm  = errors.New("type the current manager's name to confirm the takeover")
	ErrFleetNodeNotFound     = errors.New("fleet node not found")
)

const fleetManagerProbeTimeout = 3 * time.Second

// fleetManagerAnswersFn reports whether anything answers HTTP at the
// manager's address. Tests swap it.
var fleetManagerAnswersFn = fleetManagerAnswersProd

// SetFleetManagerProbeForTest swaps the manager liveness probe.
func SetFleetManagerProbeForTest(t testT, fn func(address string) bool) {
	t.Helper()
	old := fleetManagerAnswersFn
	fleetManagerAnswersFn = fn
	t.Cleanup(func() { fleetManagerAnswersFn = old })
}

// fleetManagerAnswersProd: any HTTP answer, whatever the status, means the
// panel is up. Same transport order as every fleet call.
func fleetManagerAnswersProd(address string) bool {
	host, ok := fleetTargetHost(address)
	if !ok {
		return false
	}
	insecureTLS, plain, err := newFleetClients(nil, fleetManagerProbeTimeout)
	if err != nil {
		return false
	}
	for _, a := range []struct {
		base   string
		client *http.Client
	}{
		{"https://" + host, insecureTLS},
		{"http://" + host, plain},
	} {
		resp, err := a.client.Get(a.base + "/api/me")
		if err != nil {
			continue
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
		resp.Body.Close()
		return true
	}
	return false
}

// FleetTakeoverResult is the answer to POST /api/fleet/takeover.
type FleetTakeoverResult struct {
	Status   string          `json:"status"`
	Manager  FleetManagerRef `json:"manager"`
	Previous FleetManagerRef `json:"previous"`
	// PendingMembers is every member: none follows this node until its
	// password or owner token is entered here.
	PendingMembers int `json:"needs_password"`
}

// fleetConfirmMatches compares the typed confirmation with the manager's id
// and name, ignoring case and surrounding spaces.
func fleetConfirmMatches(typed string, m FleetManagerRef) bool {
	typed = strings.TrimSpace(typed)
	if typed == "" {
		return false
	}
	return strings.EqualFold(typed, m.ID) || strings.EqualFold(typed, strings.TrimSpace(m.Name))
}

// TakeoverFleet makes this node the manager of the fleet its roster knows,
// after a claim, while the current manager does not answer. Every member
// stays as it was and shows needs_password until its owner credentials are
// entered here (AuthorizeFleetNode).
func TakeoverFleet(code, confirm string) (FleetTakeoverResult, error) {
	fleetClaimMu.Lock()
	defer fleetClaimMu.Unlock()
	c := liveFleetClaim()
	if c == nil || c.result != nil {
		return FleetTakeoverResult{}, ErrFleetClaimInvalid
	}
	sum := sha256.Sum256([]byte(normalizeFleetCode(code)))
	if subtle.ConstantTimeCompare(sum[:], c.hash[:]) != 1 {
		failFleetClaim(c)
		return FleetTakeoverResult{}, ErrFleetClaimInvalid
	}
	if c.fromAddress == "" {
		return FleetTakeoverResult{}, ErrFleetNoManager
	}
	cfg, err := LoadFleetConfig()
	if err != nil {
		return FleetTakeoverResult{}, err
	}
	if cfg.SupersededBy != "" {
		fleetClaimCur = nil
		return FleetTakeoverResult{}, ErrFleetSuperseded
	}
	if cfg.Manager || FleetWritesAllowed() {
		fleetClaimCur = nil
		return FleetTakeoverResult{}, ErrFleetAlreadyManager
	}
	prev := FleetManagerRef{ID: cfg.ManagedBy, Name: c.fromAddress, Address: c.fromAddress}
	if m := fleetManagerOf(cfg); m != nil {
		prev = *m
		if prev.Address == "" {
			prev.Address = c.fromAddress
		}
	}
	if !fleetConfirmMatches(confirm, prev) {
		return FleetTakeoverResult{}, ErrFleetTakeoverConfirm
	}
	if fleetManagerAnswersFn(c.fromAddress) {
		return FleetTakeoverResult{}, ErrFleetManagerReachable
	}
	// Read again: a roster may have arrived while the manager was asked.
	fleetConfigMu.Lock()
	defer fleetConfigMu.Unlock()
	asked := cfg.ManagedBy
	if cfg, err = LoadFleetConfig(); err != nil {
		return FleetTakeoverResult{}, err
	}
	if cfg.ManagedBy != asked {
		// Another manager took this node meanwhile, and it does answer.
		return FleetTakeoverResult{}, ErrFleetManagerReachable
	}
	nodes := make([]FleetNode, 0, len(cfg.Nodes))
	for _, n := range cfg.Nodes {
		n.Password, n.TakeOver = "", false
		nodes = append(nodes, n)
	}
	next := FleetConfig{Nodes: nodes, Manager: true, SelfToken: cfg.SelfToken, PendingRevocations: cfg.PendingRevocations}
	if err := SaveFleetConfig(next); err != nil {
		return FleetTakeoverResult{}, err
	}
	if err := dropFleetManagerTokens(); err != nil {
		log.Printf("fleet: drop the old manager's tokens after the takeover: %v", err)
	}
	fleetClaimCur = nil
	resetUsteerPreflightCache()
	return FleetTakeoverResult{
		Status:         "manager",
		Manager:        fleetSelfRef(),
		Previous:       prev,
		PendingMembers: len(nodes),
	}, nil
}

// AuthorizeFleetNode stores a member's root password or owner token on the
// manager and takes the member over: the roster push carries Takeover and
// the member accepts it because it is authenticated as its owner. The
// credential is checked before it is stored. Returns the member's answer.
func AuthorizeFleetNode(id, address, password string) error {
	id, address, password = strings.TrimSpace(id), strings.TrimSpace(address), strings.TrimSpace(password)
	if id == "" || password == "" {
		return fmt.Errorf("id and password required")
	}
	release, err := holdFleetMembers()
	if err != nil {
		return err
	}
	defer release()
	prev, stored, replaced, err := storeFleetNodeCredentials(id, address, password)
	if err != nil {
		return err
	}
	results, err := syncFleetRoster()
	pushErr, pushed := results[id]
	switch {
	case err != nil:
	case !pushed:
		err = fmt.Errorf("this node does not manage the fleet")
	default:
		err = pushErr
	}
	if err != nil && !replaced {
		// A credential the member did not accept as its owner's (a viewer
		// token, for one) must not make it look managed: put the old back.
		// Not when the new token replaced the old one on the member: that
		// one is dead, and the new one was checked as an owner's.
		restoreFleetNodeCredentials(prev)
		if stored.Password != password {
			revokeFleetManagerToken(stored)
		}
	}
	return err
}

// storeFleetNodeCredentials checks a member's credential and stores it, a
// password as the token it is exchanged for. prev is the entry before, and
// replaced means that its token no longer works.
func storeFleetNodeCredentials(id, address, password string) (prev, stored FleetNode, replaced bool, err error) {
	mu := fleetMemberLock(id)
	mu.Lock()
	defer mu.Unlock()
	cfg, err := LoadFleetConfig()
	if err != nil {
		return prev, stored, false, err
	}
	found := false
	for _, n := range cfg.Nodes {
		if n.ID == id {
			prev, found = n, true
		}
	}
	if !found {
		return prev, stored, false, ErrFleetNodeNotFound
	}
	if address == "" {
		address = prev.Address
	}
	stored = FleetNode{ID: id, Name: prev.Name, Address: address, Password: password, TakeOver: true, CertSHA256: prev.CertSHA256}
	cert := stored.cert()
	client, base, err := fleetLogin(address, password, cert, 8*time.Second)
	if err != nil {
		return prev, stored, false, err
	}
	if fleetHTTPSOnly(base) && cert != nil {
		stored.CertSHA256 = cert.fingerprint()
	}
	if !isFleetToken(password) {
		token, dropped, err := mintFleetManagerToken(id, client, base)
		if err != nil {
			log.Printf("fleet: keeping the password of %s: %v", prev.Name, err)
		} else {
			stored.Password = token
		}
		replaced = dropped
	}
	return prev, stored, replaced, setFleetNodeCredentials(stored)
}

func restoreFleetNodeCredentials(prev FleetNode) {
	if err := setFleetNodeCredentials(prev); err != nil {
		log.Printf("fleet: restore %s credentials: %v", prev.ID, err)
	}
}

func setFleetNodeCredentials(node FleetNode) error {
	fleetConfigMu.Lock()
	defer fleetConfigMu.Unlock()
	cfg, err := LoadFleetConfig()
	if err != nil {
		return err
	}
	for i := range cfg.Nodes {
		if cfg.Nodes[i].ID == node.ID {
			cfg.Nodes[i].Address, cfg.Nodes[i].Password, cfg.Nodes[i].TakeOver = node.Address, node.Password, node.TakeOver
			cfg.Nodes[i].CertSHA256 = node.CertSHA256
			return SaveFleetConfig(cfg)
		}
	}
	return ErrFleetNodeNotFound
}

// FleetLeaveResult is the answer to POST /api/fleet/leave.
type FleetLeaveResult struct {
	Status    string `json:"status"` // "member" or "detached"
	ManagedBy string `json:"managed_by,omitempty"`
}

// LeaveFleet is an owner action on this node. A superseded manager becomes a
// member of the manager its fleet follows now, keeping no password. Any
// other member detaches: its roster is cleared and the manager loses its
// token, or its next sync would bring the node back. An active manager with
// members refuses: it would orphan them, the handover is the way.
func LeaveFleet() (FleetLeaveResult, error) {
	fleetHandoverMu.Lock()
	defer fleetHandoverMu.Unlock()
	fleetConfigMu.Lock()
	defer fleetConfigMu.Unlock()
	cfg, err := LoadFleetConfig()
	if err != nil {
		return FleetLeaveResult{}, err
	}
	if cfg.SupersededBy != "" {
		nodes := make([]FleetNode, 0, len(cfg.Nodes))
		for _, n := range cfg.Nodes {
			n.Password, n.TakeOver, n.CertSHA256 = "", false, ""
			nodes = append(nodes, n)
		}
		next := FleetConfig{
			Nodes: nodes, ManagedBy: cfg.SupersededBy, SelfToken: cfg.SelfToken,
			PendingRevocations: cfg.PendingRevocations,
		}
		if err := SaveFleetConfig(next); err != nil {
			return FleetLeaveResult{}, err
		}
		resetUsteerPreflightCache()
		return FleetLeaveResult{Status: "member", ManagedBy: next.ManagedBy}, nil
	}
	if (cfg.Manager || (cfg.ManagedBy == "" && FleetWritesAllowed())) && len(cfg.Nodes) > 0 {
		return FleetLeaveResult{}, ErrFleetIsManager
	}
	// First, so that a node that says it left is out of the manager's reach.
	if err := dropFleetManagerTokens(); err != nil {
		return FleetLeaveResult{}, fmt.Errorf("remove the manager's token: %w", err)
	}
	if err := SaveFleetConfig(FleetConfig{SelfToken: cfg.SelfToken, PendingRevocations: cfg.PendingRevocations}); err != nil {
		return FleetLeaveResult{}, err
	}
	resetUsteerPreflightCache()
	return FleetLeaveResult{Status: "detached"}, nil
}

// StartFleetRosterBootSync syncs the roster once after boot on a manager, so
// a manager that was away learns at once whether its fleet moved on.
func StartFleetRosterBootSync(delay time.Duration) {
	go func() {
		time.Sleep(delay)
		retryPendingFleetRevocations()
		if !FleetWritesAllowed() {
			return
		}
		if err := SyncFleetRoster(); err != nil {
			log.Printf("fleet roster boot sync: %v", err)
		}
	}()
}
