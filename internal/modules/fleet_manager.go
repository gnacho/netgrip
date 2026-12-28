package modules

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Selectable fleet manager and handover (#1494).
//
// The node that manages the fleet holds an owner credential of every member.
// Before this, that was always the gateway (role router), so a fleet behind
// an ISP box had nobody to manage it, and the manager could never change.
//
// A handover needs both owners:
//
//  1. On the new node, its owner asks for a claim: a random code that lives
//     ten minutes in memory, single use.
//  2. On the current manager, its owner enters the new node and that code.
//     The manager seals its fleet (stored credentials included) with a key
//     derived from the code and posts it to the new node. The code itself is
//     never sent, so the payload is opaque to anyone on the path even when the
//     peer only serves plain HTTP; a successful open is the proof of the code.
//  3. The new node imports the fleet, becomes manager and pushes the roster.
//     The old manager steps down only after reading the new node's sealed OK.
//
// A node with no manager at all becomes manager of a fresh fleet with two
// owner actions on itself: the claim and its confirmation.

var (
	ErrFleetIsManager      = errors.New("this node manages its fleet: hand it over instead")
	ErrFleetAlreadyManager = errors.New("this node already manages the fleet")
	// ErrFleetSuperseded is also an ErrFleetAlreadyManager, with its text: only
	// the problem code tells them apart (#1498).
	ErrFleetSuperseded         = fmt.Errorf("%w", ErrFleetAlreadyManager)
	ErrFleetClaimInvalid       = errors.New("invalid or expired claim code")
	ErrFleetClaimNeedsHandover = errors.New("this fleet has a manager: enter the code on the current manager")
	ErrFleetHandoverBusy       = errors.New("a handover is already in progress")
)

const (
	fleetClaimTTL         = 10 * time.Minute
	fleetClaimMaxFailures = 5
	fleetClaimBytes       = 20 // 160 bits
	fleetHandoverSalt     = "netgrip-fleet-handover-v1"
	fleetAADRequest       = "netgrip fleet handover request"
	fleetAADResponse      = "netgrip fleet handover response"
)

// FleetManagerRef names the node that manages a fleet.
type FleetManagerRef struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Address string `json:"address"`
}

// FleetOverview is GET /api/fleet.
type FleetOverview struct {
	Nodes     []FleetNodeStatus `json:"nodes"`
	CanManage bool              `json:"can_manage"`
	ManagedBy string            `json:"managed_by"`
	// Manager is nil when nobody manages this node's fleet.
	Manager *FleetManagerRef `json:"manager"`
	// Self is how this node names itself to the fleet.
	Self FleetManagerRef `json:"self"`
	// SupersededBy is set on a manager whose members follow another manager
	// now: it is read only until its owner makes it a member.
	SupersededBy *FleetManagerRef `json:"superseded_by,omitempty"`
}

// FleetClaim is the answer to POST /api/fleet/claim. The code is shown once.
type FleetClaim struct {
	Code        string `json:"code"`
	ExpiresIn   int    `json:"expires_in"`
	FromAddress string `json:"from_address"`
}

// FleetSealed is the body of POST /api/fleet/claim/complete, both ways:
// AES-256-GCM under a key derived from the claim code.
type FleetSealed struct {
	V     int    `json:"v"`
	Nonce []byte `json:"nonce"`
	Box   []byte `json:"box"`
}

// fleetHandoverPayload is what the old manager seals for the new one.
type fleetHandoverPayload struct {
	From     FleetNode   `json:"from"`
	Nodes    []FleetNode `json:"nodes"`
	TargetID string      `json:"target_id,omitempty"`
}

// FleetHandoverResult is the new manager's sealed answer.
type FleetHandoverResult struct {
	Manager    FleetManagerRef `json:"manager"`
	FleetToken string          `json:"fleet_token,omitempty"`
	Imported   int             `json:"imported"`
}

type fleetClaim struct {
	hash        [32]byte
	key         []byte
	fromAddress string
	expires     time.Time
	failures    int
	result      *FleetHandoverResult
}

var (
	fleetClaimMu   sync.Mutex
	fleetClaimCur  *fleetClaim
	fleetClaimNow            = time.Now
	fleetClaimRand io.Reader = rand.Reader

	fleetHandoverMu     sync.Mutex
	fleetHandoverActive atomic.Bool
)

