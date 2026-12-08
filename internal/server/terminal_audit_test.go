package server

import (
	"net/http"
	"path/filepath"
	"testing"

	"github.com/gnacho/netgrip/internal/modules"
)

// The terminal start is a mutation, so requireAuth already audits it. What
// this pins is that a failed start is recorded as a failure: it used to be
// answered with 200 and a "failed" body, which left a successful-looking row
// for a shell that never opened.
func TestTerminalFailureIsAuditedAsFailure(t *testing.T) {
	dir := t.TempDir()
	t.Cleanup(modules.SetAuditPathForTest(filepath.Join(dir, "audit.json")))
	s := New("http://127.0.0.1/ubus", "test", false, "", 8090)

	// No ttyd in the test environment: the start cannot work.
	rec := authedRequest(t, s, http.MethodPost, "/api/terminal", `{"enabled":true}`)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("start = %d, body %s", rec.Code, rec.Body.String())
	}
	entries := modules.ListAudit(10)
	if len(entries) != 1 {
		t.Fatalf("entries = %d, want one: %+v", len(entries), entries)
	}
	if entries[0].Path != "/api/terminal" || entries[0].Status != http.StatusInternalServerError {
		t.Fatalf("row = %+v, want a failed terminal write", entries[0])
	}
}

func TestTerminalStopIsAudited(t *testing.T) {
	dir := t.TempDir()
	t.Cleanup(modules.SetAuditPathForTest(filepath.Join(dir, "audit.json")))
	s := New("http://127.0.0.1/ubus", "test", false, "", 8090)

	if rec := authedRequest(t, s, http.MethodPost, "/api/terminal", `{"enabled":false}`); rec.Code != http.StatusOK {
		t.Fatalf("stop = %d, body %s", rec.Code, rec.Body.String())
	}
	entries := modules.ListAudit(10)
	if len(entries) != 1 || entries[0].Path != "/api/terminal" || entries[0].Status != http.StatusOK {
		t.Fatalf("entries = %+v", entries)
	}
}

func TestTerminalGetIsNotAudited(t *testing.T) {
	dir := t.TempDir()
	t.Cleanup(modules.SetAuditPathForTest(filepath.Join(dir, "audit.json")))
	s := New("http://127.0.0.1/ubus", "test", false, "", 8090)

	if rec := authedRequest(t, s, http.MethodGet, "/api/terminal", ""); rec.Code != http.StatusOK {
		t.Fatalf("get = %d", rec.Code)
	}
	if entries := modules.ListAudit(10); len(entries) != 0 {
		t.Fatalf("a read wrote an audit row: %+v", entries)
	}
}
