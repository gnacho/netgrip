package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// GET /api/version is what an open tab polls to notice a binary replaced
// behind its back (#891). It reports the version of the process serving the
// request, so the test pins the value given to New and checks the auth wall.
func TestVersionHandlerReportsRunningVersion(t *testing.T) {
	s := New("http://127.0.0.1/ubus", "v9.9.9", false, "", 8090)

	rec := authedRequest(t, s, "GET", "/api/version", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/version: %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var got struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v (%s)", err, rec.Body.String())
	}
	if got.Version != "v9.9.9" {
		t.Errorf("version = %q, want %q", got.Version, "v9.9.9")
	}
}

func TestVersionHandlerRequiresAuth(t *testing.T) {
	s := New("http://127.0.0.1/ubus", "v9.9.9", false, "", 8090)
	req := httptest.NewRequest("GET", "/api/version", nil)
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("GET /api/version without a session: %d, want 401", rec.Code)
	}
}
