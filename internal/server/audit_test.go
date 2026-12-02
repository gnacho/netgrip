package server

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"

	"github.com/gnacho/netgrip/internal/modules"
)

// Every mutating request leaves a row naming who did it, including the ones
// the router refuses (#964).
func TestAuditRecordsWritesWithTheTokenThatMadeThem(t *testing.T) {
	dir := t.TempDir()
	t.Cleanup(modules.SetAuditPathForTest(filepath.Join(dir, "audit.json")))
	s := newTokenServer(t)
	token := pairViewer(t, s)

	// A refused write: the viewer token is named in the row.
	if rec := doAs(t, s, http.MethodPost, "/api/tokens", `{"name":"x","role":"owner"}`, token); rec.Code != http.StatusForbidden {
		t.Fatalf("viewer write = %d, want 403", rec.Code)
	}
	// An owner write that fails validation: still a row, with its status.
	if rec := doAs(t, s, http.MethodPost, "/api/tokens", `{`, ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad owner write = %d, want 400", rec.Code)
	}
	// A read: no row.
	if rec := doAs(t, s, http.MethodGet, "/api/version", "", ""); rec.Code != http.StatusOK {
		t.Fatalf("read = %d", rec.Code)
	}

	entries := modules.ListAudit(10)
	// Three writes: the pairing that created the token, the refused write and
	// the bad owner write. Newest first.
	if len(entries) != 3 {
		t.Fatalf("entries = %d, want three writes: %+v", len(entries), entries)
	}
	if entries[0].Subject != "owner" || entries[0].Status != http.StatusBadRequest {
		t.Fatalf("newest = %+v", entries[0])
	}
	if entries[1].Subject != "phone" || entries[1].Status != http.StatusForbidden {
		t.Fatalf("middle = %+v", entries[1])
	}
	if entries[1].Method != http.MethodPost || entries[1].Path != "/api/tokens" {
		t.Fatalf("row = %+v", entries[1])
	}
	if entries[2].Path != "/api/pair" {
		t.Fatalf("oldest = %+v, want the pairing", entries[2])
	}
}

func TestAuditEndpointIsOwnerOnlyAndReportsTheLog(t *testing.T) {
	dir := t.TempDir()
	t.Cleanup(modules.SetAuditPathForTest(filepath.Join(dir, "audit.json")))
	s := newTokenServer(t)
	token := pairViewer(t, s)
	doAs(t, s, http.MethodPost, "/api/tokens", `{`, "")

	if rec := doAs(t, s, http.MethodGet, "/api/audit", "", token); rec.Code != http.StatusForbidden {
		t.Fatalf("viewer reading the audit = %d, want 403", rec.Code)
	}
	rec := doAs(t, s, http.MethodGet, "/api/audit", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("owner reading the audit = %d: %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Entries []modules.AuditEntry `json:"entries"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(out.Entries) != 2 || out.Entries[0].Subject != "owner" || out.Entries[0].Status != http.StatusBadRequest {
		t.Fatalf("entries = %+v", out.Entries)
	}
}

// A failed token is still an attempt worth recording: the row says anonymous.
func TestAuditRecordsAnonymousAttempts(t *testing.T) {
	dir := t.TempDir()
	t.Cleanup(modules.SetAuditPathForTest(filepath.Join(dir, "audit.json")))
	s := newTokenServer(t)

	if rec := doAs(t, s, http.MethodPost, "/api/tokens", `{}`, "ngt_bad"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("bad token = %d, want 401", rec.Code)
	}
	entries := modules.ListAudit(5)
	if len(entries) != 1 || entries[0].Subject != "anonymous" || entries[0].Status != http.StatusUnauthorized {
		t.Fatalf("entries = %+v", entries)
	}
}
