package server

import (
	"net/http"
	"net/url"
	"strings"
)

// crossSiteBrowserWrite reports a cookie-authenticated request that a browser
// sent on behalf of a page that is not the panel itself.
//
// SameSite=Lax is not enough on a router. "Site" ignores the port and, for an
// IP literal, is the IP itself: LuCI on :80, AdGuard Home on :3000, a WebDAV
// share or any LAN service published on the same address are all the same
// site as the panel, so the browser attaches the session cookie to a form
// POST or a fetch they trigger. The handlers decode JSON from the body
// without checking Content-Type, so a text/plain form is enough to drive
// them.
//
// The check only applies when the request carries no Authorization header:
// Bearer tokens (devices, NetPulse, MCP) are not ambient credentials and a
// page cannot make the browser add one. Safe methods pass, except a
// WebSocket upgrade, which a foreign page can open with the cookie attached
// (cross-site WebSocket hijacking of the terminal proxy).
//
// Sec-Fetch-Site is preferred because the browser computes it against the
// URL it actually requested, so a reverse proxy that rewrites Host does not
// break it. Without it (old browsers), Origin must match the Host the
// request arrived with. A request with neither header is not from a
// browser page and is let through, so curl scripts with a cookie keep
// working.
func crossSiteBrowserWrite(r *http.Request) bool {
	if r.Header.Get("Authorization") != "" {
		return false
	}
	if !unsafeMethod(r.Method) && !isWebSocketUpgrade(r) {
		return false
	}
	switch r.Header.Get("Sec-Fetch-Site") {
	case "same-origin", "none":
		return false
	case "":
		// Fall through to the Origin check.
	default: // "same-site", "cross-site"
		return true
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		return false
	}
	if origin == "null" {
		// Sandboxed frames, data: URLs, some redirects: never the panel.
		return true
	}
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" {
		return true
	}
	if strings.EqualFold(u.Host, r.Host) {
		return false
	}
	if fwd := r.Header.Get("X-Forwarded-Host"); fwd != "" && strings.EqualFold(u.Host, fwd) {
		return false
	}
	return true
}

func unsafeMethod(m string) bool {
	switch m {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return false
	}
	return true
}

func isWebSocketUpgrade(r *http.Request) bool {
	return strings.EqualFold(r.Header.Get("Upgrade"), "websocket")
}
