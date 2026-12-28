package modules

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Fleet problem codes travel to the panel as stable strings so the UI can
// translate them and offer the right fix instead of showing a raw Go error.
const (
	fleetProblemAddressChanged = "address_changed"
	fleetProblemWrongPassword  = "wrong_password"
	fleetProblemRPCD           = "rpcd"
	fleetProblemTimeout        = "timeout"
	fleetProblemUnreachable    = "unreachable"
	fleetProblemOldPanel       = "old_panel"
	fleetProblemHTTP           = "http_error"
	// fleetProblemCertificateChanged: the member's certificate is not the one
	// stored for it, so it was sent nothing (#1737).
	fleetProblemCertificateChanged = "certificate_changed"
	// fleetProblemNoHTTPS: the member answers, but over plain HTTP, and it is
	// only contacted over HTTPS. It was sent nothing (#1722).
	fleetProblemNoHTTPS = "no_https"
)

type fleetLoginError struct {
	problem   string
	suggested string
	// fingerprint is the certificate the member showed, when it changed.
	fingerprint string
	msg         string
}

func (e *fleetLoginError) Error() string { return e.msg }

// FleetErrorProblem is the stable problem code of a fleet login error
// (wrong_password, unreachable...), or "" for any other error.
func FleetErrorProblem(err error) string {
	var le *fleetLoginError
	if errors.As(err, &le) {
		return le.problem
	}
	return ""
}

// fleetErrorFingerprint is the new certificate of a member whose certificate
// changed, or "".
func fleetErrorFingerprint(err error) string {
	var fle *fleetLoginError
	if errors.As(err, &fle) {
		return fle.fingerprint
	}
	return ""
}

func fleetErrorDetails(err error) (problem, suggested string) {
	var fle *fleetLoginError
	if errors.As(err, &fle) {
		return fle.problem, fle.suggested
	}
	return "", ""
}

var (
	fleetConfigPath       = "/etc/netgrip/fleet.json"
	legacyFleetConfigPath = "/etc/owpanel/fleet.json"
)

// SetFleetConfigPathForTest points the fleet config at path for a test and
// returns the restore function.
func SetFleetConfigPathForTest(path string) func() {
	old := fleetConfigPath
	fleetConfigPath = path
	return func() { fleetConfigPath = old }
}

type FleetNode struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Address string `json:"address"`
	// Password is what the manager logs in with: an owner token created on
	// the member (#1703), or its root password while it has none.
	Password string `json:"password,omitempty"`
	// FleetToken is the viewer token minted on this node for peer reads
	// (#1303). The gateway stores it; non-gateway nodes receive it inside the
	// roster pushed by the gateway and never hold a root password.
	FleetToken string `json:"fleet_token,omitempty"`
	// TakeOver is set on the manager when the operator gave this node's own
	// root password or owner token (#1494): the next roster push asks the
	// member to follow this manager even if it followed another. Cleared
	// once the member accepted.
	TakeOver bool `json:"take_over,omitempty"`
	// CertSHA256 is the fingerprint of the certificate this node answers
	// with over HTTPS (#1737), kept by the manager. Empty until the first
	// login over HTTPS works.
	CertSHA256 string `json:"cert_sha256,omitempty"`
}

type FleetConfig struct {
	Nodes []FleetNode `json:"nodes"`
	// ManagedBy is the gateway ID that pushed this roster. Empty means this
	// node owns its fleet (it is the gateway).
	ManagedBy string `json:"managed_by,omitempty"`
	// Manager marks this node as the explicit fleet manager (#1494). It
	// wins over the legacy "role router" rule, so a fleet behind a gateway
	// that does not run NetGrip can still be managed. Never set together
	// with ManagedBy.
	Manager bool `json:"manager,omitempty"`
	// SelfToken is the gateway's own fleet-read token, shared in the roster
	// so members can read the gateway.
	SelfToken string `json:"self_token,omitempty"`
	// SupersededBy is set on a manager whose members answered that another
	// manager runs the fleet now (#1494). It stops managing until its owner
	// makes it a member (POST /api/fleet/leave).
	SupersededBy   string `json:"superseded_by,omitempty"`
	SupersededName string `json:"superseded_name,omitempty"`
	// PendingRevocations are fleet manager tokens that could not be deleted
	// on their member when they stopped being needed (#1723). Each is retried
	// on the next contact until the member answers.
	PendingRevocations []FleetPendingRevocation `json:"pending_revocations,omitempty"`
}

