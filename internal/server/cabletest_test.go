package server

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gnacho/netgrip/internal/modules"
)

// The cable test acts on the ports, so only a write starts it (#1766). With no
// ethtool in PATH the probe names the tool it misses, which tells an answer of
// the probe from any other one without testing a port.
func TestCableTestStartsOnlyWithPost(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	t.Cleanup(modules.SetAuditPathForTest(filepath.Join(t.TempDir(), "audit.json")))
	s := newTokenServer(t)
	viewer := pairViewer(t, s)
	ran := func(rec *httptest.ResponseRecorder) bool {
		return strings.Contains(rec.Body.String(), `"missing_tool":"ethtool-full"`)
	}

	for _, method := range []string{http.MethodGet, http.MethodHead} {
		for name, token := range map[string]string{"owner": "", "viewer": viewer} {
			if rec := doAs(t, s, method, "/api/cable-test", "", token); rec.Code != http.StatusNotFound || ran(rec) {
				t.Errorf("%s as %s = %d %s, want 404 and no test", method, name, rec.Code, rec.Body.String())
			}
		}
	}
	if rec := doAs(t, s, http.MethodPost, "/api/cable-test", "", viewer); rec.Code != http.StatusForbidden || ran(rec) {
		t.Errorf("POST as viewer = %d %s, want 403 and no test", rec.Code, rec.Body.String())
	}
	if rec := doAs(t, s, http.MethodPost, "/api/cable-test", "", ""); rec.Code != http.StatusOK || !ran(rec) {
		t.Errorf("POST as owner = %d %s, want 200 and the probe's answer", rec.Code, rec.Body.String())
	}
	if rows := modules.ListAudit(1); len(rows) != 1 || rows[0].Path != "/api/cable-test" || rows[0].Subject != "owner" || rows[0].Status != http.StatusOK {
		t.Errorf("newest audit row = %+v, want the test the owner ran", rows)
	}
}
