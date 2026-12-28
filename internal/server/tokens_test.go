package server

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gnacho/netgrip/internal/auth"
)

// newTokenServer builds a panel with the token registry and session secret in
// a temp dir, so the suite never needs /etc or root.
func newTokenServer(t *testing.T) *Server {
	t.Helper()
	dir := t.TempDir()
	auth.SecretPathForTest(t, dir)
	t.Cleanup(auth.SetTokensPathForTest(dir + "/netgrip.tokens"))
	return New("", "test-version", false, "", 8090)
}

// doAs issues a request as the panel owner (cookie) or as a token holder.
func doAs(t *testing.T, s *Server, method, target, body, bearer string) *httptest.ResponseRecorder {
	t.Helper()
	var req *http.Request
	if body == "" {
		req = httptest.NewRequest(method, target, nil)
	} else {
		req = httptest.NewRequest(method, target, strings.NewReader(body))
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	} else {
		tok, err := auth.NewSessionToken(10 * time.Minute)
		if err != nil {
			t.Fatalf("issue session: %v", err)
		}
		req.AddCookie(s.sessionCookieFor(tok, 3600))
	}
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, req)
	return rec
}

func pairViewer(t *testing.T, s *Server) string {
	t.Helper()
	rec := doAs(t, s, http.MethodPost, "/api/pair", `{"name":"phone","role":"viewer"}`, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("pair = %d: %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Link string `json:"link"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode pair: %v", err)
	}
	u, err := url.Parse(out.Link)
	if err != nil || u.Scheme != "netgrip" || u.Host != "pair" {
		t.Fatalf("link = %q (%v)", out.Link, err)
	}
	token := u.Query().Get("t")
	if token == "" {
		t.Fatalf("link carries no token: %q", out.Link)
	}
	return token
}

func TestWhoamiReportsOwnerForTheSessionCookie(t *testing.T) {
	s := newTokenServer(t)
	rec := doAs(t, s, http.MethodGet, "/api/whoami", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("whoami = %d: %s", rec.Code, rec.Body.String())
	}
	var out map[string]string
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if out["role"] != "owner" || out["name"] != "owner" {
		t.Fatalf("whoami = %v", out)
	}
}

func TestPairMintsAViewerTokenThatAuthenticates(t *testing.T) {
	s := newTokenServer(t)
	token := pairViewer(t, s)

	rec := doAs(t, s, http.MethodGet, "/api/whoami", "", token)
	if rec.Code != http.StatusOK {
		t.Fatalf("whoami with token = %d: %s", rec.Code, rec.Body.String())
	}
	var out map[string]string
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if out["role"] != "viewer" || out["name"] != "phone" {
		t.Fatalf("whoami with token = %v", out)
	}
}

func TestViewerTokenIsReadOnlyEverywhere(t *testing.T) {
	s := newTokenServer(t)
	token := pairViewer(t, s)

	if rec := doAs(t, s, http.MethodGet, "/api/version", "", token); rec.Code != http.StatusOK {
		t.Fatalf("GET /api/version as viewer = %d: %s", rec.Code, rec.Body.String())
	}
	// One route per verb and per area: the guard is in the middleware, so
	// these are samples, not an exhaustive list.
	writes := []struct{ method, target, body string }{
		{http.MethodPost, "/api/sqm", `{"enabled":true,"download":100000,"upload":20000}`},
		{http.MethodPost, "/api/reboot", ""},
		{http.MethodPut, "/api/update/schedule", `{}`},
		{http.MethodDelete, "/api/tokens/phone", ""},
		{http.MethodPost, "/api/pair", `{"name":"other"}`},
	}
	for _, w := range writes {
		rec := doAs(t, s, w.method, w.target, w.body, token)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("%s %s as viewer = %d, want 403", w.method, w.target, rec.Code)
		}
	}
}

func TestDeletingATokenKillsItImmediately(t *testing.T) {
	s := newTokenServer(t)
	token := pairViewer(t, s)

	if rec := doAs(t, s, http.MethodDelete, "/api/tokens/phone", "", ""); rec.Code != http.StatusNoContent {
		t.Fatalf("delete = %d: %s", rec.Code, rec.Body.String())
	}
	if rec := doAs(t, s, http.MethodGet, "/api/whoami", "", token); rec.Code != http.StatusUnauthorized {
		t.Fatalf("whoami after delete = %d, want 401", rec.Code)
	}
}

func TestTokenSurvivesAServerRestart(t *testing.T) {
	dir := t.TempDir()
	auth.SecretPathForTest(t, dir)
	t.Cleanup(auth.SetTokensPathForTest(dir + "/netgrip.tokens"))
	first := New("", "test-version", false, "", 8090)
	token := pairViewer(t, first)

	second := New("", "test-version", false, "", 8090)
	if rec := doAs(t, second, http.MethodGet, "/api/version", "", token); rec.Code != http.StatusOK {
		t.Fatalf("token after restart = %d, want 200", rec.Code)
	}
}

