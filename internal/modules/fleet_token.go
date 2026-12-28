package modules

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/gnacho/netgrip/internal/auth"
)

// The manager keeps an owner token for each member instead of its root
// password (#1703). A password typed by the operator, or stored by an earlier
// version, is used once to create the token on the member. The token takes the
// password's place in FleetNode.Password, where every version since #1494
// accepts one, so a handover or a downgrade keeps working.

const (
	// fleetManagerTokenPrefix starts the name the member lists the token under.
	fleetManagerTokenPrefix = "fleet-manager-"
	// fleetTokenRetryAfter spaces the attempts on a member that cannot create
	// a token, so that polling it does not ask every time.
	fleetTokenRetryAfter = 10 * time.Minute
)

var (
	// fleetMemberLocks holds one *sync.Mutex per member id. It covers creating
	// a token until it is stored, and revoking it: a second token replaces the
	// first one on the member. Take it before fleetConfigMu, never after.
	fleetMemberLocks sync.Map

	// fleetTokenRetry is when a member may be asked again, by id and address.
	fleetTokenRetry sync.Map

	// fleetOwnTokens remembers credentials already seen to belong to this
	// manager, so a poll does not ask whoami on every contact.
	fleetOwnTokens sync.Map
)

func fleetMemberLock(id string) *sync.Mutex {
	mu, _ := fleetMemberLocks.LoadOrStore(id, &sync.Mutex{})
	return mu.(*sync.Mutex)
}

func isFleetToken(credential string) bool {
	return strings.HasPrefix(strings.TrimSpace(credential), "ngt_")
}

// fleetManagerTokenName names this manager's token for one fleet entry. The
// hash keeps two entries, or two managers with long names, from sharing it.
func fleetManagerTokenName(nodeID string) string {
	id, _ := fleetOwnIDFn()
	sum := sha256.Sum256([]byte(id + "\x00" + nodeID))
	short := sanitizeFleetID(id)
	if len(short) > 19 {
		short = strings.TrimRight(short[:19], "-")
	}
	return fleetManagerTokenPrefix + short + "-" + hex.EncodeToString(sum[:3])
}

// fleetManagerLogin is fleetLogin with the credential the manager stores for
// node. On the way a password that works is replaced by a token, and the
// certificate of a member seen for the first time is stored.
func fleetManagerLogin(node FleetNode, timeout time.Duration) (*http.Client, string, error) {
	cert := node.cert()
	client, base, err := fleetLogin(node.Address, node.Password, cert, timeout)
	if err != nil {
		return client, base, err
	}
	learnFleetCert(node, cert, base)
	if !isFleetToken(node.Password) {
		moveFleetNodeToToken(node, client, base)
	} else if replaced := replaceInheritedFleetToken(node, client, base); replaced != nil {
		client = replaced
	}
	return client, base, err
}

// replaceInheritedFleetToken swaps a token created by a previous manager for
// one of this manager's own, once the member answers, and revokes the old one.
// A member that does not answer keeps the inherited token and is tried again
// on the next contact (#1723). The returned client carries the new token.
func replaceInheritedFleetToken(node FleetNode, client *http.Client, base string) *http.Client {
	key := fleetOwnTokenKey(node)
	if _, ok := fleetOwnTokens.Load(key); ok {
		return nil
	}
	role, name, ok := fleetWhoamiResult(client, base)
	if !ok || role != string(auth.RoleOwner) || !IsFleetManagerTokenName(name) {
		return nil
	}
	if fleetManagerTokenIsOwn(name, node.ID) {
		fleetOwnTokens.Store(key, struct{}{})
		return nil
	}
	release, err := holdFleetMembers()
	if err != nil {
		return nil
	}
	defer release()
	mu := fleetMemberLock(node.ID)
	if !mu.TryLock() {
		return nil
	}
	defer mu.Unlock()
	if !fleetNodeStillStored(node) {
		return nil
	}
	token, _, err := mintFleetManagerToken(node.ID, client, base)
	if err != nil {
		log.Printf("fleet: keeping the inherited token of %s: %v", node.Name, err)
		return nil
	}
	stored, err := storeFleetNodeToken(node, token)
	if err != nil || !stored {
		deletePeerToken(client, base, fleetManagerTokenName(node.ID))
		if err != nil {
			log.Printf("fleet: save the token of %s: %v", node.Name, err)
		}
		return nil
	}
	// The new token is saved: the old one is no longer needed. If its delete
	// does not complete it is queued instead of losing it with the plaintext.
	if !deletePeerToken(client, base, name) {
		queueFleetRevocation(node)
	}
	next := node
	next.Password = token
	fleetOwnTokens.Store(fleetOwnTokenKey(next), struct{}{})
	return fleetBearerClientLike(client, token)
}

