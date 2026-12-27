package modules

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"io"
	"log"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

func testTLSCert(t *testing.T) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	serial, err := rand.Int(rand.Reader, big.NewInt(1<<62))
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: serial, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

// tlsPanel serves one address whose certificate and panel can be swapped, and
// keeps every credential it was sent.
type tlsPanel struct {
	server *httptest.Server

	mu    sync.Mutex
	cert  tls.Certificate
	panel http.Handler
	creds []string
}

func newTLSPanel(t *testing.T, panel http.Handler) *tlsPanel {
	t.Helper()
	p := &tlsPanel{cert: testTLSCert(t), panel: panel}
	p.server = httptest.NewUnstartedServer(http.HandlerFunc(p.serve))
	p.server.Config.ErrorLog = log.New(io.Discard, "", 0)
	p.server.TLS = &tls.Config{GetConfigForClient: func(*tls.ClientHelloInfo) (*tls.Config, error) {
		p.mu.Lock()
		defer p.mu.Unlock()
		return &tls.Config{Certificates: []tls.Certificate{p.cert}}, nil
	}}
	p.server.StartTLS()
	t.Cleanup(p.server.Close)
	return p
}

func (p *tlsPanel) serve(w http.ResponseWriter, r *http.Request) {
	recordCredential(&p.mu, &p.creds, r)
	p.mu.Lock()
	next := p.panel
	p.mu.Unlock()
	next.ServeHTTP(w, r)
}

func recordCredential(mu *sync.Mutex, creds *[]string, r *http.Request) {
	seen := r.Header.Get("Authorization")
	if r.URL.Path == "/api/login" {
		body, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(strings.NewReader(string(body)))
		seen = string(body)
	}
	if seen != "" {
		mu.Lock()
		*creds = append(*creds, seen)
		mu.Unlock()
	}
}

// swap makes the address answer with another certificate from now on.
func (p *tlsPanel) swap(t *testing.T) {
	t.Helper()
	cert := testTLSCert(t)
	p.server.CloseClientConnections()
	p.mu.Lock()
	defer p.mu.Unlock()
	p.cert, p.creds = cert, nil
}

func (p *tlsPanel) credentials() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.creds...)
}

func (p *tlsPanel) fingerprint() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return fingerprint(p.cert.Certificate[0])
}

func (p *tlsPanel) host() string { return strings.TrimPrefix(p.server.URL, "https://") }

// fleetJSON is an entry of fleet.json, or a status, as it is written.
func fleetJSON(t *testing.T, v any) map[string]any {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func storedNode(t *testing.T, id string) FleetNode {
	t.Helper()
	cfg, err := LoadFleetConfig()
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range cfg.Nodes {
		if n.ID == id {
			return n
		}
	}
	t.Fatalf("%s is not in the fleet", id)
	return FleetNode{}
}

func wantFingerprint(t *testing.T, id string, want any) {
	t.Helper()
	if got := fleetJSON(t, storedNode(t, id))["cert_sha256"]; got != want {
		t.Fatalf("stored fingerprint of %s = %v, want %v", id, got, want)
	}
}

// writeFleet stores fleet.json as text, so that it can hold what an earlier or
// a later version wrote.
func writeFleet(t *testing.T, path, nodes string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(`{"manager":true,"nodes":[`+nodes+`]}`), 0o600); err != nil {
		t.Fatal(err)
	}
}

func wantCertificateChanged(t *testing.T, id, fingerprint string) {
	t.Helper()
	st, err := CheckFleetNode(id)
	if err != nil {
		t.Fatal(err)
	}
	got := fleetJSON(t, st)
	if st.Reachable || st.Problem != "certificate_changed" || got["new_fingerprint"] != fingerprint {
		t.Fatalf("status = %v, want certificate_changed with %s", got, fingerprint)
	}
}

func TestFleetSendsNoCredentialToAnotherCertificate(t *testing.T) {
	for name, tc := range map[string]struct {
		credential string
		scheme     string
	}{
		"token, https address":       {"ngt_owner", "https://"},
		"token, bare address":        {"ngt_owner", ""},
		"password, https address":    {"root-secret", "https://"},
		"password, no token support": {"root-secret", ""},
	} {
		t.Run(name, func(t *testing.T) {
			path := fleetTokenWorld(t)
			m := newCredMember(t, "root-secret")
			m.set(func() {
				m.noTokens = !isFleetToken(tc.credential)
				m.tokens["fleet-manager-gw"] = [2]string{"owner", "ngt_owner"}
			})
			p := newTLSPanel(t, m.server.Config.Handler)
			writeFleet(t, path, `{"id":"ap","name":"AP","address":"`+tc.scheme+p.host()+`","password":"`+tc.credential+`"}`)

			wantOperable(t, "ap")
			p.swap(t)
			st, err := CheckFleetNode("ap")
			if err != nil {
				t.Fatal(err)
			}
			if got := p.credentials(); len(got) != 0 {
				t.Fatalf("the other certificate was sent %q (status %+v)", got, st)
			}
			wantCertificateChanged(t, "ap", p.fingerprint())
			if err := UpdateFleetNode("ap"); FleetErrorProblem(err) != "certificate_changed" {
				t.Fatalf("update = %v, want certificate_changed", err)
			}
			_ = SyncFleetRoster()
			if err := RemoveFleetNode("ap"); err != nil {
				t.Fatal(err)
			}
			mu := fleetMemberLock("ap")
			time.Sleep(50 * time.Millisecond)
			mu.Lock()
			defer mu.Unlock()
			if got := p.credentials(); len(got) != 0 {
				t.Fatalf("the other certificate was sent %q", got)
			}
		})
	}
}

