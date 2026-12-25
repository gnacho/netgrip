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
		{http.MethodPost, "/api/fleet/takeover", `{"code":"x","confirm":"y"}`},
		{http.MethodPost, "/api/fleet/leave", `{}`},
		{http.MethodPost, "/api/fleet/address", `{"id":"ap1","address":"x","password":"pw"}`},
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

// memberOfDeadGateway is a node whose manager (gw) no longer answers.
func memberOfDeadGateway(t *testing.T, answers *bool) *Server {
	t.Helper()
	s := newTokenServer(t)
	t.Cleanup(modules.SetFleetConfigPathForTest(filepath.Join(t.TempDir(), "fleet.json")))
	modules.SetFleetGatewayForTest(t, func() bool { return false })
	modules.SetFleetClaimClockForTest(t, time.Now)
	modules.SetFleetManagerProbeForTest(t, func(string) bool { return *answers })
	if err := modules.SaveFleetConfig(modules.FleetConfig{ManagedBy: "gw", Nodes: []modules.FleetNode{
		{ID: "gw", Name: "Gateway", Address: "192.0.2.1:8090", FleetToken: "ngt_gw"},
		{ID: "ap2", Name: "AP 2", Address: "192.0.2.12:8090", FleetToken: "ngt_ap2"},
	}}); err != nil {
		t.Fatal(err)
	}
	return s
}

func claimCode(t *testing.T, s *Server) string {
	t.Helper()
	rec := doAs(t, s, http.MethodPost, "/api/fleet/claim", `{}`, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("claim = %d: %s", rec.Code, rec.Body.String())
	}
	var claim modules.FleetClaim
	_ = json.Unmarshal(rec.Body.Bytes(), &claim)
	return claim.Code
}

func TestTakeoverOverHTTP(t *testing.T) {
	answers := true
	s := memberOfDeadGateway(t, &answers)
	viewer := pairViewer(t, s)
	code := claimCode(t, s)

	if rec := doAs(t, s, http.MethodPost, "/api/fleet/takeover", `{"code":"`+code+`","confirm":"Gateway"}`, viewer); rec.Code != http.StatusForbidden {
		t.Fatalf("viewer takeover = %d, want 403", rec.Code)
	}
	if rec := doAs(t, s, http.MethodPost, "/api/fleet/takeover", `{"code":"`+code+`","confirm":"Gateway"}`, ""); rec.Code != http.StatusConflict ||
		!strings.Contains(rec.Body.String(), "hand the fleet over") {
		t.Fatalf("takeover with the manager up = %d %s, want 409 use handover", rec.Code, rec.Body.String())
	}
	answers = false
	if rec := doAs(t, s, http.MethodPost, "/api/fleet/takeover", `{"code":"`+code+`","confirm":"AP 2"}`, ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("takeover with the wrong name = %d, want 400", rec.Code)
	}
	rec := doAs(t, s, http.MethodPost, "/api/fleet/takeover", `{"code":"`+code+`","confirm":"gateway"}`, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("takeover = %d: %s", rec.Code, rec.Body.String())
	}
	var res modules.FleetTakeoverResult
	_ = json.Unmarshal(rec.Body.Bytes(), &res)
	if res.Status != "manager" || res.Previous.ID != "gw" || res.PendingMembers != 2 {
		t.Fatalf("takeover result = %+v", res)
	}
	got := getFleet(t, s)
	if !got.CanManage {
		t.Fatalf("after takeover: %+v", got)
	}
	for _, n := range got.Nodes {
		if !n.NeedsPassword {
			t.Fatalf("%s should need its password", n.ID)
		}
	}
	// Taking a member over checks its password before storing it.
	if rec := doAs(t, s, http.MethodPost, "/api/fleet/address", `{"id":"nope","address":"x","password":"pw"}`, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("authorize unknown node = %d, want 404", rec.Code)
	}
}

