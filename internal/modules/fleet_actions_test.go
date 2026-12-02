package modules

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeFleetPeer answers the two calls fleet actions make: login and the
// action endpoint. It lets each test decide the answer per node.
type fakeFleetPeer struct {
	password string
	// action answers the requested action. nil means 200 with {"status":"applied"}.
	action func(w http.ResponseWriter, r *http.Request)
}

func (f *fakeFleetPeer) server(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/api/login", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Password string `json:"password"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body.Password != f.password {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		http.SetCookie(w, &http.Cookie{Name: "netgrip_http_session", Value: "ok", Path: "/"})
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/api/reboot", func(w http.ResponseWriter, r *http.Request) {
		if f.action != nil {
			f.action(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"started":true}`))
	})
	mux.HandleFunc("/api/sqm", func(w http.ResponseWriter, r *http.Request) {
		if f.action != nil {
			f.action(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"status":"applied","rolled_back":false}`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func seedFleet(t *testing.T, nodes []FleetNode) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "fleet.json")
	data, err := json.Marshal(FleetConfig{Nodes: nodes})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	old := fleetConfigPath
	fleetConfigPath = path
	t.Cleanup(func() { fleetConfigPath = old })
}

func rowByID(rows []FleetActionRow, id string) FleetActionRow {
	for _, row := range rows {
		if row.ID == id {
			return row
		}
	}
	return FleetActionRow{}
}

func TestRebootFleetNodesReportsEachNodeHonestly(t *testing.T) {
	ok := (&fakeFleetPeer{password: "good"}).server(t)
	wrong := (&fakeFleetPeer{password: "other"}).server(t)
	seedFleet(t, []FleetNode{
		{ID: "a", Name: "rt1", Address: ok.URL, Password: "good"},
		{ID: "b", Name: "rt2", Address: wrong.URL, Password: "bad"},
		{ID: "c", Name: "rt3", Address: "192.0.2.1:8090"}, // no password
	})

	rows, err := RebootFleetNodes(nil, true)
	if err != nil {
		t.Fatalf("RebootFleetNodes: %v", err)
	}
	if len(rows) != 3 {
		t.Fatalf("rows = %d, want one per node: %+v", len(rows), rows)
	}
	if got := rowByID(rows, "a"); got.State != fleetApplied {
		t.Fatalf("node a = %+v, want applied", got)
	}
	if got := rowByID(rows, "b"); got.State != fleetFailed || !strings.Contains(got.Error, "password") {
		t.Fatalf("node b = %+v, want failed with the password reason", got)
	}
	if got := rowByID(rows, "c"); got.State != fleetSkipped || !strings.Contains(got.Error, "no root password") {
		t.Fatalf("node c = %+v, want skipped without a password", got)
	}
}

func TestRebootFleetNodesTreatsADeadSocketAsUnconfirmed(t *testing.T) {
	peer := &fakeFleetPeer{password: "good", action: func(w http.ResponseWriter, r *http.Request) {
		// Hang up the connection without an answer, which is what a router
		// that reboots mid-request looks like.
		hj, ok := w.(http.Hijacker)
		if !ok {
			t.Fatal("no hijacker")
		}
		conn, _, err := hj.Hijack()
		if err != nil {
			t.Fatal(err)
		}
		_ = conn.Close()
	}}
	seedFleet(t, []FleetNode{{ID: "a", Name: "rt1", Address: peer.server(t).URL, Password: "good"}})

	rows, err := RebootFleetNodes(nil, true)
	if err != nil {
		t.Fatalf("RebootFleetNodes: %v", err)
	}
	if rows[0].State != fleetUnconfirmed {
		t.Fatalf("state = %q, want unconfirmed: %+v", rows[0].State, rows[0])
	}
}

func TestApplyFleetSQMReportsRollbackWithTheNodeReason(t *testing.T) {
	applied := (&fakeFleetPeer{password: "good"}).server(t)
	rolled := &fakeFleetPeer{password: "good", action: func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"status":"rolled_back","rolled_back":true,"error":"sqm reload failed"}`))
	}}
	missing := &fakeFleetPeer{password: "good", action: func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":"sqm-scripts is not installed"}`))
	}}
	seedFleet(t, []FleetNode{
		{ID: "a", Name: "rt1", Address: applied.URL, Password: "good"},
		{ID: "b", Name: "rt2", Address: rolled.server(t).URL, Password: "good"},
		{ID: "c", Name: "rt3", Address: missing.server(t).URL, Password: "good"},
	})

	rows, err := ApplyFleetSQM(nil, true, SQMConfig{Enabled: true, Download: "90000", Upload: "30000"})
	if err != nil {
		t.Fatalf("ApplyFleetSQM: %v", err)
	}
	if got := rowByID(rows, "a"); got.State != fleetApplied {
		t.Fatalf("node a = %+v", got)
	}
	if got := rowByID(rows, "b"); got.State != fleetRolledBack || got.Error != "sqm reload failed" {
		t.Fatalf("node b = %+v, want rolled back with its reason", got)
	}
	if got := rowByID(rows, "c"); got.State != fleetFailed || !strings.Contains(got.Error, "not installed") {
		t.Fatalf("node c = %+v, want failed with the node reason", got)
	}
}

func TestFleetActionsRejectUnknownIDs(t *testing.T) {
	peer := (&fakeFleetPeer{password: "good"}).server(t)
	seedFleet(t, []FleetNode{{ID: "a", Name: "rt1", Address: peer.URL, Password: "good"}})

	if _, err := RebootFleetNodes([]string{"nope"}, false); err == nil {
		t.Fatal("unknown ids should be an error, not an empty success")
	}
}
