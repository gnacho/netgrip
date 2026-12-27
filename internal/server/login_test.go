package server

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gnacho/netgrip/internal/auth"
)

// loginPost posts a password to the login handler with no rpcd answer assumed
// until the test wires one.
func loginPost(t *testing.T, s *Server, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest("POST", "/api/login", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, req)
	return rec
}

// A router where rpcd is not running and no HTTP endpoint answers used to be
// reported by the app as "we couldn't reach the router", which sends people to
// check a router that is up (#812). The panel answers 502 so the login screen
// can say which service is missing (#813).
func TestLoginWithoutRPCDIsABadGateway(t *testing.T) {
	s := New("http://127.0.0.1:1/ubus", "test", false, "", 0)
	s.rpcd.Socket = filepath.Join(t.TempDir(), "absent.sock")

	if rec := loginPost(t, s, `{"password":"whatever"}`); rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want %d (%s)", rec.Code, http.StatusBadGateway, rec.Body.String())
	}
}

func TestLoginRefusedIsUnauthorized(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":[6]}`))
	}))
	defer srv.Close()

	s := New(srv.URL, "test", false, "", 0)
	s.rpcd.Socket = filepath.Join(t.TempDir(), "absent.sock")

	if rec := loginPost(t, s, `{"password":"wrong"}`); rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusUnauthorized)
	}
}

func TestLoginAcceptedIssuesTheSessionCookie(t *testing.T) {
	auth.SecretPathForTest(t, t.TempDir())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":[0,{"ubus_rpc_session":"tok"}]}`))
	}))
	defer srv.Close()

	s := New(srv.URL, "test", false, "", 0)
	s.rpcd.Socket = filepath.Join(t.TempDir(), "absent.sock")

	rec := loginPost(t, s, `{"password":"right"}`)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d (%s)", rec.Code, http.StatusNoContent, rec.Body.String())
	}
	cookies := rec.Result().Cookies()
	if len(cookies) == 0 {
		t.Fatal("no session cookie")
	}
	if !auth.ValidSessionToken(cookies[0].Value) {
		t.Fatal("cookie does not carry a valid session token")
	}
}

// The login body is read before anybody has proved who they are, so what the
// panel is willing to read of it is bounded. A body over the limit is refused
// like any other body that is not a login, without being read to the end and
// without its password reaching rpcd; one under the limit logs in as before.
func TestLoginBodyIsBounded(t *testing.T) {
	const limit = 16 << 10
	auth.SecretPathForTest(t, t.TempDir())
	var asked atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":[0,{"ubus_rpc_session":"tok"}]}`))
	}))
	defer srv.Close()

	s := New(srv.URL, "test", false, "", 0)
	s.rpcd.Socket = filepath.Join(t.TempDir(), "absent.sock")

	fits := `{"password":"` + strings.Repeat("a", limit/2) + `"}`
	if rec := loginPost(t, s, fits); rec.Code != http.StatusNoContent {
		t.Fatalf("a body under the limit: status = %d, want %d (%s)", rec.Code, http.StatusNoContent, rec.Body.String())
	}
	if got := asked.Load(); got != 1 {
		t.Fatalf("a body under the limit reached rpcd %d times, want 1", got)
	}

	// Well-formed on purpose: the only thing wrong with it is its size.
	tooBig := `{"password":"` + strings.Repeat("a", 1<<20) + `"}`
	body := strings.NewReader(tooBig)
	req := httptest.NewRequest("POST", "/api/login", body)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "invalid json") {
		t.Errorf("a body over the limit: status = %d (%s), want %d invalid json",
			rec.Code, strings.TrimSpace(rec.Body.String()), http.StatusBadRequest)
	}
	if read := len(tooBig) - body.Len(); read > 2*limit {
		t.Errorf("read %d bytes of a body over the limit, want no more than about %d", read, limit)
	}
	if got := asked.Load(); got != 1 {
		t.Errorf("a body over the limit reached rpcd: %d calls, want still 1", got)
	}
}

// Root is the only account of the panel (ADR-002). An empty name means root:
// the web login and the fleet send none.
func TestOnlyRootSignsIn(t *testing.T) {
	var asked atomic.Int64
	s := loginServer(t, func(body string) bool {
		asked.Add(1)
		return strings.Contains(body, `"username":"root"`) || strings.Contains(body, `"username":"admin"`)
	})
	for _, body := range []string{`{"password":"x"}`, `{"username":"","password":"x"}`, `{"username":"root","password":"x"}`} {
		if rec := loginPost(t, s, body); rec.Code != http.StatusNoContent {
			t.Errorf("%s = %d, want 204", body, rec.Code)
		}
	}
	before := asked.Load()
	for i := range loginFreeAttempts + 1 {
		rec := loginPost(t, s, `{"username":"admin","password":"x"}`)
		if rec.Code != http.StatusUnauthorized || len(rec.Result().Cookies()) != 0 {
			t.Fatalf("login %d as admin = %d with %d cookies, want 401 and none", i+1, rec.Code, len(rec.Result().Cookies()))
		}
	}
	if got := asked.Load(); got != before {
		t.Errorf("rpcd was asked %d times about another account, want none", got-before)
	}
	if rec := loginPost(t, s, `{"username":"admin","password":"x"}`); rec.Code != http.StatusTooManyRequests {
		t.Errorf("after %d logins as admin = %d, want 429", loginFreeAttempts+1, rec.Code)
	}
}
