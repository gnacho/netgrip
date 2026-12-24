package modules

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/gnacho/netgrip/internal/auth"
)

func tempFleetConfig(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "fleet.json")
	t.Cleanup(SetFleetConfigPathForTest(path))
	return path
}

func TestApplyFleetRosterStoresReadOnlyMembers(t *testing.T) {
	path := tempFleetConfig(t)
	_, err := ApplyFleetRoster(FleetRoster{
		ManagedBy: "gw",
		Nodes: []FleetRosterNode{
			{ID: "gw", Name: "Gateway", Address: "192.168.1.1:443", FleetToken: "ngt_gw", Gateway: true},
			{ID: "ap1", Name: "AP 1", Address: "192.168.1.2:8090", FleetToken: "ngt_ap1"},
		},
	})
	if err != nil {
		t.Fatalf("ApplyFleetRoster: %v", err)
	}
	cfg, err := LoadFleetConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ManagedBy != "gw" || len(cfg.Nodes) != 2 {
		t.Fatalf("config = %+v", cfg)
	}
	for _, n := range cfg.Nodes {
		if n.Password != "" {
			t.Fatalf("roster node %s stored a password", n.ID)
		}
		if n.FleetToken == "" {
			t.Fatalf("roster node %s lost its fleet token", n.ID)
		}
	}
	if cfg.Nodes[0].FleetToken != "ngt_gw" || cfg.Nodes[1].FleetToken != "ngt_ap1" {
		t.Fatalf("tokens not kept: %+v", cfg.Nodes)
	}
	// The file itself must not carry passwords either.
	raw, _ := os.ReadFile(path)
	if strings.Contains(string(raw), `"password"`) {
		t.Fatalf("roster file has a password field:\n%s", raw)
	}
	if _, err := ApplyFleetRoster(FleetRoster{Nodes: []FleetRosterNode{{ID: "a", Address: "b"}}}); err == nil {
		t.Fatal("a roster without managed_by must be refused")
	}
}

func TestFleetWritesAllowedOnlyOnGateway(t *testing.T) {
	tempFleetConfig(t)
	SetFleetGatewayForTest(t, func() bool { return true })
	if !FleetWritesAllowed() {
		t.Fatal("gateway with no managed_by must be allowed to manage")
	}
	SetFleetGatewayForTest(t, func() bool { return false })
	if FleetWritesAllowed() {
		t.Fatal("non-router must not manage the fleet")
	}
	// Even a router that received a roster from another gateway is managed.
	SetFleetGatewayForTest(t, func() bool { return true })
	if err := SaveFleetConfig(FleetConfig{ManagedBy: "other-gw"}); err != nil {
		t.Fatal(err)
	}
	if FleetWritesAllowed() {
		t.Fatal("a managed node must not manage the fleet")
	}
}

// A member reads a peer with its viewer token (no root password stored).
func TestCheckNodeUpdateReadsWithFleetToken(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer ngt_viewer" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/api/me":
			w.WriteHeader(http.StatusNoContent)
		case "/api/selfupdate":
			_ = json.NewEncoder(w).Encode(SelfUpdateCheck{Current: "1.0.0", Latest: "1.1.0", Available: true})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	status := checkNodeUpdate(FleetNode{ID: "ap1", Name: "AP 1", Address: srv.URL, FleetToken: "ngt_viewer"})
	if !status.Reachable || status.CurrentVersion != "1.0.0" || !status.UpdateAvailable {
		t.Fatalf("token read failed: %+v", status)
	}
	// A wrong token is rejected, not treated as reachable.
	bad := checkNodeUpdate(FleetNode{ID: "ap1", Name: "AP 1", Address: srv.URL, FleetToken: "ngt_wrong"})
	if bad.Reachable {
		t.Fatalf("wrong token reported reachable: %+v", bad)
	}
	// No credential at all is an honest error, not a silent read.
	none := checkNodeUpdate(FleetNode{ID: "ap1", Name: "AP 1", Address: srv.URL})
	if none.Reachable || !strings.Contains(none.Error, "no fleet credential") {
		t.Fatalf("missing credential: %+v", none)
	}
}

