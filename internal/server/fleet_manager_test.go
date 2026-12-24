package server

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gnacho/netgrip/internal/modules"
)

// fakePairPeer is a fleet member that records the role each pair asks for.
type fakePairPeer struct {
	mu     sync.Mutex
	roles  []string
	server *httptest.Server
}

func newFakePairPeer(t *testing.T) *fakePairPeer {
	t.Helper()
	f := &fakePairPeer{}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/login", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/api/pair", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req struct {
			Role string `json:"role"`
		}
		_ = json.Unmarshal(body, &req)
		f.mu.Lock()
		f.roles = append(f.roles, req.Role)
		f.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]string{"url": "http://peer", "link": "netgrip://pair?t=x"})
	})
	f.server = httptest.NewServer(mux)
	t.Cleanup(f.server.Close)
	return f
}

func managerWithPeer(t *testing.T) (*Server, *fakePairPeer) {
	t.Helper()
	s := newTokenServer(t)
	t.Cleanup(modules.SetFleetConfigPathForTest(filepath.Join(t.TempDir(), "fleet.json")))
	modules.SetFleetGatewayForTest(t, func() bool { return false })
	peer := newFakePairPeer(t)
	if err := modules.SaveFleetConfig(modules.FleetConfig{Manager: true, Nodes: []modules.FleetNode{
		{ID: "ap1", Name: "AP 1", Address: peer.server.URL, Password: "pw"},
	}}); err != nil {
		t.Fatal(err)
	}
	return s, peer
}

func TestViewerTokenOnTheManagerPairsViewerTokensOnly(t *testing.T) {
	s, peer := managerWithPeer(t)
	viewer := pairViewer(t, s)

	for _, body := range []string{`{"name":"phone"}`, `{"name":"phone","role":"viewer"}`} {
		rec := doAs(t, s, http.MethodPost, "/api/fleet/pair", body, viewer)
		if rec.Code != http.StatusOK {
			t.Fatalf("viewer pair %s = %d: %s", body, rec.Code, rec.Body.String())
		}
	}
	rec := doAs(t, s, http.MethodPost, "/api/fleet/pair", `{"name":"phone","role":"owner"}`, viewer)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("viewer asking for owner tokens = %d, want 403", rec.Code)
	}
	// The owner keeps its default: owner tokens.
	if rec := doAs(t, s, http.MethodPost, "/api/fleet/pair", `{"name":"phone"}`, ""); rec.Code != http.StatusOK {
		t.Fatalf("owner pair = %d: %s", rec.Code, rec.Body.String())
	}
	want := []string{"viewer", "viewer", "owner"}
	if strings.Join(peer.roles, ",") != strings.Join(want, ",") {
		t.Fatalf("roles asked of the peer = %v, want %v", peer.roles, want)
	}
}

func TestViewerTokenStaysReadOnlyOnEveryOtherFleetWrite(t *testing.T) {
	s, _ := managerWithPeer(t)
	viewer := pairViewer(t, s)
	for _, w := range []struct{ method, target, body string }{
		{http.MethodPost, "/api/fleet", `{"id":"x","name":"x","address":"x"}`},
		{http.MethodDelete, "/api/fleet", `{"id":"ap1"}`},
		{http.MethodPost, "/api/fleet/reboot", `{"ids":["ap1"]}`},
		{http.MethodPost, "/api/fleet/update", `{"id":"ap1"}`},
		{http.MethodPost, "/api/fleet/claim", `{}`},
		{http.MethodPost, "/api/fleet/claim/confirm", `{"code":"x"}`},
		{http.MethodPost, "/api/fleet/handover", `{"to_address":"x","code":"y"}`},
		{http.MethodPost, "/api/fleet/roster", `{"managed_by":"x","nodes":[]}`},
		{http.MethodPost, "/api/pair", `{"name":"other","role":"viewer"}`},
	} {
		if rec := doAs(t, s, w.method, w.target, w.body, viewer); rec.Code != http.StatusForbidden {
			t.Errorf("viewer %s %s = %d, want 403", w.method, w.target, rec.Code)
		}
	}
}

func TestViewerPairIsRefusedOffTheManager(t *testing.T) {
	s, _ := managerWithPeer(t)
	viewer := pairViewer(t, s)
	if err := modules.SaveFleetConfig(modules.FleetConfig{ManagedBy: "gw"}); err != nil {
		t.Fatal(err)
	}
	if rec := doAs(t, s, http.MethodPost, "/api/fleet/pair", `{"name":"phone","role":"viewer"}`, viewer); rec.Code != http.StatusForbidden {
		t.Fatalf("viewer pair on a member = %d, want 403", rec.Code)
	}
}