func fleetOwnTokenKey(node FleetNode) string {
	id, _ := fleetOwnIDFn()
	return id + "\x00" + node.ID + "\x00" + node.Address + "\x00" + node.Password
}

// fleetManagerTokenIsOwn reports whether name was created by this manager for
// nodeID, or is the unsuffixed name used by a manager with this id.
func fleetManagerTokenIsOwn(name, nodeID string) bool {
	if name == fleetManagerTokenName(nodeID) {
		return true
	}
	id, _ := fleetOwnIDFn()
	short := sanitizeFleetID(id)
	if len(short) > 19 {
		short = strings.TrimRight(short[:19], "-")
	}
	return name == fleetManagerTokenPrefix+short
}

// fleetBearerClientLike clones client's transport and redirect policy, with
// token as the bearer instead of the old credential.
func fleetBearerClientLike(client *http.Client, token string) *http.Client {
	return &http.Client{
		Timeout:       client.Timeout,
		CheckRedirect: client.CheckRedirect,
		Transport:     fleetBearerTransport{token: token, inner: transportWithoutBearer(client.Transport)},
	}
}

func transportWithoutBearer(t http.RoundTripper) http.RoundTripper {
	if bt, ok := t.(fleetBearerTransport); ok {
		return bt.inner
	}
	return t
}

// moveFleetNodeToToken replaces the stored password of node with a token. On
// any failure the entry stays as it is and the member keeps working.
func moveFleetNodeToToken(node FleetNode, client *http.Client, base string) {
	release, err := holdFleetMembers()
	if err != nil {
		return
	}
	defer release()
	retryKey := node.ID + "|" + node.Address
	if at, ok := fleetTokenRetry.Load(retryKey); ok && time.Now().Before(at.(time.Time)) {
		return
	}
	mu := fleetMemberLock(node.ID)
	if !mu.TryLock() {
		return
	}
	defer mu.Unlock()
	if !fleetNodeStillStored(node) {
		return
	}
	token, _, err := mintFleetManagerToken(node.ID, client, base)
	if err != nil {
		fleetTokenRetry.Store(retryKey, time.Now().Add(fleetTokenRetryAfter))
		log.Printf("fleet: %s keeps its stored password: %v", node.Name, err)
		return
	}
	stored, err := storeFleetNodeToken(node, token)
	if err != nil {
		fleetTokenRetry.Store(retryKey, time.Now().Add(fleetTokenRetryAfter))
		log.Printf("fleet: save the token of %s: %v", node.Name, err)
	}
	if !stored {
		deletePeerToken(client, base, fleetManagerTokenName(node.ID))
		return
	}
	log.Printf("fleet: %s now uses a token instead of its password", node.Name)
}

func fleetNodeStillStored(node FleetNode) bool {
	cfg, err := LoadFleetConfig()
	if err != nil {
		return false
	}
	for _, n := range cfg.Nodes {
		if n.ID == node.ID {
			return n.Password == node.Password && n.Address == node.Address
		}
	}
	return false
}

// storeFleetNodeToken puts token in the place of node's password, unless the
// entry changed or went away while the member was creating it.
func storeFleetNodeToken(node FleetNode, token string) (bool, error) {
	fleetConfigMu.Lock()
	defer fleetConfigMu.Unlock()
	cfg, err := LoadFleetConfig()
	if err != nil {
		return false, err
	}
	for i := range cfg.Nodes {
		n := &cfg.Nodes[i]
		if n.ID == node.ID && n.Password == node.Password && n.Address == node.Address {
			n.Password = token
			err := SaveFleetConfig(cfg)
			return err == nil, err
		}
	}
	return false, nil
}