// FleetPendingRevocation is one fleet manager token left on a member that
// was not reachable when it had to be revoked.
type FleetPendingRevocation struct {
	Address    string `json:"address"`
	Token      string `json:"token"`
	CertSHA256 string `json:"cert_sha256,omitempty"`
}

type FleetNodeStatus struct {
	ID               string `json:"id"`
	Name             string `json:"name"`
	Address          string `json:"address"`
	Reachable        bool   `json:"reachable"`
	CurrentVersion   string `json:"current_version"`
	LatestVersion    string `json:"latest_version"`
	UpdateAvailable  bool   `json:"update_available"`
	Error            string `json:"error,omitempty"`
	Problem          string `json:"problem,omitempty"`
	SuggestedAddress string `json:"suggested_address,omitempty"`
	// NewFingerprint is the certificate the node answers with now, when the
	// problem is certificate_changed.
	NewFingerprint string `json:"new_fingerprint,omitempty"`
	// Manager is set on the node that manages the fleet (#1494).
	Manager bool `json:"manager,omitempty"`
	// NeedsPassword is set, on the manager only, for a member it holds no
	// root password for: reads work, management actions do not.
	NeedsPassword bool `json:"needs_password,omitempty"`
}

type FleetStatus struct {
	Nodes []FleetNodeStatus `json:"nodes"`
}

var (
	fleetMu       sync.RWMutex
	fleetStatuses = make(map[string]FleetNodeStatus)
)

// fleetConfigMu serializes the load-modify-save cycles on fleet.json. Never
// hold it while talking to a node: a slow one would block every fleet change.
var fleetConfigMu sync.Mutex

// fleetMembersMu keeps the membership still during a handover: the new
// manager gets the members and their credentials as they are when it starts,
// and what changes here afterwards is lost when this node steps down. Changes
// to a member hold it for reading, a handover for writing. Take it before any
// other fleet lock.
var fleetMembersMu sync.RWMutex

// holdFleetMembers lets a change to a member go on, or refuses it during a
// handover.
func holdFleetMembers() (release func(), err error) {
	if !fleetMembersMu.TryRLock() {
		return nil, ErrFleetHandoverBusy
	}
	return fleetMembersMu.RUnlock, nil
}

func LoadFleetConfig() (FleetConfig, error) {
	data, err := os.ReadFile(fleetConfigPath)
	if os.IsNotExist(err) && fileExists(legacyFleetConfigPath) {
		// Migrate a pre-rename fleet file if present (one shot, best effort).
		if legacy, lerr := os.ReadFile(legacyFleetConfigPath); lerr == nil {
			if merr := SaveFleetConfigFromBytes(legacy); merr == nil {
				_ = os.Remove(legacyFleetConfigPath)
			}
			data = legacy
			err = nil
		}
	}
	if err != nil {
		if os.IsNotExist(err) {
			return FleetConfig{Nodes: []FleetNode{}}, nil
		}
		return FleetConfig{}, err
	}
	var cfg FleetConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return FleetConfig{}, err
	}
	return cfg, nil
}

