package server

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gnacho/netgrip/internal/modules"
)

// /api/executor/apply is the one write path with no session behind it: it
// authenticates with the shared token and is registered without requireAuth,
// which is also where the auditing lives. The result was a path that could
// rewrite the configuration of the router and leave the audit page empty, so
// "who changed this" had no answer for precisely the changes nobody in the
// house made by hand (#1329).
func TestTheRemotePathIsAudited(t *testing.T) {
	dir := t.TempDir()
	t.Cleanup(modules.SetAuditPathForTest(filepath.Join(dir, "audit.json")))
	s := New("http://127.0.0.1/ubus", "test", false, "", 8090)

	// A rejected token is the interesting row: either the orchestrator is
	// out of date or somebody is knocking.
	req := httptest.NewRequest(http.MethodPost, "/api/executor/apply",
		strings.NewReader(`{"ops":[]}`))
	req.Header.Set("Authorization", "Bearer not-the-token")
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("a wrong token = %d, want 401: %s", rec.Code, rec.Body.String())
	}
	entries := modules.ListAudit(10)
	if len(entries) != 1 {
		t.Fatalf("a rejected token left %d rows, want one: %+v", len(entries), entries)
	}
	if entries[0].Path != "/api/executor/apply" || entries[0].Status != http.StatusUnauthorized {
		t.Fatalf("row = %+v, want a rejected executor write", entries[0])
	}
}

// A batch refused by the policy has to be auditable too: that is the shape a
// stolen token takes, and it is the row an operator would go looking for.
func TestARefusedRemoteBatchIsAudited(t *testing.T) {
	dir := t.TempDir()
	t.Cleanup(modules.SetAuditPathForTest(filepath.Join(dir, "audit.json")))
	s := New("http://127.0.0.1/ubus", "test", false, "", 8090)

	req := httptest.NewRequest(http.MethodPost, "/api/executor/apply",
		strings.NewReader(`{"ops":[{"kind":"service","args":["dropbear","stop"]}]}`))
	req.Header.Set("Authorization", "Bearer "+modules.GetExecutorToken())
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("the handler answers the response in the body: %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "dropbear") {
		t.Fatalf("the body does not say what was refused: %s", rec.Body.String())
	}
	entries := modules.ListAudit(10)
	if len(entries) != 1 || entries[0].Status != http.StatusConflict {
		t.Fatalf("a refused batch left %+v, want one row with 409", entries)
	}
	if !strings.Contains(entries[0].Subject, "1 ops") {
		t.Fatalf("the row does not say how big the batch was: %+v", entries[0])
	}
}
