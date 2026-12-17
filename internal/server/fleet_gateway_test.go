package server

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"

	"github.com/gnacho/netgrip/internal/auth"
	"github.com/gnacho/netgrip/internal/modules"
)

func TestFleetWritesAreRefusedOutsideTheGateway(t *testing.T) {
	t.Cleanup(modules.SetFleetConfigPathForTest(filepath.Join(t.TempDir(), "fleet.json")))
	modules.SetFleetGatewayForTest(t, func() bool { return false })
	s := New("http://127.0.0.1/ubus", "test", false, "", 8090)

	for _, tc := range []struct {
		method, target, body string
	}{
		{http.MethodPost, "/api/fleet", `{"id":"ap1","name":"AP 1","address":"192.168.1.2","password":"pw"}`},
		{http.MethodDelete, "/api/fleet", `{"id":"ap1"}`},
		{http.MethodPost, "/api/fleet/update", `{"id":"ap1"}`},
		{http.MethodPost, "/api/fleet/reboot", `{"ids":["ap1"]}`},
		{http.MethodPost, "/api/fleet/pair", `{"ids":["ap1"],"name":"phone"}`},
	} {
		rec := authedRequest(t, s, tc.method, tc.target, tc.body)
		if rec.Code != http.StatusForbidden {
			t.Errorf("%s %s: status %d, want 403", tc.method, tc.target, rec.Code)
		}
	}

	// GET /api/fleet says the fleet is read-only here.
	rec := authedRequest(t, s, http.MethodGet, "/api/fleet", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/fleet: %d", rec.Code)
	}
	var payload struct {
		Nodes     []modules.FleetNodeStatus `json:"nodes"`
		CanManage bool                      `json:"can_manage"`
		ManagedBy string                    `json:"managed_by"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.CanManage {
		t.Errorf("can_manage = true on a non-gateway")
	}
}

func TestFleetRosterHandlerStoresSyncedMembership(t *testing.T) {
	path := filepath.Join(t.TempDir(), "fleet.json")
	t.Cleanup(modules.SetFleetConfigPathForTest(path))
	s := New("http://127.0.0.1/ubus", "test", false, "", 8090)

	body := `{"managed_by":"gw","nodes":[{"id":"gw","name":"Gateway","address":"192.168.1.1:443","fleet_token":"ngt_gw","gateway":true}]}`
	rec := authedRequest(t, s, http.MethodPost, "/api/fleet/roster", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/fleet/roster: %d %s", rec.Code, rec.Body.String())
	}
	cfg, err := modules.LoadFleetConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ManagedBy != "gw" || len(cfg.Nodes) != 1 || cfg.Nodes[0].FleetToken != "ngt_gw" {
		t.Fatalf("roster not stored: %+v", cfg)
	}
	bad := authedRequest(t, s, http.MethodPost, "/api/fleet/roster", `{"nodes":[]}`)
	if bad.Code != http.StatusBadRequest {
		t.Fatalf("roster without managed_by: %d, want 400", bad.Code)
	}
}

func TestFleetReadTokenHandlerMintsViewerToken(t *testing.T) {
	t.Cleanup(auth.SetTokensPathForTest(filepath.Join(t.TempDir(), "tokens.json")))
	s := New("http://127.0.0.1/ubus", "test", false, "", 8090)

	rec := authedRequest(t, s, http.MethodPost, "/api/fleet/read-token", `{}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/fleet/read-token: %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || out.Token == "" {
		t.Fatalf("token missing: %s", rec.Body.String())
	}
	tok, ok := auth.LookupToken(out.Token)
	if !ok || tok.Role != auth.RoleViewer || tok.Name != "fleet-read" {
		t.Fatalf("minted token = %+v, %v; want viewer fleet-read", tok, ok)
	}
}