// The read-only token of the roster is checked on every sync, before the
// manager logs in with its own credential.
func TestFleetRosterSyncSendsNoReadTokenToAnotherCertificate(t *testing.T) {
	check := fleetTokenCheckFn
	path := fleetTokenWorld(t)
	fleetTokenCheckFn = check
	m := newCredMember(t, "root-secret")
	m.set(func() {
		m.tokens["fleet-manager-gw"] = [2]string{"owner", "ngt_owner"}
		m.tokens["fleet-read"] = [2]string{"viewer", "ngt_read"}
	})
	p := newTLSPanel(t, m.server.Config.Handler)
	writeFleet(t, path, `{"id":"ap","name":"AP","address":"`+p.server.URL+`","password":"ngt_owner","fleet_token":"ngt_read"}`)
	wantOperable(t, "ap")
	p.swap(t)
	_ = SyncFleetRoster()
	if got := p.credentials(); len(got) != 0 {
		t.Fatalf("the other certificate was sent %q", got)
	}
}

// An address without a scheme is tried over HTTPS and then HTTP. Once the
// member answered over HTTPS there is no second try.
func TestFleetDoesNotFallBackToHTTPFromAKnownCertificate(t *testing.T) {
	for _, credential := range []string{"ngt_owner", "root-secret"} {
		t.Run(credential, func(t *testing.T) {
			path := fleetTokenWorld(t)
			var mu sync.Mutex
			var creds []string
			plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				recordCredential(&mu, &creds, r)
				w.WriteHeader(http.StatusNoContent)
			}))
			defer plain.Close()
			withMovedCandidates(t)
			writeFleet(t, path, `{"id":"ap","name":"AP","address":"`+strings.TrimPrefix(plain.URL, "http://")+
				`","password":"`+credential+`","cert_sha256":"`+fingerprint([]byte("known"))+`"}`)
			if st, err := CheckFleetNode("ap"); err != nil || st.Reachable {
				t.Fatalf("status = %+v, %v", st, err)
			}
			mu.Lock()
			defer mu.Unlock()
			if len(creds) != 0 {
				t.Fatalf("sent over plain HTTP: %q", creds)
			}
		})
	}
}

func TestMovedFleetMemberMustKeepItsCertificate(t *testing.T) {
	path := fleetTokenWorld(t)
	m := newCredMember(t, "root-secret")
	m.set(func() { m.tokens["fleet-manager-gw"] = [2]string{"owner", "ngt_owner"} })
	moved := newTLSPanel(t, m.server.Config.Handler)
	plain := httptest.NewServer(m.server.Config.Handler)
	defer plain.Close()
	entry := func(cert string) string {
		return `{"id":"ap","name":"AP","address":"` + closedLocalAddress(t) + `","password":"ngt_owner"` + cert + `}`
	}
	known := `,"cert_sha256":"` + moved.fingerprint() + `"`
	other := `,"cert_sha256":"` + fingerprint([]byte("other")) + `"`
	for name, tc := range map[string]struct {
		cert, at, want string
	}{
		"same certificate":       {known, moved.server.URL, moved.server.URL},
		"another certificate":    {other, moved.server.URL, ""},
		"known, now plain HTTP":  {known, plain.URL, ""},
		"no fingerprint":         {"", moved.server.URL, moved.server.URL},
		"no fingerprint, no TLS": {"", plain.URL, plain.URL},
	} {
		t.Run(name, func(t *testing.T) {
			withMovedCandidates(t, tc.at)
			writeFleet(t, path, entry(tc.cert))
			st, err := CheckFleetNode("ap")
			if err != nil || st.Reachable || st.SuggestedAddress != tc.want {
				t.Fatalf("suggested = %q (%v), want %q: %+v", st.SuggestedAddress, err, tc.want, st)
			}
		})
	}

	// The operator takes the suggestion: the fingerprint moves with the
	// member, and the new address has to match it too.
	writeFleet(t, path, entry(known))
	if err := UpdateFleetNodeAddress("ap", moved.server.URL); err != nil {
		t.Fatal(err)
	}
	wantOperable(t, "ap")
	moved.swap(t)
	wantCertificateChanged(t, "ap", moved.fingerprint())
	if got := moved.credentials(); len(got) != 0 {
		t.Fatalf("the other certificate was sent %q", got)
	}
}

