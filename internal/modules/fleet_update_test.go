package modules

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// peerSelfUpdate mirrors the contract of the peer's POST /api/selfupdate
// (server.handleSelfUpdateApply): without {"confirm": true} it answers 400
// with a JSON error, the guard that made every fleet update fail (#1477).
func peerSelfUpdate(t *testing.T, gotBody *string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/selfupdate" {
			http.NotFound(w, r)
			return
		}
		var req struct {
			Confirm bool `json:"confirm"`
		}
		raw := new(strings.Builder)
		dec := json.NewDecoder(r.Body)
		err := dec.Decode(&req)
		if gotBody != nil {
			b, _ := json.Marshal(req)
			raw.Write(b)
			*gotBody = raw.String()
		}
		w.Header().Set("Content-Type", "application/json")
		if err != nil || !req.Confirm {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"explicit confirmation required"}`))
			return
		}
		_, _ = w.Write([]byte(`{"status":"updating","restarting":true}`))
	}))
}

func TestTriggerPeerSelfUpdateSendsConfirmation(t *testing.T) {
	var body string
	srv := peerSelfUpdate(t, &body)
	defer srv.Close()

	if err := triggerPeerSelfUpdate(srv.Client(), srv.URL); err != nil {
		t.Fatalf("a peer that requires confirmation rejected the fleet update: %v", err)
	}
	if body != `{"confirm":true}` {
		t.Fatalf("peer received %s, want the confirmation", body)
	}
}

func TestTriggerPeerSelfUpdatePassesThePeerErrorThrough(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte(`{"error":"update already in progress"}`))
	}))
	defer srv.Close()

	err := triggerPeerSelfUpdate(srv.Client(), srv.URL)
	if err == nil || !strings.Contains(err.Error(), "HTTP 409: update already in progress") {
		t.Fatalf("want the peer's own reason, got %v", err)
	}
}
