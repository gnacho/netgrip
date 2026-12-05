package server

import (
	"net/http/httptest"
	"strings"
	"testing"
)

// The router has no /etc/mime.types and Go's builtin table does not know
// .webmanifest, so the handler has to name the type or the browser ignores
// the manifest.
func TestSPAServesTheWebManifestWithItsType(t *testing.T) {
	s := New("", "test", false, "", 0)
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, httptest.NewRequest("GET", "/site.webmanifest", nil))
	if rec.Code != 200 {
		t.Fatalf("status = %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/manifest+json") {
		t.Fatalf("content-type = %q", ct)
	}
}
