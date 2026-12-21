package server

import (
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/gnacho/netgrip/internal/auth"
)

// The cross-site guard lives in requireAuth, so every handler registered
// through it - or through requireOwner and requireFleetGateway, which wrap it
// - is covered. What nothing checked is the registration itself: a handler
// wired straight to the mux skips the guard entirely, which is how
// /api/executor/apply and the NetPulse agent restart ended up carrying their
// own copy of the check. A new one would be a silent hole (#1334).
//
// Enumerating the table is the awkward part: http.ServeMux does not report
// what was registered, so this reads the registrations out of the source. The
// alternative was routing all 383 calls through a recording helper, a diff
// over the whole file for no runtime gain. The floor assertions below are
// what keeps a source change from quietly turning this into a test of
// nothing.
var muxRegistration = regexp.MustCompile(`mux\.HandleFunc\("([A-Z]+) ([^"]+)"`)

// routeWildcard replaces a ServeMux wildcard with something a handler can
// receive, so DELETE /api/tokens/{name} is requested as a real path.
var routeWildcard = regexp.MustCompile(`\{[^}]*\}`)

type registeredRoute struct {
	method  string
	pattern string
}

func registeredWriteRoutes(t *testing.T) []registeredRoute {
	t.Helper()
	src, err := os.ReadFile("server.go")
	if err != nil {
		t.Fatalf("the route table could not be read: %v", err)
	}
	all := muxRegistration.FindAllStringSubmatch(string(src), -1)
	if len(all) < 300 {
		t.Fatalf("found %d registrations, expected the whole table: the regex no longer matches how routes are registered, which would make this test pass by finding nothing", len(all))
	}
	var routes []registeredRoute
	for _, m := range all {
		switch m[1] {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
			continue
		}
		routes = append(routes, registeredRoute{method: m[1], pattern: m[2]})
	}
	if len(routes) < 150 {
		t.Fatalf("found %d write routes, expected ~220", len(routes))
	}
	return routes
}

// reachesTheHandlerWithAnAmbientCookie are the write routes that answer a
// cross-site request with something other than 403, each for a stated reason.
// Anything else in here is a hole.
var reachesTheHandlerWithAnAmbientCookie = map[string]string{
	// Bearer only: the session cookie is not a credential on this route, so
	// a cookie-carrying request is unauthenticated whatever its origin, and
	// the 401 says so before any op is decoded.
	"POST /api/executor/apply": "401",
}

// TestNoWriteRouteAcceptsACrossSiteCookie walks the whole table rather than a
// handful of routes, because the risk this covers is a handler that never
// goes through the guard, and that is a property of the registration.
func TestNoWriteRouteAcceptsACrossSiteCookie(t *testing.T) {
	routes := registeredWriteRoutes(t)
	s := New("http://127.0.0.1/ubus", "test", false, "", 8090)
	dir := t.TempDir()
	auth.SecretPathForTest(t, dir)
	tok, err := auth.NewSessionToken(10 * time.Minute)
	if err != nil {
		t.Fatalf("issue session: %v", err)
	}
	cookie := s.sessionCookieFor(tok, 3600)

	// Two ways a browser says "this came from somewhere else": the header it
	// computes itself, and the Origin fallback for browsers too old to send
	// it. Both have to be refused, and neither request should reach a
	// handler, which is also why sweeping 221 routes is cheap.
	for _, probe := range []struct {
		name    string
		headers map[string]string
	}{
		{"Sec-Fetch-Site", map[string]string{"Sec-Fetch-Site": "same-site"}},
		{"Origin", map[string]string{"Origin": "http://192.168.1.1:3000"}},
	} {
		for _, rt := range routes {
			target := routeWildcard.ReplaceAllString(rt.pattern, "netgrip-sweep")
			req := httptest.NewRequest(rt.method, target, strings.NewReader("{}"))
			req.Header.Set("Content-Type", "application/json")
			for k, v := range probe.headers {
				req.Header.Set(k, v)
			}
			req.AddCookie(cookie)
			rec := httptest.NewRecorder()
			s.mux.ServeHTTP(rec, req)

			key := rt.method + " " + rt.pattern
			if want, ok := reachesTheHandlerWithAnAmbientCookie[key]; ok {
				if rec.Code != http.StatusUnauthorized || want != "401" {
					t.Errorf("%s via %s: got %d, the exception says %s", key, probe.name, rec.Code, want)
				}
				continue
			}
			if rec.Code != http.StatusForbidden {
				t.Errorf("%s via %s: got %d, want 403 - is this handler registered outside requireAuth?",
					key, probe.name, rec.Code)
				continue
			}
			if !strings.Contains(rec.Body.String(), "cross-site") {
				t.Errorf("%s via %s: 403 without naming the reason: %s", key, probe.name, rec.Body.String())
			}
		}
	}
}

// And the other half of the same property: a request with no browser
// metadata at all is not a page, so it must still reach its handler. A guard
// that refused everything would pass the sweep above and break every script
// and device that talks to the panel with a cookie.
func TestAWriteWithoutBrowserMetadataIsNotRefused(t *testing.T) {
	s := New("http://127.0.0.1/ubus", "test", false, "", 8090)
	dir := t.TempDir()
	auth.SecretPathForTest(t, dir)
	tok, err := auth.NewSessionToken(10 * time.Minute)
	if err != nil {
		t.Fatalf("issue session: %v", err)
	}

	// A route whose handler neither touches uci nor leaves the process.
	req := httptest.NewRequest("PUT", "/api/selfupdate/schedule",
		strings.NewReader(`{"enabled":true,"intervalHours":12}`))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(s.sessionCookieFor(tok, 3600))
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, req)

	if rec.Code == http.StatusForbidden {
		t.Fatalf("a request with no Origin and no Sec-Fetch-Site was refused: %s", rec.Body.String())
	}
}
