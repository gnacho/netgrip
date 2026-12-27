package modules

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type usteerPeer struct {
	password     string
	confirmID    string
	changeID     string
	failProfile  bool
	failConfig   bool
	confirmFail  bool
	configs      []map[string]any
	kept         []string
	rolled       []string
	undone       []string
	profileCalls int
}

func (p *usteerPeer) server(t *testing.T) *httptest.Server {
	t.Helper()
	if p.confirmID == "" {
		p.confirmID = "cu"
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/login", func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "netgrip_session", Value: "tok", Path: "/"})
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/api/usteer/profile", func(w http.ResponseWriter, r *http.Request) {
		p.profileCalls++
		if p.failProfile {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(UsteerProfile{Installed: true, Running: true})
	})
	mux.HandleFunc("/api/usteer/config", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		p.configs = append(p.configs, body)
		if p.failConfig {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error":"usteer did not restart"}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status": "applied", "rolled_back": false,
			"state":   UsteerProfile{Installed: true, Running: true},
			"confirm": map[string]any{"id": p.confirmID, "expires": 1},
			"change":  p.changeID,
		})
	})
	mux.HandleFunc("/api/config/confirm", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			ID string `json:"id"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if p.confirmFail && body.ID == p.confirmID {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error":"keep failed"}`))
			return
		}
		p.kept = append(p.kept, body.ID)
		_, _ = w.Write([]byte(`{"status":"kept"}`))
	})
	mux.HandleFunc("/api/config/confirm/rollback", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			ID string `json:"id"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		p.rolled = append(p.rolled, body.ID)
		_, _ = w.Write([]byte(`{"status":"reverted"}`))
	})
	mux.HandleFunc("/api/changes/undo", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			ID string `json:"id"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		p.undone = append(p.undone, body.ID)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status":  "applied",
			"confirm": map[string]any{"id": "undo-" + body.ID, "expires": 1},
		})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func usteerResultByID(report FleetUsteerApplyReport, id string) FleetUsteerApplyResult {
	for _, r := range report.Results {
		if r.ID == id {
			return r
		}
	}
	return FleetUsteerApplyResult{}
}

func TestApplyFleetUsteerRevertsArmedPeersWhenOneFails(t *testing.T) {
	a := &usteerPeer{confirmID: "ca"}
	b := &usteerPeer{failConfig: true}
	seedFleet(t, []FleetNode{
		{ID: "a", Name: "rt1", Address: strings.TrimPrefix(a.server(t).URL, "http://"), Password: "x"},
		{ID: "b", Name: "rt2", Address: strings.TrimPrefix(b.server(t).URL, "http://"), Password: "x"},
	})

	report, err := ApplyFleetUsteer([]string{"a", "b"}, UsteerSettings{Aggressiveness: intPtr(2)}, nil)
	if err != nil {
		t.Fatalf("ApplyFleetUsteer: %v", err)
	}
	if report.OK {
		t.Fatalf("report must not be OK: %+v", report)
	}
	if got := usteerResultByID(report, "a"); got.OK || !strings.Contains(got.Error, "reverted because rt2 failed") {
		t.Fatalf("node a = %+v, want reverted after b failed", got)
	}
	if got := usteerResultByID(report, "b"); got.OK || !strings.Contains(got.Error, "usteer did not restart") {
		t.Fatalf("node b = %+v, want its apply error", got)
	}
	if len(a.configs) != 1 || a.configs[0]["confirm"] != true || a.configs[0]["aggressiveness"] != float64(2) {
		t.Fatalf("node a payload = %+v", a.configs)
	}
	if len(a.rolled) != 1 || a.rolled[0] != "ca" || len(a.kept) != 0 {
		t.Fatalf("node a confirm calls: rolled=%v kept=%v", a.rolled, a.kept)
	}
}

func TestApplyFleetUsteerPreflightAbortsBeforeWriting(t *testing.T) {
	a := &usteerPeer{}
	b := &usteerPeer{failProfile: true}
	seedFleet(t, []FleetNode{
		{ID: "a", Name: "rt1", Address: strings.TrimPrefix(a.server(t).URL, "http://"), Password: "x"},
		{ID: "b", Name: "rt2", Address: strings.TrimPrefix(b.server(t).URL, "http://"), Password: "x"},
	})

	report, err := ApplyFleetUsteer([]string{"a", "b"}, UsteerSettings{Aggressiveness: intPtr(2)}, nil)
	if err != nil {
		t.Fatalf("ApplyFleetUsteer: %v", err)
	}
	if report.OK {
		t.Fatalf("report must not be OK: %+v", report)
	}
	if got := usteerResultByID(report, "b"); got.OK || !strings.Contains(got.Error, "update this node first") {
		t.Fatalf("node b = %+v, want the preflight error", got)
	}
	if got := usteerResultByID(report, "a"); got.OK || !strings.Contains(got.Error, "preflight failed on rt2") {
		t.Fatalf("node a = %+v, want skipped before any write", got)
	}
	if len(a.configs) != 0 {
		t.Fatalf("preflight failure wrote to node a: %+v", a.configs)
	}
}

func TestApplyFleetUsteerUndoesKeptPeerWhenLaterKeepFails(t *testing.T) {
	a := &usteerPeer{confirmID: "ca", changeID: "cha"}
	b := &usteerPeer{confirmID: "cb", changeID: "chb", confirmFail: true}
	seedFleet(t, []FleetNode{
		{ID: "a", Name: "rt1", Address: strings.TrimPrefix(a.server(t).URL, "http://"), Password: "x"},
		{ID: "b", Name: "rt2", Address: strings.TrimPrefix(b.server(t).URL, "http://"), Password: "x"},
	})

	report, err := ApplyFleetUsteer([]string{"a", "b"}, UsteerSettings{Aggressiveness: intPtr(2)}, nil)
	if err != nil {
		t.Fatalf("ApplyFleetUsteer: %v", err)
	}
	if report.OK {
		t.Fatalf("report must not be OK: %+v", report)
	}
	if got := usteerResultByID(report, "b"); got.OK || !strings.Contains(got.Error, "keeping failed") {
		t.Fatalf("node b = %+v, want reverted after its keep failed", got)
	}
	if got := usteerResultByID(report, "a"); got.OK || !strings.Contains(got.Error, "keeping failed on rt2") {
		t.Fatalf("node a = %+v, want undone after rt2 keep failed", got)
	}
	if len(a.undone) != 1 || a.undone[0] != "cha" {
		t.Fatalf("node a undone = %v, want its kept change undone", a.undone)
	}
	if len(a.kept) != 2 || a.kept[0] != "ca" || a.kept[1] != "undo-cha" {
		t.Fatalf("node a kept = %v, want original keep and the undo keep", a.kept)
	}
	if len(b.rolled) != 1 || b.rolled[0] != "cb" {
		t.Fatalf("node b rolled = %v, want its armed window reverted", b.rolled)
	}
}