type fleetGetPayload struct {
	CanManage bool                     `json:"can_manage"`
	ManagedBy string                   `json:"managed_by"`
	Manager   *modules.FleetManagerRef `json:"manager"`
	Self      modules.FleetManagerRef  `json:"self"`
	Nodes     []modules.FleetNodeStatus
}

func getFleet(t *testing.T, s *Server) fleetGetPayload {
	t.Helper()
	rec := doAs(t, s, http.MethodGet, "/api/fleet", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/fleet = %d", rec.Code)
	}
	var out fleetGetPayload
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(rec.Body.String(), `"manager":`) {
		t.Fatalf("manager field missing: %s", rec.Body.String())
	}
	return out
}

// A node with no manager becomes one with two owner actions: claim, then
// confirm. GET /api/fleet says so before and after.
func TestFreshFleetClaimAndConfirmOverHTTP(t *testing.T) {
	s := newTokenServer(t)
	t.Cleanup(modules.SetFleetConfigPathForTest(filepath.Join(t.TempDir(), "fleet.json")))
	modules.SetFleetGatewayForTest(t, func() bool { return false })
	modules.SetFleetClaimClockForTest(t, time.Now)

	if got := getFleet(t, s); got.Manager != nil || got.CanManage {
		t.Fatalf("before: %+v", got)
	}
	rec := doAs(t, s, http.MethodPost, "/api/fleet/claim", `{"from_address":""}`, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("claim = %d: %s", rec.Code, rec.Body.String())
	}
	var claim modules.FleetClaim
	_ = json.Unmarshal(rec.Body.Bytes(), &claim)
	if claim.Code == "" || claim.ExpiresIn != 600 {
		t.Fatalf("claim = %+v", claim)
	}
	if rec := doAs(t, s, http.MethodPost, "/api/fleet/claim/confirm", `{"code":"WRONG"}`, ""); rec.Code != http.StatusForbidden {
		t.Fatalf("wrong confirm = %d, want 403", rec.Code)
	}
	if rec := doAs(t, s, http.MethodPost, "/api/fleet/claim/confirm", `{"code":"`+claim.Code+`"}`, ""); rec.Code != http.StatusOK {
		t.Fatalf("confirm = %d: %s", rec.Code, rec.Body.String())
	}
	got := getFleet(t, s)
	if !got.CanManage || got.Manager == nil || got.Manager.ID != got.Self.ID {
		t.Fatalf("after: %+v", got)
	}
	if rec := doAs(t, s, http.MethodPost, "/api/fleet/claim", `{}`, ""); rec.Code != http.StatusConflict {
		t.Fatalf("claim on a manager = %d, want 409", rec.Code)
	}
}

func TestFleetClaimCodeGuessingIsThrottled(t *testing.T) {
	s := newTokenServer(t)
	t.Cleanup(modules.SetFleetConfigPathForTest(filepath.Join(t.TempDir(), "fleet.json")))
	modules.SetFleetGatewayForTest(t, func() bool { return false })
	modules.SetFleetClaimClockForTest(t, time.Now)
	sealed := `{"v":1,"nonce":"AAAAAAAAAAAAAAAA","box":"AAAA"}`
	codes := []int{}
	for i := 0; i < 5; i++ {
		codes = append(codes, doAs(t, s, http.MethodPost, "/api/fleet/claim/complete", sealed, "").Code)
	}
	for i, c := range codes[:4] {
		if c != http.StatusForbidden {
			t.Fatalf("attempt %d = %d, want 403 (codes %v)", i+1, c, codes)
		}
	}
	if codes[4] != http.StatusTooManyRequests {
		t.Fatalf("fifth attempt = %d, want 429 (codes %v)", codes[4], codes)
	}
}

func TestHandoverNeedsTheManagerAndTheOwner(t *testing.T) {
	s := newTokenServer(t)
	t.Cleanup(modules.SetFleetConfigPathForTest(filepath.Join(t.TempDir(), "fleet.json")))
	modules.SetFleetGatewayForTest(t, func() bool { return false })
	if rec := doAs(t, s, http.MethodPost, "/api/fleet/handover", `{"to_address":"x","code":"y"}`, ""); rec.Code != http.StatusForbidden {
		t.Fatalf("handover from a non-manager = %d, want 403", rec.Code)
	}
	if err := modules.SaveFleetConfig(modules.FleetConfig{Manager: true}); err != nil {
		t.Fatal(err)
	}
	if rec := doAs(t, s, http.MethodPost, "/api/fleet/handover", `{"code":"y"}`, ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("handover without a target = %d, want 400", rec.Code)
	}
}
