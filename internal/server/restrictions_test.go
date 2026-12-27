package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRestrictionsNeedASession(t *testing.T) {
	s := New("http://127.0.0.1/ubus", "test", false, "", 8090)
	for _, r := range [][2]string{{"GET", "/api/restrictions"}, {"POST", "/api/restrictions/resume"}} {
		rec := httptest.NewRecorder()
		s.mux.ServeHTTP(rec, httptest.NewRequest(r[0], r[1], nil))
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s %s without a session: %d, want 401", r[0], r[1], rec.Code)
		}
	}
	rec := authedRequest(t, s, "GET", "/api/restrictions", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"suspended":false`) {
		t.Errorf("GET /api/restrictions: %d %s", rec.Code, rec.Body.String())
	}
}