func TestBadBearerIsUnauthorized(t *testing.T) {
	s := newTokenServer(t)
	for _, bearer := range []string{"ngt_nope", "not-a-token"} {
		if rec := doAs(t, s, http.MethodGet, "/api/version", "", bearer); rec.Code != http.StatusUnauthorized {
			t.Fatalf("bearer %q = %d, want 401", bearer, rec.Code)
		}
	}
}

func TestTokenListMarksFleetManagerTokens(t *testing.T) {
	s := newTokenServer(t)
	if _, err := auth.AddToken("phone", auth.RoleViewer); err != nil {
		t.Fatal(err)
	}
	if _, err := auth.AddToken("fleet-manager-gw-a1b2c3", auth.RoleOwner); err != nil {
		t.Fatal(err)
	}
	rec := doAs(t, s, http.MethodGet, "/api/tokens", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("list = %d: %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Tokens []struct {
			Name  string `json:"name"`
			Role  string `json:"role"`
			Fleet bool   `json:"fleet"`
		} `json:"tokens"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Tokens) != 2 {
		t.Fatalf("tokens = %+v", out.Tokens)
	}
	for _, tok := range out.Tokens {
		want := tok.Name == "fleet-manager-gw-a1b2c3"
		if tok.Fleet != want {
			t.Errorf("%s: fleet = %v, want %v", tok.Name, tok.Fleet, want)
		}
	}
}

func TestTokenEndpointsListWhatWasIssued(t *testing.T) {
	s := newTokenServer(t)
	pairViewer(t, s)
	rec := doAs(t, s, http.MethodGet, "/api/tokens", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("list = %d: %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Tokens []auth.Token `json:"tokens"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if len(out.Tokens) != 1 || out.Tokens[0].Name != "phone" || out.Tokens[0].Role != auth.RoleViewer {
		t.Fatalf("tokens = %+v", out.Tokens)
	}
	if out.Tokens[0].Hash != "" {
		t.Fatal("the list leaked a hash")
	}
}

// A viewer token is read only, but some reads hand out credentials that can
// write: the executor token alone drives POST /api/executor/apply. Those
// stay with the owner.
func TestViewerCannotReadCredentials(t *testing.T) {
	s := newTokenServer(t)
	viewer := pairViewer(t, s)
	for _, target := range []string{
		"/api/executor/token",
		"/api/push-config",
		"/api/mcp",
		"/api/config/snapshot/export?id=x",
		// Both hand out a credential in plain text (the active TLS private
		// key and the Wi-Fi passphrase): a read-only token must not read them.
		"/api/tls/export",
		"/api/wifi/key?section=default_radio0",
		// The AdGuard Home password and the SNMP write community.
		"/api/dns/adguard/credentials",
		"/api/snmp",
	} {
		rec := doAs(t, s, http.MethodGet, target, "", viewer)
		if rec.Code != http.StatusForbidden {
			t.Errorf("viewer GET %s = %d, want 403: %s", target, rec.Code, rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), "token\":\"") {
			t.Errorf("viewer GET %s leaked a token: %s", target, rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), "PRIVATE KEY") {
			t.Errorf("viewer GET %s leaked a private key: %s", target, rec.Body.String())
		}
	}
}

func TestOwnerTokenStillReadsOwnerOnlyRoutes(t *testing.T) {
	s := newTokenServer(t)
	rec := doAs(t, s, http.MethodPost, "/api/pair", `{"name":"laptop","role":"owner"}`, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("pair owner = %d: %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Link string `json:"link"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	u, _ := url.Parse(out.Link)
	owner := u.Query().Get("t")
	if got := doAs(t, s, http.MethodGet, "/api/mcp", "", owner).Code; got == http.StatusForbidden {
		t.Fatalf("owner token GET /api/mcp = 403")
	}
	if got := doAs(t, s, http.MethodGet, "/api/mcp", "", "").Code; got == http.StatusForbidden {
		t.Fatalf("owner session GET /api/mcp = 403")
	}
}

// The phone compares this fingerprint with the certificate it is shown before
// it sends the token (#1491).
func TestPairLinkNamesTheCertificateThePanelServes(t *testing.T) {
	s := newTokenServer(t)
	certFile, keyFile := writePair(t, t.TempDir(), "router")
	reloader, err := NewCertReloader(certFile, keyFile)
	if err != nil {
		t.Fatal(err)
	}
	served, err := reloader.GetCertificate(nil)
	if err != nil {
		t.Fatal(err)
	}
	want := fmt.Sprintf("%x", sha256.Sum256(served.Certificate[0]))
	s.secure, s.servingCert = true, certFile
	rec := doAs(t, s, http.MethodPost, "/api/pair", `{"name":"tls","role":"viewer"}`, "")
	var out struct{ Link string }
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(out.Link)
	if err != nil {
		t.Fatal(err)
	}
	if got := u.Query().Get("f"); got != want {
		t.Fatalf("fingerprint = %q, want %q (%s)", got, want, rec.Body.String())
	}
}