// mintFleetManagerToken creates this manager's owner token on the member that
// client is logged in to, and checks that it works. replaced reports that an
// earlier token with the same name was deleted for it. Call it with the
// member's lock held.
func mintFleetManagerToken(nodeID string, client *http.Client, base string) (token string, replaced bool, err error) {
	name := fleetManagerTokenName(nodeID)
	token, taken, err := postFleetManagerToken(client, base, name)
	if taken && dropPeerToken(client, base, name, string(auth.RoleOwner)) {
		replaced = true
		token, _, err = postFleetManagerToken(client, base, name)
	}
	if err != nil {
		return "", replaced, err
	}
	// No cookie jar: the session must not answer for the token.
	bearer := &http.Client{
		Timeout:       client.Timeout,
		CheckRedirect: client.CheckRedirect,
		Transport:     fleetBearerTransport{token: token, inner: transportWithoutBearer(client.Transport)},
	}
	if role, _ := fleetWhoami(bearer, base); role != string(auth.RoleOwner) {
		deletePeerToken(client, base, name)
		return "", replaced, fmt.Errorf("the member does not accept the token it created")
	}
	return token, replaced, nil
}

func postFleetManagerToken(client *http.Client, base, name string) (token string, taken bool, err error) {
	body, _ := json.Marshal(map[string]string{"name": name, "role": string(auth.RoleOwner)})
	resp, err := client.Post(base+"/api/tokens", "application/json", bytes.NewReader(body))
	if err != nil {
		return "", false, err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, fleetReplyMaxBytes))
	if resp.StatusCode != http.StatusOK {
		taken = resp.StatusCode == http.StatusBadRequest && strings.Contains(string(data), "already exists")
		return "", taken, fmt.Errorf("create token: HTTP %d", resp.StatusCode)
	}
	var out struct {
		Token string `json:"token"`
	}
	if json.Unmarshal(data, &out) != nil || !isFleetToken(out.Token) {
		return "", false, fmt.Errorf("create token: the member cannot do it")
	}
	return out.Token, false, nil
}

// fleetWhoami returns the role and name a peer gives the caller, or "".
func fleetWhoami(client *http.Client, base string) (role, name string) {
	role, name, _ = fleetWhoamiResult(client, base)
	return role, name
}

func fleetWhoamiResult(client *http.Client, base string) (role, name string, ok bool) {
	resp, err := client.Get(base + "/api/whoami")
	if err != nil {
		return "", "", false
	}
	defer resp.Body.Close()
	var out struct {
		Role string `json:"role"`
		Name string `json:"name"`
	}
	if resp.StatusCode != http.StatusOK {
		return "", "", false
	}
	if json.NewDecoder(io.LimitReader(resp.Body, fleetReplyMaxBytes)).Decode(&out) != nil {
		return "", "", false
	}
	return out.Role, out.Name, true
}

// exchangeFleetPassword turns the password of a member that is not stored yet
// into a token, and notes the certificate it answered with. The credential
// stays as it is when it already is a token, or when the member cannot be
// reached or cannot create one. Call it with the member's lock held.
func exchangeFleetPassword(node FleetNode, timeout time.Duration) (exchanged FleetNode, replaced bool) {
	if strings.TrimSpace(node.Password) == "" || isFleetToken(node.Password) {
		return node, false
	}
	cert := node.cert()
	client, base, err := fleetLogin(node.Address, node.Password, cert, timeout)
	if err != nil {
		return node, false
	}
	if fleetHTTPSOnly(base) {
		node.CertSHA256 = cert.fingerprint()
	}
	token, replaced, err := mintFleetManagerToken(node.ID, client, base)
	if err != nil {
		log.Printf("fleet: keeping the password of %s: %v", node.Name, err)
		return node, replaced
	}
	node.Password = token
	return node, replaced
}

// IsFleetManagerTokenName reports whether name is one that a fleet manager
// gives the owner token it creates on a member.
func IsFleetManagerTokenName(name string) bool {
	return strings.HasPrefix(name, fleetManagerTokenPrefix)
}