// SetFleetClaimClockForTest swaps the claim clock for the test duration and
// drops any pending claim.
func SetFleetClaimClockForTest(t testT, now func() time.Time) {
	t.Helper()
	fleetClaimMu.Lock()
	old := fleetClaimNow
	fleetClaimNow = now
	fleetClaimCur = nil
	fleetClaimMu.Unlock()
	t.Cleanup(func() {
		fleetClaimMu.Lock()
		fleetClaimNow = old
		fleetClaimCur = nil
		fleetClaimMu.Unlock()
	})
}

func fleetHandoverInFlight() bool { return fleetHandoverActive.Load() }

// normalizeFleetCode accepts the code as shown (groups of four) or typed
// without separators or in lower case.
func normalizeFleetCode(code string) string {
	var b strings.Builder
	for _, r := range strings.ToUpper(code) {
		if r == '-' || r == ' ' || r == '\t' {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func groupFleetCode(code string) string {
	var parts []string
	for len(code) > 4 {
		parts = append(parts, code[:4])
		code = code[4:]
	}
	parts = append(parts, code)
	return strings.Join(parts, "-")
}

func fleetHandoverKey(code string) ([]byte, error) {
	return hkdf.Key(sha256.New, []byte(normalizeFleetCode(code)), []byte(fleetHandoverSalt), "fleet handover", 32)
}

func sealFleet(key []byte, aad string, v any) (FleetSealed, error) {
	plain, err := json.Marshal(v)
	if err != nil {
		return FleetSealed{}, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return FleetSealed{}, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return FleetSealed{}, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return FleetSealed{}, err
	}
	return FleetSealed{V: 1, Nonce: nonce, Box: gcm.Seal(nil, nonce, plain, []byte(aad))}, nil
}

func openFleet(key []byte, aad string, s FleetSealed, v any) error {
	if s.V != 1 {
		return fmt.Errorf("unsupported handover version %d", s.V)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return err
	}
	if len(s.Nonce) != gcm.NonceSize() {
		return ErrFleetClaimInvalid
	}
	plain, err := gcm.Open(nil, s.Nonce, s.Box, []byte(aad))
	if err != nil {
		return ErrFleetClaimInvalid
	}
	return json.Unmarshal(plain, v)
}

// fleetBareHost is the host of a fleet address without scheme or port: a
// claim may name the manager as "192.168.1.1" while it calls itself
// "192.168.1.1:8090".
func fleetBareHost(address string) string {
	host := fleetHost(address)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	return strings.ToLower(strings.Trim(host, "[]"))
}

// fleetManagerOf names the manager this node's config points at.
func fleetManagerOf(cfg FleetConfig) *FleetManagerRef {
	if cfg.ManagedBy == "" {
		return nil
	}
	for _, n := range cfg.Nodes {
		if n.ID == cfg.ManagedBy {
			return &FleetManagerRef{ID: n.ID, Name: n.Name, Address: n.Address}
		}
	}
	return &FleetManagerRef{ID: cfg.ManagedBy, Name: cfg.ManagedBy}
}

func fleetSelfRef() FleetManagerRef {
	id, name := fleetOwnIDFn()
	return FleetManagerRef{ID: id, Name: name, Address: fleetOwnAddrFn()}
}

// GetFleetOverview is the fleet list plus who manages it.
func GetFleetOverview() (FleetOverview, error) {
	nodes, err := ListFleet()
	if err != nil {
		return FleetOverview{}, err
	}
	cfg, _ := LoadFleetConfig()
	out := FleetOverview{
		Nodes:     nodes,
		CanManage: FleetWritesAllowed(),
		ManagedBy: cfg.ManagedBy,
		Self:      fleetSelfRef(),
	}
	if cfg.SupersededBy != "" {
		ref := FleetManagerRef{ID: cfg.SupersededBy, Name: cfg.SupersededName}
		for _, n := range cfg.Nodes {
			if n.ID == ref.ID {
				ref.Name, ref.Address = n.Name, n.Address
			}
		}
		if ref.Name == "" {
			ref.Name = ref.ID
		}
		out.SupersededBy = &ref
	}
	if out.CanManage || cfg.Manager {
		self := out.Self
		out.Manager = &self
		passwords := make(map[string]bool, len(cfg.Nodes))
		for _, n := range cfg.Nodes {
			passwords[n.ID] = strings.TrimSpace(n.Password) != ""
		}
		for i := range out.Nodes {
			out.Nodes[i].NeedsPassword = !passwords[out.Nodes[i].ID]
		}
	} else {
		out.Manager = fleetManagerOf(cfg)
		if out.Manager != nil {
			for i := range out.Nodes {
				out.Nodes[i].Manager = out.Nodes[i].ID == out.Manager.ID
			}
		}
	}
	return out, nil
}

// CreateFleetClaim starts a claim on the node that wants to manage the fleet.
// fromAddress is the current manager; empty means the manager this node's
// roster names, or a fresh fleet when there is none. A new claim replaces a
// pending one.
func CreateFleetClaim(fromAddress string) (FleetClaim, error) {
	if FleetWritesAllowed() {
		return FleetClaim{}, ErrFleetAlreadyManager
	}
	cfg, err := LoadFleetConfig()
	if err != nil {
		return FleetClaim{}, err
	}
	if cfg.SupersededBy != "" {
		// A superseded manager first becomes a member (POST /api/fleet/leave).
		return FleetClaim{}, ErrFleetSuperseded
	}
	if cfg.Manager {
		return FleetClaim{}, ErrFleetAlreadyManager
	}
	from := strings.TrimSpace(fromAddress)
	if from == "" {
		if m := fleetManagerOf(cfg); m != nil {
			from = m.Address
		}
	}
	raw := make([]byte, fleetClaimBytes)
	if _, err := io.ReadFull(fleetClaimRand, raw); err != nil {
		return FleetClaim{}, err
	}
	code := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(raw)
	key, err := fleetHandoverKey(code)
	if err != nil {
		return FleetClaim{}, err
	}
	fleetClaimMu.Lock()
	fleetClaimCur = &fleetClaim{
		hash:        sha256.Sum256([]byte(code)),
		key:         key,
		fromAddress: from,
		expires:     fleetClaimNow().Add(fleetClaimTTL),
	}
	fleetClaimMu.Unlock()
	return FleetClaim{Code: groupFleetCode(code), ExpiresIn: int(fleetClaimTTL.Seconds()), FromAddress: from}, nil
}

// liveFleetClaim returns the pending claim, dropping an expired one. Call
// with fleetClaimMu held.
func liveFleetClaim() *fleetClaim {
	c := fleetClaimCur
	if c == nil {
		return nil
	}
	if !fleetClaimNow().Before(c.expires) {
		fleetClaimCur = nil
		return nil
	}
	return c
}

// failFleetClaim counts a wrong code; too many burn the claim, whatever
// address they came from. Call with fleetClaimMu held.
func failFleetClaim(c *fleetClaim) {
	c.failures++
	if c.failures >= fleetClaimMaxFailures && fleetClaimCur == c {
		fleetClaimCur = nil
	}
}

// ConfirmFleetClaim completes a claim locally: only for a node without a
// manager, whose claim named no current manager. It is the second owner
// action that makes this node the manager of a fresh fleet.
func ConfirmFleetClaim(code string) error {
	fleetClaimMu.Lock()
	defer fleetClaimMu.Unlock()
	c := liveFleetClaim()
	if c == nil || c.result != nil {
		return ErrFleetClaimInvalid
	}
	sum := sha256.Sum256([]byte(normalizeFleetCode(code)))
	if subtle.ConstantTimeCompare(sum[:], c.hash[:]) != 1 {
		failFleetClaim(c)
		return ErrFleetClaimInvalid
	}
	if c.fromAddress != "" {
		return ErrFleetClaimNeedsHandover
	}
	if FleetWritesAllowed() {
		fleetClaimCur = nil
		return ErrFleetAlreadyManager
	}
	fleetConfigMu.Lock()
	defer fleetConfigMu.Unlock()
	cfg, err := LoadFleetConfig()
	if err != nil {
		return err
	}
	if cfg.ManagedBy != "" {
		return ErrFleetClaimNeedsHandover
	}
	cfg.Manager = true
	if cfg.Nodes == nil {
		cfg.Nodes = []FleetNode{}
	}
	if err := SaveFleetConfig(cfg); err != nil {
		return err
	}
	fleetClaimCur = nil
	return nil
}

// CompleteFleetHandover is the new node's side of a handover. The sealed
// request proves the code. imported is false when this is a retry of a
// handover already completed with the same code: the stored answer is sent
// again and nothing is imported twice.
func CompleteFleetHandover(req FleetSealed) (resp FleetSealed, imported bool, err error) {
	fleetClaimMu.Lock()
	defer fleetClaimMu.Unlock()
	c := liveFleetClaim()
	if c == nil {
		return FleetSealed{}, false, ErrFleetClaimInvalid
	}
	var payload fleetHandoverPayload
	if err := openFleet(c.key, fleetAADRequest, req, &payload); err != nil {
		failFleetClaim(c)
		return FleetSealed{}, false, ErrFleetClaimInvalid
	}
	if c.result != nil {
		out, err := sealFleet(c.key, fleetAADResponse, c.result)
		return out, false, err
	}
	if c.fromAddress != "" && fleetBareHost(payload.From.Address) != fleetBareHost(c.fromAddress) {
		return FleetSealed{}, false, fmt.Errorf("%w: the claim was made for the manager at %s", ErrFleetClaimInvalid, c.fromAddress)
	}
	result, err := importFleetHandover(payload)
	if err != nil {
		return FleetSealed{}, false, err
	}
	c.result = &result
	out, err := sealFleet(c.key, fleetAADResponse, result)
	return out, true, err
}

// importFleetHandover makes this node the manager of the fleet it received:
// every node but itself, the old manager as a member, and any member this
// node already managed with a password (two fleets merging).
func importFleetHandover(p fleetHandoverPayload) (FleetHandoverResult, error) {
	if strings.TrimSpace(p.From.ID) == "" || strings.TrimSpace(p.From.Address) == "" {
		return FleetHandoverResult{}, fmt.Errorf("handover without the old manager's id and address")
	}
	fleetConfigMu.Lock()
	defer fleetConfigMu.Unlock()
	cfg, err := LoadFleetConfig()
	if err != nil {
		return FleetHandoverResult{}, err
	}
	self := fleetSelfRef()
	isSelf := func(n FleetNode) bool {
		if n.ID == self.ID || (p.TargetID != "" && n.ID == p.TargetID) {
			return true
		}
		return self.Address != "" && fleetHost(n.Address) == fleetHost(self.Address)
	}
	merged := make([]FleetNode, 0, len(p.Nodes)+1)
	seen := map[string]bool{}
	add := func(n FleetNode) {
		n.ID, n.Address = strings.TrimSpace(n.ID), strings.TrimSpace(n.Address)
		if n.ID == "" || n.Address == "" || seen[n.ID] || isSelf(n) {
			return
		}
		if strings.TrimSpace(n.Name) == "" {
			n.Name = n.Address
		}
		// The members still follow the old manager: the credentials it
		// handed over are their owners' consent to follow this one.
		n.TakeOver = strings.TrimSpace(n.Password) != ""
		seen[n.ID] = true
		merged = append(merged, n)
	}
	add(p.From)
	for _, n := range p.Nodes {
		add(n)
	}
	for _, n := range cfg.Nodes {
		if strings.TrimSpace(n.Password) != "" {
			add(n)
		}
	}
	token := cfg.SelfToken
	if !fleetSelfTokenValid(token) {
		if token, err = MintFleetReadToken(); err != nil {
			return FleetHandoverResult{}, fmt.Errorf("fleet-read token: %w", err)
		}
	}
	if err := SaveFleetConfig(FleetConfig{Nodes: merged, Manager: true, SelfToken: token, PendingRevocations: cfg.PendingRevocations}); err != nil {
		return FleetHandoverResult{}, err
	}
	if err := dropFleetManagerTokens(); err != nil {
		log.Printf("fleet: drop the old manager's tokens after the handover: %v", err)
	}
	return FleetHandoverResult{Manager: self, FleetToken: token, Imported: len(merged)}, nil
}

// FleetHandoverError says where a handover stopped, as a stable problem code
// for the panel and the phone.
type FleetHandoverError struct {
	Problem    string
	PeerStatus int
	Msg        string
}

func (e *FleetHandoverError) Error() string { return e.Msg }

const (
	FleetHandoverUnreachable  = "unreachable"
	FleetHandoverCodeRejected = "code_rejected"
	FleetHandoverThrottled    = "throttled"
	FleetHandoverPeerError    = "peer_error"
	FleetHandoverLocalSave    = "local_save"
)

// HandoverFleet is the current manager's side: it hands the fleet to the
// node at toAddress, proven by the code its owner read there. toID is this
// fleet's id for that node, when it is already a member. selfPassword, when
// the owner typed it, lets the new manager keep managing this node too.
//
// Nothing changes here until the new node answered with a sealed OK. If that
// answer is lost, this node is still the manager while the new one already
// is: retrying with the same code within its ten minutes gets the stored
// answer back and finishes the step down without importing twice.
func HandoverFleet(toAddress, toID, code, selfPassword string) (FleetHandoverResult, error) {
	toAddress, toID = strings.TrimSpace(toAddress), strings.TrimSpace(toID)
	if toAddress == "" || normalizeFleetCode(code) == "" {
		return FleetHandoverResult{}, fmt.Errorf("to_address and code required")
	}
	if _, ok := fleetTargetHost(toAddress); !ok {
		return FleetHandoverResult{}, fmt.Errorf("to_address must be host or host:port")
	}
	if !fleetHandoverMu.TryLock() {
		return FleetHandoverResult{}, ErrFleetHandoverBusy
	}
	defer fleetHandoverMu.Unlock()
	// Nothing about the members changes until this ends: what the new manager
	// receives is what this node had.
	fleetMembersMu.Lock()
	defer fleetMembersMu.Unlock()
	fleetSyncMu.Lock()
	defer fleetSyncMu.Unlock()

	cfg, err := LoadFleetConfig()
	if err != nil {
		return FleetHandoverResult{}, err
	}
	if !fleetSelfTokenValid(cfg.SelfToken) {
		tok, err := MintFleetReadToken()
		if err != nil {
			return FleetHandoverResult{}, fmt.Errorf("fleet-read token: %w", err)
		}
		// Kept in memory until the commit below: a failed handover leaves
		// fleet.json as it was, and the next roster sync mints again.
		cfg.SelfToken = tok
	}
	self := fleetSelfRef()
	key, err := fleetHandoverKey(code)
	if err != nil {
		return FleetHandoverResult{}, err
	}
	sealed, err := sealFleet(key, fleetAADRequest, fleetHandoverPayload{
		From: FleetNode{
			ID: self.ID, Name: self.Name, Address: self.Address,
			FleetToken: cfg.SelfToken, Password: selfPassword,
		},
		Nodes:    cfg.Nodes,
		TargetID: toID,
	})
	if err != nil {
		return FleetHandoverResult{}, err
	}

	fleetHandoverActive.Store(true)
	defer fleetHandoverActive.Store(false)
	answer, err := postFleetHandover(toAddress, sealed, 15*time.Second)
	if err != nil {
		return FleetHandoverResult{}, err
	}
	var result FleetHandoverResult
	if err := openFleet(key, fleetAADResponse, answer, &result); err != nil || strings.TrimSpace(result.Manager.ID) == "" {
		return FleetHandoverResult{}, &FleetHandoverError{Problem: FleetHandoverPeerError, Msg: "the new manager's answer could not be verified"}
	}
	if strings.TrimSpace(result.Manager.Address) == "" {
		result.Manager.Address = toAddress
	}

	nodes := make([]FleetNode, 0, len(cfg.Nodes)+1)
	for _, n := range cfg.Nodes {
		if n.ID == toID || n.ID == result.Manager.ID {
			continue
		}
		nodes = append(nodes, FleetNode{ID: n.ID, Name: n.Name, Address: n.Address, FleetToken: n.FleetToken})
	}
	nodes = append(nodes, FleetNode{
		ID: result.Manager.ID, Name: result.Manager.Name, Address: result.Manager.Address, FleetToken: result.FleetToken,
	})
	var target *FleetNode
	for i := range cfg.Nodes {
		n := cfg.Nodes[i]
		if (toID != "" && n.ID == toID) || n.ID == result.Manager.ID || fleetHost(n.Address) == fleetHost(toAddress) {
			target = &n
			break
		}
	}
	fleetConfigMu.Lock()
	member := FleetConfig{Nodes: nodes, ManagedBy: result.Manager.ID, PendingRevocations: cfg.PendingRevocations}
	if cur, err := LoadFleetConfig(); err == nil && cur.ManagedBy == result.Manager.ID {
		member = cur // its first roster got here before: newer than ours
	}
	member.SelfToken = cfg.SelfToken
	err = SaveFleetConfig(member)
	fleetConfigMu.Unlock()
	if err != nil {
		return result, &FleetHandoverError{
			Problem: FleetHandoverLocalSave,
			Msg:     fmt.Sprintf("%s is now the manager, but this node could not record it (%v): retry with the same code", result.Manager.Name, err),
		}
	}
	// The new manager is no longer a member: this manager's token on it is
	// no longer needed.
	if err := dropFleetManagerTokens(); err != nil {
		log.Printf("fleet: drop fleet tokens after handing over: %v", err)
	}
	if target != nil {
		revokeFleetManagerToken(*target)
	}
	return result, nil
}

// fleetTargetHost accepts only host or host:port (a scheme is stripped): no
// user info, path, query or fragment can ride along into the handover URL.
func fleetTargetHost(address string) (string, bool) {
	host := fleetHost(address)
	if host == "" || strings.ContainsAny(host, "/@?#\\ \t") {
		return "", false
	}
	u, err := url.Parse("http://" + host)
	if err != nil || u.Host != host || u.Hostname() == "" {
		return "", false
	}
	return u.Host, true
}

// postFleetHandover sends the sealed fleet with the same transport policy as
// every other fleet call: HTTPS first (self-signed by design), then HTTP. The
// body is sealed, so neither carries the code or a credential in clear.
func postFleetHandover(address string, body FleetSealed, timeout time.Duration) (FleetSealed, error) {
	host, ok := fleetTargetHost(address)
	if !ok {
		return FleetSealed{}, &FleetHandoverError{Problem: FleetHandoverUnreachable, Msg: "invalid address"}
	}
	insecureTLS, plain, err := newFleetClients(nil, timeout)
	if err != nil {
		return FleetSealed{}, err
	}
	data, err := json.Marshal(body)
	if err != nil {
		return FleetSealed{}, err
	}
	var lastErr error
	for _, a := range []struct {
		base   string
		client *http.Client
	}{
		{"https://" + host, insecureTLS},
		{"http://" + host, plain},
	} {
		resp, err := a.client.Post(a.base+"/api/fleet/claim/complete", "application/json", bytes.NewReader(data))
		if err != nil {
			lastErr = err
			continue
		}
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			var e struct {
				Error string `json:"error"`
			}
			_ = json.Unmarshal(raw, &e)
			msg := e.Error
			if msg == "" {
				msg = strings.TrimSpace(string(raw))
			}
			problem := FleetHandoverPeerError
			switch resp.StatusCode {
			case http.StatusForbidden:
				problem = FleetHandoverCodeRejected
			case http.StatusTooManyRequests:
				problem = FleetHandoverThrottled
			}
			return FleetSealed{}, &FleetHandoverError{
				Problem: problem, PeerStatus: resp.StatusCode,
				Msg: fmt.Sprintf("the new manager answered HTTP %d: %s", resp.StatusCode, msg),
			}
		}
		var out FleetSealed
		if err := json.Unmarshal(raw, &out); err != nil {
			return FleetSealed{}, &FleetHandoverError{Problem: FleetHandoverPeerError, PeerStatus: resp.StatusCode, Msg: "invalid answer from the new manager"}
		}
		return out, nil
	}
	log.Printf("fleet handover: %s unreachable: %v", host, lastErr)
	return FleetSealed{}, &FleetHandoverError{Problem: FleetHandoverUnreachable, Msg: fmt.Sprintf("%s is unreachable: %v", host, lastErr)}
}
