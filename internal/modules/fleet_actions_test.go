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

// fakeFleetPeer answers the calls fleet actions make: login, the action
// endpoint, and the confirm/undo surface a fleet transaction uses. It lets
// each test decide the answer per node.
type fakeFleetPeer struct {
	password string
	// action answers the requested action. nil means 200 with {"status":"applied"}.
	action func(w http.ResponseWriter, r *http.Request)
	// dumbAP makes GET /api/sqm report no WAN interface.
	dumbAP bool
	// confirmID and changeID identify the armed apply; defaults apply if empty.
	confirmID string
	changeID  string
	// confirmAnswer can refuse a keep (e.g. to test compensation).
	confirmAnswer func(w http.ResponseWriter, id string)
	kept          []string
	rolledBack    []string
	undone        []string
}

func (f *fakeFleetPeer) server(t *testing.T) *httptest.Server {
	t.Helper()
	if f.confirmID == "" {
		f.confirmID = "cq"
	}
	if f.changeID == "" {
		f.changeID = "chq"
	}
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
		if r.Method == http.MethodGet {
			_ = json.NewEncoder(w).Encode(map[string]any{"has_wan": !f.dumbAP, "installed": true})
			return
		}
		if f.action != nil {
			f.action(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status": "applied", "rolled_back": false,
			"confirm": map[string]any{"id": f.confirmID, "expires": 1},
			"change":  f.changeID,
		})
	})
	mux.HandleFunc("/api/config/confirm", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			ID string `json:"id"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if f.confirmAnswer != nil {
			f.confirmAnswer(w, body.ID)
			return
		}
		f.kept = append(f.kept, body.ID)
		_, _ = w.Write([]byte(`{"status":"kept"}`))
	})
	mux.HandleFunc("/api/config/confirm/rollback", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			ID string `json:"id"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.rolledBack = append(f.rolledBack, body.ID)
		_, _ = w.Write([]byte(`{"status":"reverted"}`))
	})
	mux.HandleFunc("/api/changes/undo", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			ID string `json:"id"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.undone = append(f.undone, body.ID)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status":  "applied",
			"confirm": map[string]any{"id": "undo-" + body.ID, "expires": 1},
		})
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
	a := &fakeFleetPeer{password: "good", confirmID: "ca", changeID: "cha"}
	applied := a.server(t)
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
	// b fails, so a must be reverted instead of kept, and c is never touched.
	if got := rowByID(rows, "a"); got.State != fleetRolledBack || !strings.Contains(got.Error, "reverted because rt2 failed") {
		t.Fatalf("node a = %+v, want reverted after b failed", got)
	}
	if len(a.rolledBack) != 1 || a.rolledBack[0] != "ca" || len(a.kept) != 0 {
		t.Fatalf("node a confirm calls: rolledback=%v kept=%v", a.rolledBack, a.kept)
	}
	if got := rowByID(rows, "b"); got.State != fleetRolledBack || got.Error != "sqm reload failed" {
		t.Fatalf("node b = %+v, want rolled back with its reason", got)
	}
	if got := rowByID(rows, "c"); got.State != fleetSkipped || !strings.Contains(got.Error, "not applied") {
		t.Fatalf("node c = %+v, want skipped before any write", got)
	}
}

func TestApplyFleetSQMPreflightRefusesAnUnreachableOrDumbAPBeforeWriting(t *testing.T) {
	a := &fakeFleetPeer{password: "good", confirmID: "ca"}
	applied := a.server(t)
	dumb := &fakeFleetPeer{password: "good", dumbAP: true}
	seedFleet(t, []FleetNode{
		{ID: "a", Name: "rt1", Address: applied.URL, Password: "good"},
		{ID: "b", Name: "ap1", Address: dumb.server(t).URL, Password: "good"},
	})

	rows, err := ApplyFleetSQM(nil, true, SQMConfig{Enabled: true, Download: "90000", Upload: "30000"})
	if err != nil {
		t.Fatalf("ApplyFleetSQM: %v", err)
	}
	if got := rowByID(rows, "b"); got.State != fleetFailed || !strings.Contains(got.Error, "no WAN interface") {
		t.Fatalf("node b = %+v, want the dumb AP preflight error", got)
	}
	if got := rowByID(rows, "a"); got.State != fleetSkipped || !strings.Contains(got.Error, "preflight failed on ap1") {
		t.Fatalf("node a = %+v, want skipped before any write", got)
	}
	if len(a.kept) != 0 || len(a.rolledBack) != 0 {
		t.Fatalf("preflight failure wrote to node a: kept=%v rolledback=%v", a.kept, a.rolledBack)
	}
}

func TestFleetSQMRequestMarshalsConfigAndConfirm(t *testing.T) {
	raw, err := json.Marshal(fleetSQMRequest{
		SQMConfig: SQMConfig{Enabled: true, Download: "90000", Upload: "30000"},
		Confirm:   true,
	})
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatal(err)
	}
	if body["confirm"] != true || body["enabled"] != true || body["download"] != "90000" {
		t.Fatalf("payload = %s, want the SQM config plus confirm true", raw)
	}
}

func TestApplyFleetSQMUndoesKeptNodesWhenALaterKeepFails(t *testing.T) {
	a := &fakeFleetPeer{password: "good", confirmID: "ca", changeID: "cha"}
	appliedA := a.server(t)
	b := &fakeFleetPeer{password: "good", confirmID: "cb", changeID: "chb"}
	b.confirmAnswer = func(w http.ResponseWriter, id string) {
		if id == "cb" {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error":"keep failed"}`))
			return
		}
		b.kept = append(b.kept, id)
		_, _ = w.Write([]byte(`{"status":"kept"}`))
	}
	appliedB := b.server(t)
	seedFleet(t, []FleetNode{
		{ID: "a", Name: "rt1", Address: appliedA.URL, Password: "good"},
		{ID: "b", Name: "rt2", Address: appliedB.URL, Password: "good"},
	})

	rows, err := ApplyFleetSQM(nil, true, SQMConfig{Enabled: true, Download: "90000", Upload: "30000"})
	if err != nil {
		t.Fatalf("ApplyFleetSQM: %v", err)
	}
	if got := rowByID(rows, "b"); got.State != fleetRolledBack || !strings.Contains(got.Error, "keeping failed") {
		t.Fatalf("node b = %+v, want reverted after its keep failed", got)
	}
	if got := rowByID(rows, "a"); got.State != fleetRolledBack || !strings.Contains(got.Error, "keeping failed on rt2") {
		t.Fatalf("node a = %+v, want undone after rt2 keep failed", got)
	}
	if len(a.undone) != 1 || a.undone[0] != "cha" {
		t.Fatalf("node a undone = %v, want its kept change undone", a.undone)
	}
	if len(a.kept) != 2 || a.kept[0] != "ca" || a.kept[1] != "undo-cha" {
		t.Fatalf("node a kept = %v, want original keep and the undo keep", a.kept)
	}
	if len(b.rolledBack) != 1 || b.rolledBack[0] != "cb" {
		t.Fatalf("node b rolledback = %v, want its armed window reverted", b.rolledBack)
	}
}

func TestFleetActionsRejectUnknownIDs(t *testing.T) {
	peer := (&fakeFleetPeer{password: "good"}).server(t)
	seedFleet(t, []FleetNode{{ID: "a", Name: "rt1", Address: peer.URL, Password: "good"}})

	if _, err := RebootFleetNodes([]string{"nope"}, false); err == nil {
		t.Fatal("unknown ids should be an error, not an empty success")
	}
}