func SaveFleetConfig(cfg FleetConfig) error {
	if err := os.MkdirAll(filepath.Dir(fleetConfigPath), 0755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return SaveFleetConfigFromBytes(data)
}

// SaveFleetConfigFromBytes writes raw fleet JSON to the current path. The
// cached preflight belongs to the previous fleet, so it is dropped here rather
// than serving comparisons against nodes that are no longer configured.
func SaveFleetConfigFromBytes(data []byte) error {
	if err := writeFileAtomic(fleetConfigPath, data); err != nil {
		return err
	}
	resetUsteerPreflightCache()
	return nil
}

func AddFleetNode(node FleetNode) error {
	release, err := holdFleetMembers()
	if err != nil {
		return err
	}
	defer release()
	mu := fleetMemberLock(node.ID)
	mu.Lock()
	defer mu.Unlock()
	// Before asking the member for a token, which would replace the one a
	// node with this id already uses.
	cfg, err := LoadFleetConfig()
	if err != nil {
		return err
	}
	if fleetHasNode(cfg, node.ID) {
		return errFleetNodeExists
	}
	typed := node.Password
	node.CertSHA256 = ""
	node, _ = exchangeFleetPassword(node, 5*time.Second)
	if err := appendFleetNode(node); err != nil {
		if node.Password != typed {
			revokeFleetManagerToken(node)
		}
		return err
	}
	return nil
}

var errFleetNodeExists = errors.New("node already exists")

func fleetHasNode(cfg FleetConfig, id string) bool {
	for _, n := range cfg.Nodes {
		if n.ID == id {
			return true
		}
	}
	return false
}

func appendFleetNode(node FleetNode) error {
	fleetConfigMu.Lock()
	defer fleetConfigMu.Unlock()
	cfg, err := LoadFleetConfig()
	if err != nil {
		return err
	}
	if fleetHasNode(cfg, node.ID) {
		return errFleetNodeExists
	}
	// Adding a node with its own credentials is its owner's consent to
	// follow this manager, even if it followed another (#1494).
	node.TakeOver = strings.TrimSpace(node.Password) != ""
	cfg.Nodes = append(cfg.Nodes, node)
	return SaveFleetConfig(cfg)
}

// RemoveFleetNode drops a member and revokes its token in the background: a
// member that is gone would hold the answer until it times out.
func RemoveFleetNode(id string) error {
	removed, err := dropFleetNode(id)
	if err != nil {
		return err
	}
	for _, n := range removed {
		go func() {
			mu := fleetMemberLock(n.ID)
			mu.Lock()
			defer mu.Unlock()
			revokeFleetManagerToken(n)
		}()
	}
	return nil
}

func dropFleetNode(id string) (removed []FleetNode, err error) {
	release, err := holdFleetMembers()
	if err != nil {
		return nil, err
	}
	defer release()
	fleetConfigMu.Lock()
	defer fleetConfigMu.Unlock()
	cfg, err := LoadFleetConfig()
	if err != nil {
		return nil, err
	}
	var filtered []FleetNode
	for _, n := range cfg.Nodes {
		if n.ID != id {
			filtered = append(filtered, n)
		} else {
			removed = append(removed, n)
		}
	}
	cfg.Nodes = filtered
	return removed, SaveFleetConfig(cfg)
}

func ListFleet() ([]FleetNodeStatus, error) {
	cfg, err := LoadFleetConfig()
	if err != nil {
		return nil, err
	}

	fleetMu.RLock()
	nodes := make([]FleetNodeStatus, 0, len(cfg.Nodes))
	for _, n := range cfg.Nodes {
		status, ok := fleetStatuses[n.ID]
		if !ok {
			status = FleetNodeStatus{
				ID:      n.ID,
				Address: n.Address,
			}
		}
		status.Name = fleetNodeLabel(n)
		nodes = append(nodes, status)
	}
	fleetMu.RUnlock()

	return nodes, nil
}

func CheckFleetNode(id string) (FleetNodeStatus, error) {
	cfg, err := LoadFleetConfig()
	if err != nil {
		return FleetNodeStatus{}, err
	}

	var node *FleetNode
	for i := range cfg.Nodes {
		if cfg.Nodes[i].ID == id {
			node = &cfg.Nodes[i]
			break
		}
	}
	if node == nil {
		return FleetNodeStatus{}, fmt.Errorf("node not found")
	}

	status := checkNodeUpdate(*node)

	fleetMu.Lock()
	fleetStatuses[id] = status
	fleetMu.Unlock()

	return status, nil
}

func CheckAllFleet() ([]FleetNodeStatus, error) {
	cfg, err := LoadFleetConfig()
	if err != nil {
		return nil, err
	}

	var wg sync.WaitGroup
	results := make(chan FleetNodeStatus, len(cfg.Nodes))

	for _, node := range cfg.Nodes {
		wg.Add(1)
		go func(n FleetNode) {
			defer wg.Done()
			status := checkNodeUpdate(n)
			results <- status
		}(node)
	}

	go func() {
		wg.Wait()
		close(results)
	}()

	fleetMu.Lock()
	nodes := []FleetNodeStatus{}
	for status := range results {
		fleetStatuses[status.ID] = status
		nodes = append(nodes, status)
	}
	fleetMu.Unlock()

	return nodes, nil
}

// UpdateFleetNodeAddress changes the saved panel URL of a fleet node. The
// cached status and the monitor baseline are dropped so the next check probes
// the new address without firing a spurious "back online" alert for a move
// the user just made.
func UpdateFleetNodeAddress(id, address string) error {
	address = strings.TrimSpace(address)
	if id == "" || address == "" {
		return fmt.Errorf("id and address required")
	}
	if err := saveFleetNodeAddress(id, address); err != nil {
		return err
	}
	forgetFleetNodeStatus(id)
	return nil
}

func forgetFleetNodeStatus(id string) {
	fleetMu.Lock()
	delete(fleetStatuses, id)
	fleetMu.Unlock()
	fleetMonitorMu.Lock()
	delete(fleetMonitorNodes, id)
	fleetMonitorMu.Unlock()
}

// saveFleetNodeAddress is the fleet.json half of UpdateFleetNodeAddress. It
// lets go of fleetConfigMu before the caller takes fleetMu, which a fleet
// check holds while its nodes answer.
func saveFleetNodeAddress(id, address string) error {
	release, err := holdFleetMembers()
	if err != nil {
		return err
	}
	defer release()
	fleetConfigMu.Lock()
	defer fleetConfigMu.Unlock()
	cfg, err := LoadFleetConfig()
	if err != nil {
		return err
	}
	found := false
	for i := range cfg.Nodes {
		if cfg.Nodes[i].ID == id {
			cfg.Nodes[i].Address = address
			found = true
			break
		}
	}
	if !found {
		return fmt.Errorf("node not found")
	}
	return SaveFleetConfig(cfg)
}

// fleetHost strips any scheme the user typed: the address is host[:port].
func fleetHost(address string) string {
	address = strings.TrimSpace(address)
	address = strings.TrimPrefix(address, "https://")
	address = strings.TrimPrefix(address, "http://")
	return strings.TrimSuffix(address, "/")
}

// fleetHTTPSOnly reports a node saved with an https:// address: it is never
// contacted over plain HTTP (#1703). Without a scheme both are tried.
func fleetHTTPSOnly(address string) bool {
	return strings.HasPrefix(strings.TrimSpace(address), "https://")
}

type fleetAttempt struct {
	base   string
	client *http.Client
}

// fleetAttempts lists where to look for the panel at address, HTTPS first. A
// member whose certificate is known is only looked for over HTTPS.
func fleetAttempts(address string, cert *fleetCert, insecureTLS, plain *http.Client) []fleetAttempt {
	host := fleetHost(address)
	attempts := []fleetAttempt{{"https://" + host, insecureTLS}}
	if !fleetHTTPSOnly(address) && !cert.known() {
		attempts = append(attempts, fleetAttempt{"http://" + host, plain})
	}
	return attempts
}

// fleetIdleConnTimeout closes a kept-alive connection soon after its last
// request. The client is dropped by then, so nothing else would close it.
var fleetIdleConnTimeout = 30 * time.Second

// fleetPlainTransport carries every plain HTTP fleet call.
var fleetPlainTransport = newFleetPlainTransport()

func newFleetPlainTransport() *http.Transport {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.IdleConnTimeout = fleetIdleConnTimeout
	return tr
}

// fleetReplyMaxBytes bounds what is read of any node's reply.
const fleetReplyMaxBytes = 1 << 20

// fleetStayOnHTTPS refuses a redirect that would leave HTTPS.
func fleetStayOnHTTPS(req *http.Request, via []*http.Request) error {
	if req.URL.Scheme != "https" {
		return errors.New("redirected to plain HTTP")
	}
	if len(via) >= 10 {
		return errors.New("stopped after 10 redirects")
	}
	return nil
}

// newFleetClients returns the clients for HTTPS and plain HTTP. The first one
// refuses a certificate other than the one cert expects.
func newFleetClients(cert *fleetCert, timeout time.Duration) (*http.Client, *http.Client, error) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, nil, err
	}
	insecureTLS := &http.Client{
		Timeout:       timeout,
		Jar:           jar,
		CheckRedirect: fleetStayOnHTTPS,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{
				InsecureSkipVerify: true, // autofirmado por diseño
				VerifyConnection:   cert.verify,
			},
			IdleConnTimeout: fleetIdleConnTimeout,
		},
	}
	plain := &http.Client{Timeout: timeout, Jar: jar, Transport: fleetPlainTransport}
	return insecureTLS, plain, nil
}

