package server

import (
	"net/http"
	"path/filepath"
	"testing"

	"github.com/gnacho/netgrip/internal/modules"
)

// The configuration templates are gone (#1792) while the port templates, a
// different feature, stay. The POST carries no id, so it applies nothing even
// where the route exists.
func TestTemplatesRouteGone(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	t.Cleanup(modules.SetAuditPathForTest(filepath.Join(t.TempDir(), "audit.json")))
	s := newTokenServer(t)

	for method, body := range map[string]string{http.MethodGet: "", http.MethodPost: "{}"} {
		if rec := doAs(t, s, method, "/api/templates", body, ""); rec.Code != http.StatusNotFound {
			t.Errorf("%s /api/templates = %d %s, want 404", method, rec.Code, rec.Body.String())
		}
	}
	if rec := doAs(t, s, http.MethodGet, "/api/port-templates", "", ""); rec.Code != http.StatusOK {
		t.Errorf("GET /api/port-templates = %d %s, want 200", rec.Code, rec.Body.String())
	}
}
