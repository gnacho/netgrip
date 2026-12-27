package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gnacho/netgrip/internal/auth"
)

// withSessionCookie sends a request carrying value as the session cookie, the
// way the panel's own page does.
func withSessionCookie(s *Server, method, target, value string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, nil)
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.AddCookie(s.sessionCookieFor(value, 3600))
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, req)
	return rec
}

func revokedSessions(s *Server) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.revoked)
}

// Logout is outside requireAuth, and nothing ever removes an entry from the
// revoked map, so it must only remember sessions the panel issued: a cookie
// that is not one never authenticates, has nothing to revoke, and would
// otherwise be memory handed to whoever reaches the port. The answer is the
// same either way, so the browser still drops whatever it was holding.
func TestLogoutRemembersNothingForACookieThatIsNotASession(t *testing.T) {
	auth.SecretPathForTest(t, t.TempDir())
	expired, err := auth.NewSessionToken(-time.Minute)
	if err != nil {
		t.Fatalf("issue session: %v", err)
	}
	s := New("http://127.0.0.1:1/ubus", "test", false, "", 0)

	for name, value := range map[string]string{
		"junk":             strings.Repeat("x", 4096),
		"shaped like one":  "0.9999999999.00112233445566778899aabbccddeeff.deadbeef",
		"expired":          expired,
		"signed elsewhere": expired[:strings.LastIndex(expired, ".")+1] + strings.Repeat("0", 64),
	} {
		rec := withSessionCookie(s, "POST", "/api/logout", value)
		if rec.Code != http.StatusNoContent {
			t.Errorf("%s: status = %d, want %d", name, rec.Code, http.StatusNoContent)
		}
		cleared := false
		for _, c := range rec.Result().Cookies() {
			if c.Name == s.sessionCookieName() && c.MaxAge < 0 {
				cleared = true
			}
		}
		if !cleared {
			t.Errorf("%s: logout left the cookie in the browser", name)
		}
	}
	if got := revokedSessions(s); got != 0 {
		t.Errorf("%d entries remembered for cookies that were never sessions, want 0", got)
	}
}

// What logout is for: the session it is sent stops working at once, not
// when the cookie would have expired.
func TestLogoutRevokesTheSessionItIsSent(t *testing.T) {
	auth.SecretPathForTest(t, t.TempDir())
	token, err := auth.NewSessionToken(10 * time.Minute)
	if err != nil {
		t.Fatalf("issue session: %v", err)
	}
	s := New("http://127.0.0.1:1/ubus", "test", false, "", 0)

	if rec := withSessionCookie(s, "GET", "/api/whoami", token); rec.Code != http.StatusOK {
		t.Fatalf("before logout: whoami = %d, want %d", rec.Code, http.StatusOK)
	}
	if rec := withSessionCookie(s, "POST", "/api/logout", token); rec.Code != http.StatusNoContent {
		t.Fatalf("logout = %d, want %d", rec.Code, http.StatusNoContent)
	}
	if rec := withSessionCookie(s, "GET", "/api/whoami", token); rec.Code != http.StatusUnauthorized {
		t.Fatalf("after logout: whoami = %d, want %d", rec.Code, http.StatusUnauthorized)
	}
	if got := revokedSessions(s); got != 1 {
		t.Errorf("%d sessions revoked, want 1", got)
	}
}