func fleetPostLogin(client *http.Client, base, password string) (int, error) {
	body, _ := json.Marshal(map[string]string{"password": password})
	resp, err := client.Post(base+"/api/login", "application/json", bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	io.Copy(io.Discard, io.LimitReader(resp.Body, fleetReplyMaxBytes))
	resp.Body.Close()
	return resp.StatusCode, nil
}

func fleetNetworkProblem(err error) string {
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return fleetProblemTimeout
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return fleetProblemTimeout
	}
	// The client says so during the TLS handshake, before any request.
	if errors.Is(err, http.ErrSchemeMismatch) {
		return fleetProblemNoHTTPS
	}
	return fleetProblemUnreachable
}

// fleetMovedCandidates lists the bases a panel that changed scheme or port
// may have moved to, derived from the configured host without its port.
func fleetMovedCandidates(host string) []string {
	bare := host
	if h, _, err := net.SplitHostPort(host); err == nil {
		bare = h
	}
	bare = strings.TrimPrefix(strings.TrimSuffix(bare, "]"), "[")
	hostForURL := bare
	if strings.Contains(bare, ":") {
		hostForURL = "[" + bare + "]"
	}
	return []string{
		"https://" + hostForURL,
		"http://" + hostForURL + ":8090",
	}
}

// fleetMovedCandidateBases is replaceable in tests, where binding 443 or
// 8090 is not an option.
var fleetMovedCandidateBases = fleetMovedCandidates