// revokeFleetManagerToken deletes node's credential on the member when a fleet
// manager created it. Any other token, a phone's for one, is left alone. A
// member that does not answer or refuses the delete has it queued for the next
// contact instead (#1723).
func revokeFleetManagerToken(node FleetNode) {
	if tryRevokeFleetManagerToken(node) {
		return
	}
	queueFleetRevocation(node)
}

// tryRevokeFleetManagerToken deletes node's fleet manager token on the member
// and reports whether nothing is left to do: it was deleted, it was not a
// fleet manager token, or the member no longer accepts it.
func tryRevokeFleetManagerToken(node FleetNode) bool {
	if !isFleetToken(node.Password) {
		return true
	}
	client, base, err := fleetTokenLogin(node.Address, strings.TrimSpace(node.Password), node.cert(), 5*time.Second)
	if err != nil {
		// A token the member rejects is already gone or replaced.
		return FleetErrorProblem(err) == fleetProblemWrongPassword
	}
	_, name, ok := fleetWhoamiResult(client, base)
	if !ok {
		return false
	}
	if !IsFleetManagerTokenName(name) {
		return true
	}
	return deletePeerToken(client, base, name)
}

// queueFleetRevocation stores a token that still has to be deleted on its
// member, once, in fleet.json so it survives a restart.
func queueFleetRevocation(node FleetNode) {
	token := strings.TrimSpace(node.Password)
	if !isFleetToken(token) {
		return
	}
	fleetConfigMu.Lock()
	defer fleetConfigMu.Unlock()
	cfg, err := LoadFleetConfig()
	if err != nil {
		log.Printf("fleet: queue token revocation: %v", err)
		return
	}
	for _, p := range cfg.PendingRevocations {
		if p.Address == node.Address && p.Token == token {
			return
		}
	}
	cfg.PendingRevocations = append(cfg.PendingRevocations, FleetPendingRevocation{
		Address: node.Address, Token: token, CertSHA256: node.CertSHA256,
	})
	if err := SaveFleetConfig(cfg); err != nil {
		log.Printf("fleet: save queued token revocation: %v", err)
	}
}

// retryPendingFleetRevocations tries the queued revocations again and drops
// the ones that worked.
func retryPendingFleetRevocations() {
	cfg, err := LoadFleetConfig()
	if err != nil || len(cfg.PendingRevocations) == 0 {
		return
	}
	pending := append([]FleetPendingRevocation(nil), cfg.PendingRevocations...)
	done := map[string]bool{}
	for _, p := range pending {
		node := FleetNode{Address: p.Address, Password: p.Token, CertSHA256: p.CertSHA256}
		if tryRevokeFleetManagerToken(node) {
			done[p.Address+"\x00"+p.Token] = true
		}
	}
	if len(done) == 0 {
		return
	}
	fleetConfigMu.Lock()
	defer fleetConfigMu.Unlock()
	cur, err := LoadFleetConfig()
	if err != nil {
		return
	}
	kept := cur.PendingRevocations[:0]
	for _, p := range cur.PendingRevocations {
		if !done[p.Address+"\x00"+p.Token] {
			kept = append(kept, p)
		}
	}
	cur.PendingRevocations = kept
	if err := SaveFleetConfig(cur); err != nil {
		log.Printf("fleet: save queued token revocations: %v", err)
	}
}

// dropFleetManagerTokens deletes the tokens that fleet managers created on
// this node. Only for a node that leaves: after a change of manager the old
// one needs its token to be told who manages now.
func dropFleetManagerTokens() error {
	tokens, err := auth.ListTokens()
	if err != nil {
		return err
	}
	for _, tok := range tokens {
		if IsFleetManagerTokenName(tok.Name) {
			if err := auth.DeleteToken(tok.Name); err != nil {
				return err
			}
		}
	}
	return nil
}

func deletePeerToken(client *http.Client, base, name string) bool {
	req, err := http.NewRequest(http.MethodDelete, base+"/api/tokens/"+url.PathEscape(name), nil)
	if err != nil {
		return false
	}
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode == http.StatusNoContent || resp.StatusCode == http.StatusOK
}
