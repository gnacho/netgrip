package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gnacho/netgrip/internal/auth"
)

// authedRequestWithHeaders is authedRequest plus the fetch metadata a browser
// attaches, so a test can tell "the guard let this through" from "the guard
// refused it" on a request that carries a real session.
func authedRequestWithHeaders(t *testing.T, s *Server, method, target, body string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	dir := t.TempDir()
	auth.SecretPathForTest(t, dir)
	tok, err := auth.NewSessionToken(10 * time.Minute)
	if err != nil {
		t.Fatalf("issue session: %v", err)
	}
	var req *http.Request
	if body == "" {
		req = httptest.NewRequest(method, target, nil)
	} else {
		req = httptest.NewRequest(method, target, strings.NewReader(body))
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	req.AddCookie(s.sessionCookieFor(tok, 3600))
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, req)
	return rec
}

// TestTheGuardRefusesCrossSiteAndLetsThePanelThrough exercises the guard on
// real routes with a valid session, which is what the unit test of
// crossSiteBrowserWrite cannot show: that the panel's own writes still reach
// their handler, and that an identical write from a page on another port of
// the same address never does.
//
// The handlers themselves need uci, which the suite does not have, so the
// assertion is deliberately about the refusal and not about the outcome: a
// same-origin write must get anything other than 403, a same-site one must
// get exactly 403.
func TestTheGuardRefusesCrossSiteAndLetsThePanelThrough(t *testing.T) {
	routes := []struct {
		method string
		target string
		body   string
	}{
		// The schedule of the self-update: a write that touches no network
		// config, which is the one an operator can safely use to check this.
		{"PUT", "/api/selfupdate/schedule", `{"enabled":true,"intervalHours":12}`},
		// A risky apply, the path the confirm window hangs off.
		{"POST", "/api/wifi", `{"section":"default_radio0","ssid":"x"}`},
	}
	for _, rt := range routes {
		t.Run(rt.method+" "+rt.target, func(t *testing.T) {
			s := New("http://127.0.0.1/ubus", "test", false, "", 8090)

			panelWrite := authedRequestWithHeaders(t, s, rt.method, rt.target, rt.body, map[string]string{
				"Content-Type":   "application/json",
				"Sec-Fetch-Site": "same-origin",
			})
			if panelWrite.Code == http.StatusForbidden {
				t.Fatalf("the panel's own write was refused: %d %s", panelWrite.Code, panelWrite.Body.String())
			}

			// Same request, same cookie, sent by a page served from another
			// port of the router: LuCI, AdGuard, a WebDAV share.
			foreignWrite := authedRequestWithHeaders(t, s, rt.method, rt.target, rt.body, map[string]string{
				"Content-Type":   "application/json",
				"Sec-Fetch-Site": "same-site",
			})
			if foreignWrite.Code != http.StatusForbidden {
				t.Fatalf("cross-site write got %d, want 403", foreignWrite.Code)
			}
			if !strings.Contains(foreignWrite.Body.String(), "cross-site") {
				t.Fatalf("403 body does not name the reason: %s", foreignWrite.Body.String())
			}
		})
	}
}