// detectMovedFleetAddress checks whether a peer's panel answers on the
// opposite scheme or the default port. The caller only gets a suggestion; the
// stored address is never rewritten behind the user's back. It asks without a
// credential: a panel says 401 to anybody, and nobody confirmed that address.
// A member whose certificate is known has to show the same one there.
func detectMovedFleetAddress(address string, cert *fleetCert, timeout time.Duration) string {
	host := fleetHost(address)
	if host == "" {
		return ""
	}
	attempted := map[string]bool{
		"https://" + host: true,
		"http://" + host:  true,
	}
	probeTimeout := timeout
	if probeTimeout <= 0 || probeTimeout > 2*time.Second {
		probeTimeout = 2 * time.Second
	}
	for _, base := range fleetMovedCandidateBases(host) {
		if attempted[base] || ((fleetHTTPSOnly(address) || cert.known()) && !fleetHTTPSOnly(base)) {
			continue
		}
		insecureTLS, plain, err := newFleetClients(cert, probeTimeout)
		if err != nil {
			continue
		}
		client := plain
		if strings.HasPrefix(base, "https://") {
			client = insecureTLS
		}
		resp, err := client.Get(base + "/api/me")
		if err != nil {
			continue
		}
		io.Copy(io.Discard, io.LimitReader(resp.Body, fleetReplyMaxBytes))
		resp.Body.Close()
		switch resp.StatusCode {
		case http.StatusOK, http.StatusNoContent, http.StatusUnauthorized:
			return base
		}
	}
	return ""
}

