package server

import (
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"regexp"
	"strings"
)

// frameHeaders keeps other pages from showing the panel in a frame and getting
// an administrator to click on it: those requests come from the panel itself,
// so crossSiteBrowserWrite lets them through (#1952). The panel frames its own
// terminal, which is why this is not a flat refusal.
func frameHeaders(h http.Header) {
	h.Set("X-Frame-Options", "SAMEORIGIN")
	h.Set("Content-Security-Policy", "frame-ancestors 'self'")
	h.Set("X-Content-Type-Options", "nosniff")
}

var reInlineScript = regexp.MustCompile(`(?s)<script>(.*?)</script>`)

// pagePolicy is the Content-Security-Policy of the panel's page. Its inline
// scripts are allowed by their hash, taken from the page that is served, so
// editing one cannot leave it blocked. Styles stay open: components write them
// inline. Images too, over HTTPS: the traffic page shows the icon of each site,
// asked to the site itself.
func pagePolicy(index []byte) string {
	scripts := "script-src 'self'"
	for _, m := range reInlineScript.FindAllSubmatch(index, -1) {
		sum := sha256.Sum256(m[1])
		scripts += " 'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
	}
	return strings.Join([]string{
		"default-src 'self'",
		scripts,
		"style-src 'self' 'unsafe-inline'",
		"img-src 'self' data: blob: https:",
		"font-src 'self' data:",
		"object-src 'none'",
		"base-uri 'self'",
		"form-action 'self'",
		"frame-ancestors 'self'",
	}, "; ")
}
