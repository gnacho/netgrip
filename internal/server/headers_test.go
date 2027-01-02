package server

import (
	"crypto/sha256"
	"encoding/base64"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestEveryResponseRefusesForeignFrames(t *testing.T) {
	s := New("", "test", false, "", 0)
	for _, path := range []string{"/", "/devices", "/api/session", "/api/status", "/terminal/"} {
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		h := rec.Header()
		// The terminal is a frame of the panel, so the panel has to stay in.
		if h.Get("X-Frame-Options") != "SAMEORIGIN" || !strings.Contains(h.Get("Content-Security-Policy"), "frame-ancestors 'self'") {
			t.Errorf("%s can be framed: %v", path, h)
		}
		if h.Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("%s: content type is open to guessing", path)
		}
	}
}

func TestPagePolicyAllowsOnlyItsOwnScripts(t *testing.T) {
	inline := "\n  var a = 1;\n"
	got := pagePolicy([]byte(`<head><script>` + inline + `</script></head><script type="module" src="/assets/x.js"></script>`))
	sum := sha256.Sum256([]byte(inline))
	if want := "script-src 'self' 'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "';"; !strings.Contains(got, want) {
		t.Errorf("missing %q in %q", want, got)
	}
	if !strings.Contains(got, "img-src 'self' data: blob: https:;") {
		t.Errorf("the icons of the sites in the traffic page are blocked: %q", got)
	}
	if strings.Contains(strings.SplitN(got, "style-src", 2)[0], "unsafe") {
		t.Errorf("any script could run: %q", got)
	}
}