func TestFleetLearnsTheCertificateOfAMember(t *testing.T) {
	path := fleetTokenWorld(t)
	m := newCredMember(t, "root-secret")
	p := newTLSPanel(t, m.server.Config.Handler)

	// Added now: known from the start.
	if err := AddFleetNode(FleetNode{ID: "new", Name: "New", Address: p.host(), Password: "root-secret"}); err != nil {
		t.Fatal(err)
	}
	wantFingerprint(t, "new", p.fingerprint())

	// Stored by an earlier version: learned on the first login, and the
	// member never stops answering.
	m.set(func() { m.tokens["fleet-manager-gw"] = [2]string{"owner", "ngt_owner"} })
	writeFleet(t, path, `{"id":"old","name":"Old","address":"`+p.host()+`","password":"ngt_owner"}`)
	wantOperable(t, "old")
	wantFingerprint(t, "old", p.fingerprint())
	wantOperable(t, "old")

	// A login that fails teaches nothing.
	writeFleet(t, path, `{"id":"old","name":"Old","address":"`+p.host()+`","password":"ngt_wrong"}`)
	if st, _ := CheckFleetNode("old"); st.Problem != fleetProblemWrongPassword {
		t.Fatalf("status = %+v", st)
	}
	wantFingerprint(t, "old", nil)
}

func TestFleetMembersWithoutHTTPSStayAsTheyWere(t *testing.T) {
	path := fleetTokenWorld(t)
	m := newCredMember(t, "root-secret")
	m.set(func() { m.tokens["fleet-manager-gw"] = [2]string{"owner", "ngt_owner"} })
	for _, address := range []string{m.addr(), m.server.URL} {
		writeFleet(t, path, `{"id":"ap","name":"AP","address":"`+address+`","password":"ngt_owner"}`)
		wantOperable(t, "ap")
		wantFingerprint(t, "ap", nil)
		wantOperable(t, "ap")
	}

	// The operator wrote http:// for a member that also answers over HTTPS:
	// no fingerprint is kept, or checked.
	p := newTLSPanel(t, m.server.Config.Handler)
	writeFleet(t, path, `{"id":"ap","name":"AP","address":"http://`+p.host()+`","password":"ngt_owner"}`)
	wantOperable(t, "ap")
	wantFingerprint(t, "ap", nil)
	p.swap(t)
	wantOperable(t, "ap")
}

// A member saved with https:// is not contacted over HTTP (#1703), so one that
// only serves HTTP has to say why it stopped answering (#1722).
func TestFleetSaysWhenAMemberHasNoHTTPS(t *testing.T) {
	path := fleetTokenWorld(t)
	var mu sync.Mutex
	reached := 0
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		reached++
		mu.Unlock()
	}))
	t.Cleanup(plain.Close)
	host := strings.TrimPrefix(plain.URL, "http://")
	for name, node := range map[string]string{
		"token":             `{"id":"ap","name":"AP","address":"https://` + host + `","password":"ngt_owner"}`,
		"password":          `{"id":"ap","name":"AP","address":"https://` + host + `","password":"root-secret"}`,
		"known certificate": `{"id":"ap","name":"AP","address":"` + host + `","password":"ngt_owner","cert_sha256":"` + fingerprint([]byte("ap")) + `"}`,
	} {
		writeFleet(t, path, node)
		if st, _ := CheckFleetNode("ap"); st.Reachable || st.Problem != fleetProblemNoHTTPS {
			t.Errorf("%s: status = %+v", name, st)
		}
	}
	if reached != 0 {
		t.Errorf("%d requests went over plain HTTP", reached)
	}

	// Nothing listening is still another problem.
	plain.Close()
	writeFleet(t, path, `{"id":"ap","name":"AP","address":"https://`+host+`","password":"ngt_owner"}`)
	if st, _ := CheckFleetNode("ap"); st.Problem != fleetProblemUnreachable {
		t.Errorf("status = %+v", st)
	}
}

func TestHandoverMovesTheCertificates(t *testing.T) {
	p := newHandoverPair(t)
	known := fingerprint([]byte("ap1"))
	writeFleet(t, p.oldPath, `{"id":"ap1","name":"AP 1","address":"192.168.1.11:8090","password":"pw1","cert_sha256":"`+known+`"}`)
	if _, err := HandoverFleet(p.server.URL, "salon", p.claim(""), ""); err != nil {
		t.Fatal(err)
	}
	p.asNew(func() { wantFingerprint(t, "ap1", known) })
	wantFingerprint(t, "ap1", nil)
}