// fleetLogin opens a session against a peer panel and returns a client that
// carries it.
//
// El panel NO responde con un token: valida la contraseña contra el router y
// contesta 204 con una cookie de sesión. Esperar un 200 con {"token"} hacía
// que cualquier adopción fallara con "login failed" aunque la contraseña
// fuera correcta (#636). Se prueba HTTPS primero porque muchos equipos solo
// sirven ahí y el certificado es autofirmado por diseño; si no hay TLS, HTTP.
//
// Nothing is sent to a certificate other than the one cert expects.
func fleetLogin(address, password string, cert *fleetCert, timeout time.Duration) (*http.Client, string, error) {
	// An owner token works wherever a root password does (#1494): the peer
	// decides what the token may do.
	if isFleetToken(password) {
		client, base, err := fleetTokenLogin(address, strings.TrimSpace(password), cert, timeout)
		if p := FleetErrorProblem(err); err != nil && p != fleetProblemWrongPassword && p != fleetProblemCertificateChanged {
			if moved := fleetMovedError(address, cert, timeout); moved != nil {
				err = moved
			}
		}
		return client, base, err
	}
	host := fleetHost(address)
	if host == "" {
		return nil, "", &fleetLoginError{problem: fleetProblemUnreachable, msg: "empty address"}
	}
	insecureTLS, plain, err := newFleetClients(cert, timeout)
	if err != nil {
		return nil, "", err
	}

	var lastErr error
	lastProblem := fleetProblemUnreachable
	for _, a := range fleetAttempts(address, cert, insecureTLS, plain) {
		code, err := fleetPostLogin(a.client, a.base, password)
		if changed := cert.changed(err); changed != nil {
			return nil, "", changed
		}
		if err != nil {
			lastErr = err
			lastProblem = fleetNetworkProblem(err)
			continue
		}
		switch code {
		case http.StatusOK, http.StatusNoContent:
			return a.client, a.base, nil
		case http.StatusUnauthorized:
			return nil, "", &fleetLoginError{problem: fleetProblemWrongPassword, msg: "login failed: wrong root password"}
		case http.StatusBadGateway:
			return nil, "", &fleetLoginError{problem: fleetProblemRPCD, msg: "login failed: the peer cannot validate passwords (rpcd unreachable)"}
		}
		lastErr = fmt.Errorf("%s answered HTTP %d on login", a.base, code)
		lastProblem = fleetProblemHTTP
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("unreachable")
	}
	if moved := fleetMovedError(address, cert, timeout); moved != nil {
		return nil, "", moved
	}
	return nil, "", &fleetLoginError{problem: lastProblem, msg: lastErr.Error()}
}

// fleetMovedError is the login error of a node whose panel answers at another
// address, or nil.
func fleetMovedError(address string, cert *fleetCert, timeout time.Duration) error {
	suggested := detectMovedFleetAddress(address, cert, timeout)
	if suggested == "" {
		return nil
	}
	return &fleetLoginError{
		problem:   fleetProblemAddressChanged,
		suggested: suggested,
		msg:       fmt.Sprintf("login failed: peer panel answered at %s", suggested),
	}
}

// fleetPeerClient returns an HTTP client for reading a fleet peer: with the
// credential the manager stores, else with the read-only fleet token from
// the roster (#1303).
func fleetPeerClient(node FleetNode, timeout time.Duration) (*http.Client, string, error) {
	if strings.TrimSpace(node.Password) != "" {
		return fleetManagerLogin(node, timeout)
	}
	if strings.TrimSpace(node.FleetToken) != "" {
		return fleetTokenLogin(node.Address, node.FleetToken, node.cert(), timeout)
	}
	return nil, "", &fleetLoginError{problem: fleetProblemUnreachable, msg: "no fleet credential for this node (wait for the gateway to sync the roster)"}
}

// fleetBearerTransport adds the read-only token to every request.
type fleetBearerTransport struct {
	token string
	inner http.RoundTripper
}

func (t fleetBearerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+t.token)
	inner := t.inner
	if inner == nil {
		inner = http.DefaultTransport
	}
	return inner.RoundTrip(r)
}

