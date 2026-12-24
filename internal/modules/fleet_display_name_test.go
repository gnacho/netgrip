package modules

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

// peerWithBoard is a fleet peer answering the token check, the update check
// and a board whose display name the test controls. board nil answers 404,
// as a peer that cannot read its board would.
func peerWithBoard(t *testing.T, board *map[string]any) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/me":
			w.WriteHeader(http.StatusNoContent)
		case "/api/selfupdate":
			_ = json.NewEncoder(w).Encode(SelfUpdateCheck{Current: "1.0.0", Latest: "1.0.0"})
		case "/api/board":
			if *board == nil {
				http.NotFound(w, r)
				return
			}
			_ = json.NewEncoder(w).Encode(*board)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func resetFleetDisplayNames(t *testing.T) {
	t.Helper()
	fleetDisplayMu.Lock()
	fleetDisplayNames = map[string]string{}
	fleetDisplayMu.Unlock()
	t.Cleanup(func() {
		fleetDisplayMu.Lock()
		fleetDisplayNames = map[string]string{}
		fleetDisplayMu.Unlock()
	})
}

func TestFleetPrefersPeerCustomDisplayName(t *testing.T) {
	resetFleetDisplayNames(t)
	t.Cleanup(SetFleetConfigPathForTest(filepath.Join(t.TempDir(), "fleet.json")))
	board := map[string]any{"hostname": "rt2", "display_name": "Salón", "display_name_custom": true}
	srv := peerWithBoard(t, &board)
	node := FleetNode{ID: "rt2", Name: "rt2", Address: srv.URL, FleetToken: "ngt_x"}
	if err := SaveFleetConfig(FleetConfig{Nodes: []FleetNode{node}}); err != nil {
		t.Fatal(err)
	}

	if got := checkNodeUpdate(node).Name; got != "Salón" {
		t.Fatalf("check name = %q, want the peer's label", got)
	}
	list, err := ListFleet()
	if err != nil || len(list) != 1 || list[0].Name != "Salón" {
		t.Fatalf("GET /api/fleet nodes = %+v, %v", list, err)
	}

	// An unreadable board keeps what was learned.
	board = nil
	if got := checkNodeUpdate(node).Name; got != "Salón" {
		t.Fatalf("board read failed: name = %q, want the last known label", got)
	}

	// The peer reset its label: the stored name comes back.
	board = map[string]any{"hostname": "rt2", "display_name": "rt2", "display_name_custom": false}
	if got := checkNodeUpdate(node).Name; got != "rt2" {
		t.Fatalf("after reset name = %q, want the stored name", got)
	}
}

// A peer without a label, or one too old to send the field, does not replace
// the name typed when it joined the fleet with its bare hostname.
func TestFleetKeepsStoredNameWithoutPeerLabel(t *testing.T) {
	resetFleetDisplayNames(t)
	for _, board := range []map[string]any{
		{"hostname": "rt3", "display_name": "rt3", "display_name_custom": false},
		{"hostname": "rt3"},
	} {
		srv := peerWithBoard(t, &board)
		node := FleetNode{ID: "rt3", Name: "Oficina", Address: srv.URL, FleetToken: "ngt_x"}
		if got := checkNodeUpdate(node).Name; got != "Oficina" {
			t.Errorf("board %v: name = %q, want the stored name", board, got)
		}
	}
}