// fakeMember is a minimal NetGrip peer: login, token mint and roster push.
type fakeMember struct {
	mu      sync.Mutex
	token   string
	rosters []FleetRoster
	minted  int
	server  *httptest.Server
}

func newFakeMember(t *testing.T, token string) *fakeMember {
	t.Helper()
	f := &fakeMember{token: token}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/login", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/api/fleet/read-token", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.minted++
		tok := f.token
		f.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]string{"token": tok})
	})
	mux.HandleFunc("/api/fleet/roster", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var roster FleetRoster
		if err := json.Unmarshal(body, &roster); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		f.mu.Lock()
		f.rosters = append(f.rosters, roster)
		f.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "synced"})
	})
	mux.HandleFunc("/api/me", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	f.server = httptest.NewServer(mux)
	t.Cleanup(f.server.Close)
	return f
}

func TestSyncFleetRosterMintsTokensAndPushesMembership(t *testing.T) {
	dir := t.TempDir()
	t.Cleanup(SetFleetConfigPathForTest(filepath.Join(dir, "fleet.json")))
	t.Cleanup(auth.SetTokensPathForTest(filepath.Join(dir, "tokens.json")))
	SetFleetRosterSeamsForTest(t,
		func() (string, string) { return "gw", "Gateway" },
		func() string { return "192.168.1.1:443" },
		func(address, token string) bool { return false }, // force minting
	)

	ap1 := newFakeMember(t, "ngt_ap1")
	ap2 := newFakeMember(t, "ngt_ap2")
	if err := SaveFleetConfig(FleetConfig{Nodes: []FleetNode{
		{ID: "ap1", Name: "AP 1", Address: ap1.server.URL, Password: "pw1"},
		{ID: "ap2", Name: "AP 2", Address: ap2.server.URL, Password: "pw2"},
	}}); err != nil {
		t.Fatal(err)
	}

	if err := SyncFleetRoster(); err != nil {
		t.Fatalf("SyncFleetRoster: %v", err)
	}

	// Each member got one roster containing the gateway and the OTHER member,
	// never itself, and with the tokens but no passwords.
	for _, tc := range []struct {
		name, self, other string
		member            *fakeMember
	}{
		{"AP 1", "ap1", "ap2", ap1},
		{"AP 2", "ap2", "ap1", ap2},
	} {
		if len(tc.member.rosters) != 1 {
			t.Fatalf("%s received %d rosters, want 1", tc.name, len(tc.member.rosters))
		}
		r := tc.member.rosters[0]
		if r.ManagedBy != "gw" {
			t.Fatalf("%s roster managed_by = %q", tc.name, r.ManagedBy)
		}
		if len(r.Nodes) != 2 {
			t.Fatalf("%s roster nodes = %+v, want gateway + %s", tc.name, r.Nodes, tc.other)
		}
		ids := map[string]FleetRosterNode{}
		for _, n := range r.Nodes {
			ids[n.ID] = n
		}
		if _, ok := ids[tc.self]; ok {
			t.Fatalf("%s roster contains itself", tc.name)
		}
		if _, ok := ids[tc.other]; !ok {
			t.Fatalf("%s roster lacks %s: %+v", tc.name, tc.other, r.Nodes)
		}
		gw, ok := ids["gw"]
		if !ok || !gw.Gateway || gw.FleetToken == "" || gw.Address != "192.168.1.1:443" {
			t.Fatalf("%s roster gateway entry wrong: %+v", tc.name, gw)
		}
	}
	if ap1.minted != 1 || ap2.minted != 1 {
		t.Fatalf("mint calls ap1=%d ap2=%d, want 1 each", ap1.minted, ap2.minted)
	}
	cfg, err := LoadFleetConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Nodes[0].FleetToken != "ngt_ap1" || cfg.Nodes[1].FleetToken != "ngt_ap2" {
		t.Fatalf("gateway did not store minted tokens: %+v", cfg.Nodes)
	}
	if cfg.SelfToken == "" {
		t.Fatal("gateway did not mint its own read token")
	}
	if _, ok := auth.LookupToken(cfg.SelfToken); !ok {
		t.Fatal("gateway self token is not a valid token")
	}
}
