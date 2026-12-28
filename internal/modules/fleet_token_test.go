package modules

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gnacho/netgrip/internal/auth"
)

// credMember is a fleet member with a root password and its own registry of
// device tokens, which it creates, lists, identifies and deletes like the
// panel. noTokens makes it a member from before device tokens.
type credMember struct {
	password string
	server   *httptest.Server

	mu          sync.Mutex
	noTokens    bool
	badMint     bool
	offline     bool
	mintRole    string // role given to new tokens instead of the one asked for
	noRoster    bool
	managedBy   string // refuse rosters from any other manager
	managerName string
	minted      int
	logins      int
	tokens      map[string][2]string // name -> role, plaintext
	onMint      func()
}

func newCredMember(t *testing.T, password string) *credMember {
	t.Helper()
	m := &credMember{password: password, tokens: map[string][2]string{}}
	who := func(r *http.Request) (role, name string) {
		if c, err := r.Cookie("s"); err == nil && c.Value == "owner" {
			return "owner", "owner"
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		plain := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		for n, tok := range m.tokens {
			if tok[1] == plain {
				return tok[0], n
			}
		}
		return "", ""
	}
	mux := http.NewServeMux()
	handle := func(pattern string, next http.HandlerFunc) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			m.mu.Lock()
			old := m.noTokens && (strings.HasPrefix(r.URL.Path, "/api/tokens") || r.URL.Path == "/api/whoami")
			m.mu.Unlock()
			if old {
				http.NotFound(w, r)
				return
			}
			role, _ := who(r)
			if role == "" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			if role != "owner" && r.Method != http.MethodGet {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			next(w, r)
		})
	}
	mux.HandleFunc("POST /api/login", func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Password string }
		_ = json.NewDecoder(r.Body).Decode(&body)
		m.mu.Lock()
		m.logins++
		m.mu.Unlock()
		if body.Password != m.password {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		http.SetCookie(w, &http.Cookie{Name: "s", Value: "owner", Path: "/"})
		w.WriteHeader(http.StatusNoContent)
	})
	handle("GET /api/me", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	handle("GET /api/whoami", func(w http.ResponseWriter, r *http.Request) {
		role, name := who(r)
		_ = json.NewEncoder(w).Encode(map[string]string{"role": role, "name": name})
	})
	handle("GET /api/selfupdate", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"current":"1.0.0"}`))
	})
	handle("POST /api/fleet/roster", func(w http.ResponseWriter, r *http.Request) {
		var roster struct{ ManagedBy string }
		_ = json.NewDecoder(r.Body).Decode(&roster)
		m.mu.Lock()
		managedBy, managerName := m.managedBy, m.managerName
		if m.noRoster {
			m.mu.Unlock()
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		m.mu.Unlock()
		if managedBy != "" && roster.ManagedBy != managedBy {
			if managerName == "" {
				managerName = managedBy
			}
			w.WriteHeader(http.StatusForbidden)
			_ = json.NewEncoder(w).Encode(map[string]string{
				"error": "managed by " + managerName, "managed_by": managedBy, "manager_name": managerName,
			})
			return
		}
		_, _ = w.Write([]byte(`{"status":"synced"}`))
	})
	handle("POST /api/reboot", func(http.ResponseWriter, *http.Request) {})
	handle("GET /api/tokens", func(w http.ResponseWriter, _ *http.Request) {
		m.mu.Lock()
		defer m.mu.Unlock()
		list := []map[string]string{}
		for n, tok := range m.tokens {
			list = append(list, map[string]string{"name": n, "role": tok[0]})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"tokens": list})
	})
	handle("POST /api/tokens", func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Name, Role string }
		_ = json.NewDecoder(r.Body).Decode(&body)
		m.mu.Lock()
		if _, taken := m.tokens[body.Name]; taken {
			m.mu.Unlock()
			w.WriteHeader(http.StatusBadRequest)
			_, _ = fmt.Fprintf(w, `{"error":"a token named \"%s\" already exists"}`, body.Name)
			return
		}
		m.minted++
		plain := fmt.Sprintf("ngt_minted_%d", m.minted)
		if m.mintRole != "" {
			body.Role = m.mintRole
		}
		m.tokens[body.Name] = [2]string{body.Role, plain}
		if m.badMint {
			plain = "ngt_unknown"
		}
		hook := m.onMint
		m.mu.Unlock()
		if hook != nil {
			hook()
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"name": body.Name, "role": body.Role, "token": plain})
	})
	handle("DELETE /api/tokens/{name}", func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		defer m.mu.Unlock()
		delete(m.tokens, r.PathValue("name"))
		w.WriteHeader(http.StatusNoContent)
	})
	m.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		offline := m.offline
		m.mu.Unlock()
		if offline {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(m.server.Close)
	return m
}

func (m *credMember) addr() string { return strings.TrimPrefix(m.server.URL, "http://") }

// managerTokens returns the names of the tokens a fleet manager created here.
func (m *credMember) managerTokens() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var names []string
	for n := range m.tokens {
		if strings.HasPrefix(n, "fleet-manager-") {
			names = append(names, n)
		}
	}
	return names
}

func (m *credMember) set(fn func()) {
	m.mu.Lock()
	defer m.mu.Unlock()
	fn()
}

func fleetTokenWorld(t *testing.T) (path string) {
	t.Helper()
	path = tempFleetConfig(t)
	t.Cleanup(auth.SetTokensPathForTest(filepath.Join(t.TempDir(), "tokens.json")))
	SetFleetGatewayForTest(t, func() bool { return true })
	SetFleetRosterSeamsForTest(t,
		func() (string, string) { return "gw", "Gateway" },
		func() string { return "127.0.0.1:2" },
		func(string, string) bool { return true },
	)
	return path
}

func storedCredential(t *testing.T, id string) string {
	t.Helper()
	cfg, err := LoadFleetConfig()
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range cfg.Nodes {
		if n.ID == id {
			return n.Password
		}
	}
	t.Fatalf("%s is not in the fleet", id)
	return ""
}

func wantNoPassword(t *testing.T, path, password string) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), password) {
		t.Fatalf("fleet.json holds the member's password:\n%s", raw)
	}
}

func wantOperable(t *testing.T, id string) {
	t.Helper()
	if st, err := CheckFleetNode(id); err != nil || !st.Reachable {
		t.Fatalf("check %s = %+v, %v", id, st, err)
	}
	rows, err := RebootFleetNodes([]string{id}, false)
	if err != nil || len(rows) != 1 || rows[0].State != fleetApplied {
		t.Fatalf("reboot %s = %+v, %v", id, rows, err)
	}
}

func TestAddingAMemberStoresATokenInsteadOfItsPassword(t *testing.T) {
	path := fleetTokenWorld(t)
	m := newCredMember(t, "root-secret")
	if err := AddFleetNode(FleetNode{ID: "ap1", Name: "AP 1", Address: m.addr(), Password: "root-secret"}); err != nil {
		t.Fatal(err)
	}
	wantNoPassword(t, path, "root-secret")
	if names := m.managerTokens(); len(names) != 1 || !strings.HasPrefix(names[0], "fleet-manager-gw-") {
		t.Fatalf("manager tokens on the member = %v", names)
	}
	var logins int
	m.set(func() { logins = m.logins })
	wantOperable(t, "ap1")
	if err := SyncFleetRoster(); err != nil {
		t.Fatal(err)
	}
	m.set(func() {
		if m.logins != logins {
			t.Fatalf("the manager logged in with a password %d more times", m.logins-logins)
		}
	})
}

func TestStoredPasswordsMoveToTokensOnTheNextLogin(t *testing.T) {
	path := fleetTokenWorld(t)
	m := newCredMember(t, "root-secret")
	if err := SaveFleetConfig(FleetConfig{Nodes: []FleetNode{
		{ID: "ap1", Name: "AP 1", Address: m.addr(), Password: "root-secret", FleetToken: "ngt_read"},
		{ID: "ap2", Name: "AP 2", Address: closedLocalAddress(t), Password: "other-secret"},
	}}); err != nil {
		t.Fatal(err)
	}
	wantOperable(t, "ap1")
	wantNoPassword(t, path, "root-secret")
	if got := storedCredential(t, "ap2"); got != "other-secret" {
		t.Fatalf("a member that did not answer lost its password: %q", got)
	}
	tok := storedCredential(t, "ap1")
	wantOperable(t, "ap1")
	if storedCredential(t, "ap1") != tok || len(m.managerTokens()) != 1 {
		t.Fatalf("moving again changed the token: %v", m.managerTokens())
	}
}

// Queries run in parallel: only one may create the token, and the stored one
// has to be the one the member still knows.
func TestConcurrentLoginsMoveAMemberOnce(t *testing.T) {
	path := fleetTokenWorld(t)
	m := newCredMember(t, "root-secret")
	if err := SaveFleetConfig(FleetConfig{Nodes: []FleetNode{{ID: "ap1", Name: "AP 1", Address: m.addr(), Password: "root-secret"}}}); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if st, err := CheckFleetNode("ap1"); err != nil || !st.Reachable {
				t.Errorf("check = %+v, %v", st, err)
			}
		}()
	}
	wg.Wait()
	wantNoPassword(t, path, "root-secret")
	wantOperable(t, "ap1")
	m.set(func() {
		if m.minted != 1 {
			t.Errorf("tokens created = %d, want 1", m.minted)
		}
	})
}

func TestMemberWithoutTokensKeepsItsPassword(t *testing.T) {
	fleetTokenWorld(t)
	m := newCredMember(t, "root-secret")
	m.noTokens = true
	if err := AddFleetNode(FleetNode{ID: "ap1", Name: "AP 1", Address: m.addr(), Password: "root-secret"}); err != nil {
		t.Fatal(err)
	}
	wantOperable(t, "ap1")
	if got := storedCredential(t, "ap1"); got != "root-secret" {
		t.Fatalf("stored credential = %q, want the password", got)
	}
}

func TestMemberKeepsItsPasswordWhenTheNewTokenDoesNotWork(t *testing.T) {
	fleetTokenWorld(t)
	m := newCredMember(t, "root-secret")
	m.badMint = true
	if err := AddFleetNode(FleetNode{ID: "ap1", Name: "AP 1", Address: m.addr(), Password: "root-secret"}); err != nil {
		t.Fatal(err)
	}
	wantOperable(t, "ap1")
	if got := storedCredential(t, "ap1"); got != "root-secret" {
		t.Fatalf("stored credential = %q, want the password", got)
	}
	if names := m.managerTokens(); len(names) != 0 {
		t.Fatalf("a token nobody uses stayed on the member: %v", names)
	}
}

// A token left by an attempt whose answer was lost is replaced, not piled up.
func TestMovingAMemberReplacesALeftoverToken(t *testing.T) {
	path := fleetTokenWorld(t)
	m := newCredMember(t, "root-secret")
	node := FleetNode{ID: "ap1", Name: "AP 1", Address: m.addr(), Password: "root-secret"}
	for range 2 {
		if err := SaveFleetConfig(FleetConfig{Nodes: []FleetNode{node}}); err != nil {
			t.Fatal(err)
		}
		wantOperable(t, "ap1")
		wantNoPassword(t, path, "root-secret")
	}
	if names := m.managerTokens(); len(names) != 1 {
		t.Fatalf("manager tokens = %v, want one", names)
	}
}

// The member is edited while the token is being created: the edit stays.
func TestMovingAMemberDoesNotUndoAnEdit(t *testing.T) {
	fleetTokenWorld(t)
	m := newCredMember(t, "root-secret")
	if err := SaveFleetConfig(FleetConfig{Nodes: []FleetNode{{ID: "ap1", Name: "AP 1", Address: m.addr(), Password: "root-secret"}}}); err != nil {
		t.Fatal(err)
	}
	var edited atomic.Bool
	m.onMint = func() {
		edited.Store(true)
		_ = UpdateFleetNodeAddress("ap1", "moved.example")
	}
	if _, err := CheckFleetNode("ap1"); err != nil {
		t.Fatal(err)
	}
	if !edited.Load() {
		t.Fatal("no token was created")
	}
	cfg, _ := LoadFleetConfig()
	if cfg.Nodes[0].Address != "moved.example" || cfg.Nodes[0].Password != "root-secret" {
		t.Fatalf("node = %+v, want the edit kept", cfg.Nodes[0])
	}
	if names := m.managerTokens(); len(names) != 0 {
		t.Fatalf("a token nobody uses stayed on the member: %v", names)
	}
}

func TestAddingARepeatedMemberKeepsTheFirstOneWorking(t *testing.T) {
	fleetTokenWorld(t)
	m := newCredMember(t, "root-secret")
	node := FleetNode{ID: "ap1", Name: "AP 1", Address: m.addr(), Password: "root-secret"}
	if err := AddFleetNode(node); err != nil {
		t.Fatal(err)
	}
	if err := AddFleetNode(node); err == nil {
		t.Fatal("a repeated id was accepted")
	}
	wantOperable(t, "ap1")
	if !strings.HasPrefix(storedCredential(t, "ap1"), "ngt_") {
		t.Fatal("the member is not on a token")
	}
}

func TestRevokingTheTokenOnTheMemberLocksTheManagerOut(t *testing.T) {
	fleetTokenWorld(t)
	m := newCredMember(t, "root-secret")
	if err := AddFleetNode(FleetNode{ID: "ap1", Name: "AP 1", Address: m.addr(), Password: "root-secret"}); err != nil {
		t.Fatal(err)
	}
	m.set(func() { clear(m.tokens) })
	st, err := CheckFleetNode("ap1")
	if err != nil || st.Reachable || st.Problem != fleetProblemWrongPassword {
		t.Fatalf("check after revoking = %+v, %v", st, err)
	}
	if rows, _ := RebootFleetNodes([]string{"ap1"}, false); rows[0].State != fleetFailed {
		t.Fatalf("reboot after revoking = %+v", rows)
	}
}

func TestRemovingAMemberRevokesItsToken(t *testing.T) {
	fleetTokenWorld(t)
	m := newCredMember(t, "root-secret")
	if err := AddFleetNode(FleetNode{ID: "ap1", Name: "AP 1", Address: m.addr(), Password: "root-secret"}); err != nil {
		t.Fatal(err)
	}
	if len(m.managerTokens()) != 1 {
		t.Fatal("the manager has no token on the member")
	}
	m.set(func() { m.tokens["phone"] = [2]string{"owner", "ngt_phone"} })
	if err := RemoveFleetNode("ap1"); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(5 * time.Second); len(m.managerTokens()) != 0; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("still on the member: %v", m.managerTokens())
		}
	}
	m.set(func() {
		if _, ok := m.tokens["phone"]; !ok {
			t.Error("another device's token was revoked")
		}
	})
}

// An owner token typed by the operator may be a phone's: the manager uses it
// but never deletes it.
func TestATokenTheManagerDidNotCreateIsNotRevoked(t *testing.T) {
	fleetTokenWorld(t)
	m := newCredMember(t, "root-secret")
	m.tokens["phone"] = [2]string{"owner", "ngt_phone"}
	revokeFleetManagerToken(FleetNode{Address: m.addr(), Password: "ngt_phone"})
	if _, ok := m.tokens["phone"]; !ok {
		t.Fatal("the phone's token was revoked")
	}
}

func TestTakingAMemberOverStoresAToken(t *testing.T) {
	path := fleetTokenWorld(t)
	m := newCredMember(t, "root-secret")
	if err := SaveFleetConfig(FleetConfig{Manager: true, Nodes: []FleetNode{{ID: "ap1", Name: "AP 1", Address: m.addr()}}}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := AuthorizeFleetNode("ap1", "", "root-secret"); err != nil {
			t.Fatal(err)
		}
		wantNoPassword(t, path, "root-secret")
		wantOperable(t, "ap1")
	}
	if names := m.managerTokens(); len(names) != 1 {
		t.Fatalf("manager tokens = %v, want one", names)
	}
}

// The member takes the credential but the roster push fails.
func TestAFailedTakeoverLeavesTheMemberAsItWas(t *testing.T) {
	fleetTokenWorld(t)
	m := newCredMember(t, "root-secret")
	if err := SaveFleetConfig(FleetConfig{Manager: true, Nodes: []FleetNode{{ID: "ap1", Name: "AP 1", Address: m.addr()}}}); err != nil {
		t.Fatal(err)
	}
	m.noRoster = true
	if err := AuthorizeFleetNode("ap1", "", "root-secret"); err == nil {
		t.Fatal("a failed push was reported as done")
	}
	if got := storedCredential(t, "ap1"); got != "" || len(m.managerTokens()) != 0 {
		t.Fatalf("credential = %q, tokens on the member = %v", got, m.managerTokens())
	}
	// A member that was already managed stays managed.
	m.set(func() { m.noRoster = false })
	if err := AuthorizeFleetNode("ap1", "", "root-secret"); err != nil {
		t.Fatal(err)
	}
	m.set(func() { m.noRoster = true })
	if err := AuthorizeFleetNode("ap1", "", "root-secret"); err == nil {
		t.Fatal("a failed push was reported as done")
	}
	wantOperable(t, "ap1")
}

// Every request to a member saved as https:// stays on HTTPS, with a password,
// with a token, and when looking for a panel that moved.
func TestHTTPSMemberIsNeverContactedOverHTTP(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	host := strings.TrimPrefix(srv.URL, "http://")
	withMovedCandidates(t, srv.URL)
	for _, credential := range []string{"root-secret", "ngt_owner"} {
		if _, _, err := fleetLogin("https://"+host, credential, nil, time.Second); err == nil {
			t.Fatalf("login with %q worked without HTTPS", credential)
		}
	}
	if n := hits.Load(); n != 0 {
		t.Fatalf("%d requests went over plain HTTP", n)
	}
	secure := httptest.NewTLSServer(http.RedirectHandler(srv.URL+"/api/login", http.StatusTemporaryRedirect))
	defer secure.Close()
	for _, credential := range []string{"root-secret", "ngt_owner"} {
		if _, _, err := fleetLogin(secure.URL, credential, nil, time.Second); err == nil {
			t.Fatalf("login with %q followed a redirect to plain HTTP", credential)
		}
	}
	if n := hits.Load(); n != 0 {
		t.Fatalf("%d redirected requests went over plain HTTP", n)
	}
	if _, base, err := fleetLogin(host, "root-secret", nil, time.Second); err != nil || base != srv.URL {
		t.Fatalf("a member saved without a scheme: %s, %v", base, err)
	}
}

// A member on a token still gets the hint when its panel moves, and the panel
// found there is asked without any credential.
func TestMovedPanelIsSuggestedWithoutSendingACredential(t *testing.T) {
	var leaked atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
			leaked.Store(true)
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()
	withMovedCandidates(t, srv.URL)
	for _, credential := range []string{"root-secret", "ngt_owner"} {
		st := checkNodeUpdate(FleetNode{ID: "n1", Name: "AP", Address: closedLocalAddress(t), Password: credential})
		if st.Problem != fleetProblemAddressChanged || st.SuggestedAddress != srv.URL {
			t.Fatalf("with %q: %+v", credential, st)
		}
	}
	if leaked.Load() {
		t.Fatal("a credential was sent to an address nobody saved")
	}
}

// A member whose token cannot be used is asked once, not on every poll, and
// again when the wait is over.
func TestFailedTokenIsNotRetriedOnEveryPoll(t *testing.T) {
	fleetTokenWorld(t)
	m := newCredMember(t, "root-secret")
	m.set(func() { m.badMint = true })
	if err := SaveFleetConfig(FleetConfig{Nodes: []FleetNode{
		{ID: "ap1", Name: "AP 1", Address: m.addr(), Password: "root-secret"},
	}}); err != nil {
		t.Fatal(err)
	}
	for i := range 5 {
		if st, err := CheckFleetNode("ap1"); err != nil || !st.Reachable {
			t.Fatalf("check %d = %+v, %v", i, st, err)
		}
	}
	m.set(func() {
		if m.minted != 1 {
			t.Fatalf("the member was asked for a token %d times in five polls", m.minted)
		}
	})
	if got := storedCredential(t, "ap1"); got != "root-secret" {
		t.Fatalf("stored credential = %q", got)
	}
	m.set(func() { m.badMint = false })
	fleetTokenRetry.Store("ap1|"+m.addr(), time.Now().Add(-time.Second))
	wantOperable(t, "ap1")
	if got := storedCredential(t, "ap1"); !isFleetToken(got) {
		t.Fatalf("not moved after the wait: %q", got)
	}
}

// The token works, but not as an owner's: the password is not given up for it.
func TestATokenThatIsNotAnOwnersDoesNotReplaceThePassword(t *testing.T) {
	fleetTokenWorld(t)
	m := newCredMember(t, "root-secret")
	m.mintRole = "viewer"
	if err := SaveFleetConfig(FleetConfig{Nodes: []FleetNode{
		{ID: "ap1", Name: "AP 1", Address: m.addr(), Password: "root-secret"},
	}}); err != nil {
		t.Fatal(err)
	}
	wantOperable(t, "ap1")
	m.set(func() {
		if m.minted == 0 {
			t.Fatal("no token was created")
		}
	})
	if got := storedCredential(t, "ap1"); got != "root-secret" {
		t.Fatalf("stored credential = %q, want the password", got)
	}
	if names := m.managerTokens(); len(names) != 0 {
		t.Fatalf("a token nobody uses stayed on the member: %v", names)
	}
}

// A member is not moved while the fleet is being handed over. Once moved, its
// token goes to the new manager, which uses it as it is.
func TestHandoverCarriesTokens(t *testing.T) {
	p := newHandoverPair(t)
	ap1 := newCredMember(t, "root-secret")
	oldSelf := newCredMember(t, "old-root")
	SetFleetRosterSeamsForTest(t,
		func() (string, string) { return "old", "Old manager" },
		oldSelf.addr,
		func(string, string) bool { return true },
	)
	if err := SaveFleetConfig(FleetConfig{Manager: true, SelfToken: "ngt_old", Nodes: []FleetNode{
		{ID: "ap1", Name: "AP 1", Address: ap1.addr(), Password: "root-secret", FleetToken: "ngt_ap1"},
		{ID: "salon", Name: "Salon", Address: "192.168.1.13:8090", Password: "pw3", FleetToken: "ngt_new"},
	}}); err != nil {
		t.Fatal(err)
	}
	fleetMembersMu.Lock()
	wantOperable(t, "ap1")
	if got := storedCredential(t, "ap1"); got != "root-secret" || len(ap1.managerTokens()) != 0 {
		fleetMembersMu.Unlock()
		t.Fatalf("moved during a handover: credential = %q, tokens = %v", got, ap1.managerTokens())
	}
	fleetMembersMu.Unlock()
	wantOperable(t, "ap1")
	t1 := storedCredential(t, "ap1")
	if !isFleetToken(t1) {
		t.Fatalf("ap1 not migrated on the old manager: %q", t1)
	}
	wantNoPassword(t, p.oldPath, "root-secret")

	code := p.claim("")
	if _, err := HandoverFleet(p.server.URL, "salon", code, "old-root"); err != nil {
		t.Fatal(err)
	}
	// The old manager keeps no credential; the inherited token is still on
	// ap1 until the new manager reaches it.
	old, _ := LoadFleetConfig()
	for _, n := range old.Nodes {
		if n.Password != "" {
			t.Fatalf("old manager kept a credential for %s", n.ID)
		}
	}
	if names := ap1.managerTokens(); len(names) != 1 || !strings.HasPrefix(names[0], "fleet-manager-old-") {
		t.Fatalf("tokens on ap1 after the handover = %v", names)
	}
	var mintedBefore, loginsBefore int
	ap1.set(func() { mintedBefore, loginsBefore = ap1.minted, ap1.logins })

	p.asNew(func() {
		if got := storedCredential(t, "ap1"); got != t1 {
			t.Fatalf("new manager holds %q for ap1, want the inherited token", got)
		}
		wantNoPassword(t, p.newPath, "root-secret")
		wantOperable(t, "ap1")
		if got := storedCredential(t, "ap1"); got == t1 {
			t.Fatal("operating ap1 kept the old manager's token")
		}
		if names := ap1.managerTokens(); len(names) != 1 || !strings.HasPrefix(names[0], "fleet-manager-new-id-") {
			t.Fatalf("tokens on ap1 = %v, want just the new manager's", names)
		}
		// The old manager arrives with its root password, sealed; the first
		// login must move it to a token of the new manager.
		if got := storedCredential(t, "old"); got != "old-root" {
			t.Fatalf("old manager entry = %q", got)
		}
		wantOperable(t, "old")
		if got := storedCredential(t, "old"); !isFleetToken(got) {
			t.Fatalf("old manager entry not migrated: %q", got)
		}
		wantNoPassword(t, p.newPath, "old-root")
	})
	ap1.set(func() {
		if ap1.minted != mintedBefore+1 || ap1.logins != loginsBefore {
			t.Fatalf("ap1 tokens after the swap: minted %d->%d logins %d->%d",
				mintedBefore, ap1.minted, loginsBefore, ap1.logins)
		}
	})
	names := oldSelf.managerTokens()
	if len(names) != 1 || !strings.HasPrefix(names[0], "fleet-manager-new-id-") {
		t.Fatalf("tokens on the old manager = %v", names)
	}
}

func TestRemovingAnOfflineMemberRevokesItsTokenWhenItReturns(t *testing.T) {
	path := fleetTokenWorld(t)
	m := newCredMember(t, "root-secret")
	if err := AddFleetNode(FleetNode{ID: "ap1", Name: "AP 1", Address: m.addr(), Password: "root-secret"}); err != nil {
		t.Fatal(err)
	}
	token := storedCredential(t, "ap1")
	if !isFleetToken(token) {
		t.Fatalf("stored credential = %q, want a token", token)
	}
	m.set(func() { m.offline = true })
	if err := RemoveFleetNode("ap1"); err != nil {
		t.Fatal(err)
	}
	var queued string
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		raw, err := os.ReadFile(path)
		if err == nil && strings.Contains(string(raw), token) {
			queued = string(raw)
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the revocation of an offline member was not queued:\n%s", raw)
		}
	}
	if strings.Count(queued, token) != 1 {
		t.Fatalf("the queued revocation was stored more than once:\n%s", queued)
	}
	if len(m.managerTokens()) != 1 {
		t.Fatalf("the member answered while offline: %v", m.managerTokens())
	}
	m.set(func() { m.offline = false })
	if err := SyncFleetRoster(); err != nil {
		t.Fatal(err)
	}
	if names := m.managerTokens(); len(names) != 0 {
		t.Fatalf("the token survived the member coming back: %v", names)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), token) {
		t.Fatalf("the revocation stayed queued after it worked:\n%s", raw)
	}
	if err := SyncFleetRoster(); err != nil {
		t.Fatal(err)
	}
	if len(m.managerTokens()) != 0 {
		t.Fatalf("the token came back: %v", m.managerTokens())
	}
}

// A member inherited by a new manager keeps the old manager's token until the
// new manager reaches it; then it is replaced and the old one revoked.
func TestHandoverReplacesInheritedManagerTokensOnNextContact(t *testing.T) {
	p := newHandoverPair(t)
	ap1 := newCredMember(t, "root-secret")
	ap1.set(func() { ap1.tokens["fleet-manager-old-abc"] = [2]string{"owner", "ngt_old_ap1"} })
	ap2 := newCredMember(t, "root-secret")
	ap2.set(func() {
		ap2.offline = true
		ap2.tokens["fleet-manager-old-def"] = [2]string{"owner", "ngt_old_ap2"}
	})
	if err := SaveFleetConfig(FleetConfig{Manager: true, SelfToken: "ngt_old", Nodes: []FleetNode{
		{ID: "ap1", Name: "AP 1", Address: ap1.addr(), Password: "ngt_old_ap1"},
		{ID: "ap2", Name: "AP 2", Address: ap2.addr(), Password: "ngt_old_ap2"},
		{ID: "salon", Name: "Salon", Address: "192.168.1.13:8090", Password: "pw3"},
	}}); err != nil {
		t.Fatal(err)
	}
	code := p.claim("")
	if _, err := HandoverFleet(p.server.URL, "salon", code, ""); err != nil {
		t.Fatal(err)
	}
	p.asNew(func() {
		if got := storedCredential(t, "ap1"); got != "ngt_old_ap1" {
			t.Fatalf("ap1 = %q, want the inherited token", got)
		}
		if st, err := CheckFleetNode("ap1"); err != nil || !st.Reachable {
			t.Fatalf("check ap1 = %+v, %v", st, err)
		}
		if st, _ := CheckFleetNode("ap2"); st.Reachable {
			t.Fatalf("offline ap2 answered: %+v", st)
		}
		if got := storedCredential(t, "ap1"); got == "ngt_old_ap1" || !isFleetToken(got) {
			t.Fatalf("ap1 = %q, want a token of the new manager", got)
		}
		if got := storedCredential(t, "ap2"); got != "ngt_old_ap2" {
			t.Fatalf("offline ap2 lost its usable credential: %q", got)
		}
	})
	if names := ap1.managerTokens(); len(names) != 1 || !strings.HasPrefix(names[0], "fleet-manager-new-id-") {
		t.Fatalf("tokens on ap1 = %v, want just the new manager's", names)
	}
	ap2.set(func() { ap2.offline = false })
	p.asNew(func() {
		if st, err := CheckFleetNode("ap2"); err != nil || !st.Reachable {
			t.Fatalf("check ap2 = %+v, %v", st, err)
		}
		if got := storedCredential(t, "ap2"); got == "ngt_old_ap2" || !isFleetToken(got) {
			t.Fatalf("ap2 = %q, want a token of the new manager", got)
		}
	})
	if names := ap2.managerTokens(); len(names) != 1 || !strings.HasPrefix(names[0], "fleet-manager-new-id-") {
		t.Fatalf("tokens on ap2 = %v, want just the new manager's", names)
	}
}

func TestHandoverDropsTheOldManagersTokenOnTheNewManager(t *testing.T) {
	p := newHandoverPair(t)
	oldTok, err := auth.AddToken(fleetManagerTokenPrefix+"old-local", auth.RoleOwner)
	if err != nil {
		t.Fatal(err)
	}
	phone, err := auth.AddToken("phone", auth.RoleViewer)
	if err != nil {
		t.Fatal(err)
	}
	code := p.claim("")
	if _, err := HandoverFleet(p.server.URL, "salon", code, ""); err != nil {
		t.Fatal(err)
	}
	if _, ok := auth.LookupToken(oldTok); ok {
		t.Fatal("the old manager's token on the new manager survived the handover")
	}
	if _, ok := auth.LookupToken(phone); !ok {
		t.Fatal("a personal token was dropped")
	}
}

func TestTakeoverDropsTheOldManagersTokenOnTheNewManager(t *testing.T) {
	w := newTakeoverWorld(t)
	oldTok, err := auth.AddToken(fleetManagerTokenPrefix+"old-local", auth.RoleOwner)
	if err != nil {
		t.Fatal(err)
	}
	phone, err := auth.AddToken("phone", auth.RoleViewer)
	if err != nil {
		t.Fatal(err)
	}
	w.takeOver()
	if _, ok := auth.LookupToken(oldTok); ok {
		t.Fatal("the old manager's token on the new manager survived the takeover")
	}
	if _, ok := auth.LookupToken(phone); !ok {
		t.Fatal("a personal token was dropped")
	}
}

// The old manager's token is what lets it learn who manages now. Once a
// member tells it, the old manager removes its tokens there.
func TestSupersededManagerRevokesItsTokensAfterLearning(t *testing.T) {
	fleetTokenWorld(t)
	ap1 := newCredMember(t, "root-secret")
	if err := AddFleetNode(FleetNode{ID: "ap1", Name: "AP 1", Address: ap1.addr(), Password: "root-secret"}); err != nil {
		t.Fatal(err)
	}
	ap2 := newCredMember(t, "root-secret")
	if err := AddFleetNode(FleetNode{ID: "ap2", Name: "AP 2", Address: ap2.addr(), Password: "root-secret"}); err != nil {
		t.Fatal(err)
	}
	ap1.set(func() { ap1.managedBy, ap1.managerName = "new", "New AP" })
	ap2.set(func() { ap2.offline = true })
	if err := SyncFleetRoster(); err != nil {
		t.Fatal(err)
	}
	cfg, _ := LoadFleetConfig()
	if cfg.SupersededBy != "new" {
		t.Fatalf("the old manager did not learn who manages now: %+v", cfg)
	}
	if names := ap1.managerTokens(); len(names) != 0 {
		t.Fatalf("the old manager kept its token on ap1: %v", names)
	}
	if names := ap2.managerTokens(); len(names) != 1 {
		t.Fatalf("offline ap2 tokens = %v", names)
	}
	raw, _ := os.ReadFile(fleetConfigPath)
	if !strings.Contains(string(raw), `"pending_revocations"`) {
		t.Fatalf("the revocation of offline ap2 was not queued:\n%s", raw)
	}
	ap2.set(func() { ap2.offline = false })
	if err := SyncFleetRoster(); err != nil {
		t.Fatal(err)
	}
	if names := ap2.managerTokens(); len(names) != 0 {
		t.Fatalf("the old manager kept its token on ap2 after it came back: %v", names)
	}
	raw, _ = os.ReadFile(fleetConfigPath)
	if strings.Contains(string(raw), `"pending_revocations"`) {
		t.Fatalf("the revocation stayed queued after it worked:\n%s", raw)
	}
}