func TestRosterFromAnotherManagerAnswersWhoManages(t *testing.T) {
	answers := false
	s := memberOfDeadGateway(t, &answers)
	rec := doAs(t, s, http.MethodPost, "/api/fleet/roster",
		`{"managed_by":"old","nodes":[{"id":"old","address":"192.0.2.99:8090","gateway":true}]}`, "")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("stale roster = %d, want 403", rec.Code)
	}
	var body struct {
		Error       string `json:"error"`
		ManagedBy   string `json:"managed_by"`
		ManagerName string `json:"manager_name"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	if body.ManagedBy != "gw" || body.ManagerName != "Gateway" || body.Error != "managed by Gateway" {
		t.Fatalf("refusal = %+v", body)
	}
	// With takeover, the owner session is the consent.
	rec = doAs(t, s, http.MethodPost, "/api/fleet/roster",
		`{"managed_by":"new","takeover":true,"nodes":[{"id":"new","address":"192.0.2.5:8090","gateway":true}]}`, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("takeover roster = %d: %s", rec.Code, rec.Body.String())
	}
	if got := getFleet(t, s); got.ManagedBy != "new" {
		t.Fatalf("managed_by = %q", got.ManagedBy)
	}
}

func TestLeaveOverHTTP(t *testing.T) {
	answers := false
	s := memberOfDeadGateway(t, &answers)
	viewer := pairViewer(t, s)
	if rec := doAs(t, s, http.MethodPost, "/api/fleet/leave", `{}`, viewer); rec.Code != http.StatusForbidden {
		t.Fatalf("viewer leave = %d, want 403", rec.Code)
	}
	rec := doAs(t, s, http.MethodPost, "/api/fleet/leave", `{}`, "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"detached"`) {
		t.Fatalf("leave = %d %s", rec.Code, rec.Body.String())
	}
	if got := getFleet(t, s); got.Manager != nil || len(got.Nodes) != 0 {
		t.Fatalf("after leave: %+v", got)
	}
	if err := modules.SaveFleetConfig(modules.FleetConfig{Manager: true, Nodes: []modules.FleetNode{{ID: "a", Address: "b", Password: "pw"}}}); err != nil {
		t.Fatal(err)
	}
	if rec := doAs(t, s, http.MethodPost, "/api/fleet/leave", `{}`, ""); rec.Code != http.StatusConflict {
		t.Fatalf("leave on an active manager = %d, want 409", rec.Code)
	}
}

// Clients act on the problem code, the text stays for people (#1498).
func TestFleetRefusalsCarryAProblemCode(t *testing.T) {
	refused := func(s *Server, path, body string, status int, problem string) {
		t.Helper()
		rec := doAs(t, s, http.MethodPost, "/api/fleet/"+path, body, "")
		var got struct{ Error, Problem string }
		_ = json.Unmarshal(rec.Body.Bytes(), &got)
		if rec.Code != status || got.Problem != problem || got.Error == "" {
			t.Errorf("%s = %d %s, want %d %s", path, rec.Code, rec.Body.String(), status, problem)
		}
	}
	save := func(cfg modules.FleetConfig) {
		t.Helper()
		if err := modules.SaveFleetConfig(cfg); err != nil {
			t.Fatal(err)
		}
	}
	answers := true
	s := memberOfDeadGateway(t, &answers)
	code := claimCode(t, s)
	refused(s, "takeover", `{"code":"WRONG","confirm":"Gateway"}`, http.StatusForbidden, "code_rejected")
	refused(s, "takeover", `{"code":"`+code+`","confirm":"AP 2"}`, http.StatusBadRequest, "confirm_mismatch")
	refused(s, "takeover", `{"code":"`+code+`","confirm":"Gateway"}`, http.StatusConflict, "manager_reachable")
	refused(s, "claim/confirm", `{"code":"`+code+`"}`, http.StatusConflict, "needs_handover")

	save(modules.FleetConfig{})
	refused(s, "takeover", `{"code":"`+claimCode(t, s)+`","confirm":"Gateway"}`, http.StatusConflict, "no_manager")

	nodes := []modules.FleetNode{{ID: "a", Address: "b", Password: "pw"}}
	save(modules.FleetConfig{Manager: true, Nodes: nodes})
	refused(s, "claim", `{}`, http.StatusConflict, "already_manager")
	refused(s, "leave", `{}`, http.StatusConflict, "active_manager")

	save(modules.FleetConfig{SupersededBy: "a", Nodes: nodes})
	refused(s, "claim", `{}`, http.StatusConflict, "superseded")
}