// fleetTokenLogin selects a reachable scheme for address and returns a client
// that authenticates with the viewer token. It never grants writes: the
// server's requireAuth refuses anything but GET/HEAD for viewer tokens.
func fleetTokenLogin(address, token string, cert *fleetCert, timeout time.Duration) (*http.Client, string, error) {
	host := fleetHost(address)
	if host == "" {
		return nil, "", &fleetLoginError{problem: fleetProblemUnreachable, msg: "empty address"}
	}
	insecureTLS, plain, err := newFleetClients(cert, timeout)
	if err != nil {
		return nil, "", err
	}
	insecureTLS.Transport = fleetBearerTransport{token: token, inner: insecureTLS.Transport}
	plain.Transport = fleetBearerTransport{token: token, inner: plain.Transport}
	var lastErr error
	lastProblem := fleetProblemUnreachable
	for _, a := range fleetAttempts(address, cert, insecureTLS, plain) {
		resp, err := a.client.Get(a.base + "/api/me")
		if changed := cert.changed(err); changed != nil {
			return nil, "", changed
		}
		if err != nil {
			lastErr = err
			lastProblem = fleetNetworkProblem(err)
			continue
		}
		io.Copy(io.Discard, io.LimitReader(resp.Body, fleetReplyMaxBytes))
		resp.Body.Close()
		switch resp.StatusCode {
		case http.StatusOK, http.StatusNoContent:
			return a.client, a.base, nil
		case http.StatusUnauthorized, http.StatusForbidden:
			return nil, "", &fleetLoginError{problem: fleetProblemWrongPassword, msg: "fleet token rejected by peer"}
		}
		lastErr = fmt.Errorf("%s answered HTTP %d on token check", a.base, resp.StatusCode)
		lastProblem = fleetProblemHTTP
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("unreachable")
	}
	return nil, "", &fleetLoginError{problem: lastProblem, msg: lastErr.Error()}
}

func checkNodeUpdate(node FleetNode) FleetNodeStatus {
	status := FleetNodeStatus{
		ID:      node.ID,
		Name:    node.Name,
		Address: node.Address,
	}

	client, base, err := fleetPeerClient(node, 5*time.Second)
	if err != nil {
		status.Problem, status.SuggestedAddress = fleetErrorDetails(err)
		status.NewFingerprint = fleetErrorFingerprint(err)
		status.Error = err.Error()
		return status
	}

	checkResp, err := client.Get(base + "/api/selfupdate")
	if err != nil {
		status.Problem = fleetProblemUnreachable
		status.Error = fmt.Sprintf("check: %v", err)
		return status
	}
	defer checkResp.Body.Close()

	if checkResp.StatusCode != 200 {
		status.Problem = fleetProblemHTTP
		status.Error = "check failed"
		return status
	}

	var update SelfUpdateCheck
	if err := json.NewDecoder(io.LimitReader(checkResp.Body, fleetReplyMaxBytes)).Decode(&update); err != nil {
		status.Problem = fleetProblemHTTP
		status.Error = "check decode"
		return status
	}

	status.Reachable = true
	status.CurrentVersion = update.Current
	status.LatestVersion = update.Latest
	status.UpdateAvailable = update.Available
	if name, ok := fetchPeerDisplayName(client, base); ok {
		rememberFleetDisplayName(node.ID, name)
	}
	status.Name = fleetNodeLabel(node)

	return status
}

func UpdateFleetNode(id string) error {
	cfg, err := LoadFleetConfig()
	if err != nil {
		return err
	}

	var node *FleetNode
	for i := range cfg.Nodes {
		if cfg.Nodes[i].ID == id {
			node = &cfg.Nodes[i]
			break
		}
	}
	if node == nil {
		return fmt.Errorf("node not found")
	}

	client, base, err := fleetManagerLogin(*node, 10*time.Second)
	if err != nil {
		return err
	}

	return triggerPeerSelfUpdate(client, base)
}

// triggerPeerSelfUpdate asks a peer panel to update itself. The peer's
// POST /api/selfupdate refuses a request without {"confirm": true}, a guard
// against a stray POST that has been there since the self-updater was added
// (#87). The fleet was written the same day and sent an empty body, so every
// fleet update was answered 400 and no node was ever updated from here
// (#1477). The peer's own error is passed through: "HTTP 400" alone hid it.
func triggerPeerSelfUpdate(client *http.Client, base string) error {
	updateResp, err := client.Post(base+"/api/selfupdate", "application/json", strings.NewReader(`{"confirm":true}`))
	if err != nil {
		return fmt.Errorf("update: %v", err)
	}
	defer updateResp.Body.Close()

	if updateResp.StatusCode != http.StatusOK {
		var body struct {
			Error string `json:"error"`
		}
		_ = json.NewDecoder(io.LimitReader(updateResp.Body, 4096)).Decode(&body)
		if body.Error != "" {
			return fmt.Errorf("update failed: HTTP %d: %s", updateResp.StatusCode, body.Error)
		}
		return fmt.Errorf("update failed: HTTP %d", updateResp.StatusCode)
	}

	return nil
}
