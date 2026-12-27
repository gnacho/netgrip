package modules

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gnacho/netgrip/internal/auth"
)

// realMember is a fleet node in the same process that runs the real roster
// logic on its own fleet.json and identity, behind owner authentication: a
// root password session or an owner token. A viewer token reads but cannot
// push a roster, like requireOwner.
type realMember struct {
	t           *testing.T
	id, name    string
	password    string
	ownerToken  string
	viewerToken string
	path        string
	server      *httptest.Server

	mu      sync.Mutex
	rosters int
	refused int
}

func newRealMember(t *testing.T, dir, id, name, password string) *realMember {
	t.Helper()
	m := &realMember{
		t: t, id: id, name: name, password: password,
		ownerToken: "ngt_owner_" + id, viewerToken: "ngt_viewer_" + id,
		path: filepath.Join(dir, id+".json"),
	}
	role := func(r *http.Request) string {
		if c, err := r.Cookie("s"); err == nil && c.Value == "owner" {
			return "owner"
		}
		switch strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ") {
		case m.ownerToken:
			return "owner"
		case m.viewerToken:
			return "viewer"
		}
		return ""
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/login", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Password string `json:"password"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body.Password != m.password {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		http.SetCookie(w, &http.Cookie{Name: "s", Value: "owner", Path: "/"})
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/api/me", func(w http.ResponseWriter, r *http.Request) {
		if role(r) == "" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/api/fleet/roster", func(w http.ResponseWriter, r *http.Request) {
		if role(r) != "owner" {
			w.WriteHeader(http.StatusForbidden)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "owner only"})
			return
		}
		var roster FleetRoster
		if err := json.NewDecoder(r.Body).Decode(&roster); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		var err error
		m.do(func() { _, err = ApplyFleetRoster(roster) })
		var other *FleetManagedByError
		m.mu.Lock()
		defer m.mu.Unlock()
		switch {
		case errors.As(err, &other):
			m.refused++
			w.WriteHeader(http.StatusForbidden)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error(), "managed_by": other.ID, "manager_name": other.Name})
		case err != nil:
			http.Error(w, err.Error(), http.StatusBadRequest)
		default:
			m.rosters++
			_ = json.NewEncoder(w).Encode(map[string]string{"status": "synced"})
		}
	})
	m.server = httptest.NewServer(mux)
	t.Cleanup(m.server.Close)
	return m
}

func (m *realMember) addr() string { return strings.TrimPrefix(m.server.URL, "http://") }

// do runs fn as this node: its fleet.json and its identity.
func (m *realMember) do(fn func()) {
	restore := SetFleetConfigPathForTest(m.path)
	oldID, oldAddr := fleetOwnIDFn, fleetOwnAddrFn
	fleetOwnIDFn = func() (string, string) { return m.id, m.name }
	fleetOwnAddrFn = m.addr
	defer func() {
		restore()
		fleetOwnIDFn, fleetOwnAddrFn = oldID, oldAddr
	}()
	fn()
}

func (m *realMember) save(cfg FleetConfig) {
	m.t.Helper()
	var err error
	m.do(func() { err = SaveFleetConfig(cfg) })
	if err != nil {
		m.t.Fatal(err)
	}
}

func (m *realMember) config() FleetConfig {
	var cfg FleetConfig
	m.do(func() { cfg, _ = LoadFleetConfig() })
	return cfg
}

func (m *realMember) counts() (rosters, refused int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.rosters, m.refused
}

// takeoverWorld: "old" managed ap1 and ap2 and the node under test ("new",
// the package's own config and identity). The old manager is a real node so
// it can come back and sync; whether it "answers" is the probe seam.
type takeoverWorld struct {
	t             *testing.T
	newPath       string
	old, ap1, ap2 *realMember
	oldAnswers    bool
}

func newTakeoverWorld(t *testing.T) *takeoverWorld {
	t.Helper()
	dir := t.TempDir()
	w := &takeoverWorld{t: t, newPath: filepath.Join(dir, "new.json")}
	t.Cleanup(SetFleetConfigPathForTest(w.newPath))
	t.Cleanup(auth.SetTokensPathForTest(filepath.Join(dir, "tokens.json")))
	SetFleetGatewayForTest(t, func() bool { return false })
	SetFleetClaimClockForTest(t, time.Now)
	SetFleetRosterSeamsForTest(t,
		func() (string, string) { return "new", "New AP" },
		func() string { return "127.0.0.1:2" },
		func(string, string) bool { return true },
	)
	SetFleetManagerProbeForTest(t, func(string) bool { return w.oldAnswers })

	w.old = newRealMember(t, dir, "old", "Old Gateway", "pw-old")
	w.ap1 = newRealMember(t, dir, "ap1", "AP 1", "pw1")
	w.ap2 = newRealMember(t, dir, "ap2", "AP 2", "pw2")

	// The new node is unreachable from the old manager in these tests.
	closed := httptest.NewServer(http.NotFoundHandler())
	closedAddr := strings.TrimPrefix(closed.URL, "http://")
	closed.Close()

	w.old.save(FleetConfig{Manager: true, SelfToken: "ngt_old_read", Nodes: []FleetNode{
		{ID: "new", Name: "New AP", Address: closedAddr, Password: "pw-new", FleetToken: "ngt_r_new"},
		{ID: "ap1", Name: "AP 1", Address: w.ap1.addr(), Password: "pw1", FleetToken: "ngt_r_ap1"},
		{ID: "ap2", Name: "AP 2", Address: w.ap2.addr(), Password: "pw2", FleetToken: "ngt_r_ap2"},
	}})
	member := func(self string) FleetConfig {
		all := []FleetNode{
			{ID: "old", Name: "Old Gateway", Address: w.old.addr(), FleetToken: "ngt_old_read"},
			{ID: "new", Name: "New AP", Address: closedAddr, FleetToken: "ngt_r_new"},
			{ID: "ap1", Name: "AP 1", Address: w.ap1.addr(), FleetToken: "ngt_r_ap1"},
			{ID: "ap2", Name: "AP 2", Address: w.ap2.addr(), FleetToken: "ngt_r_ap2"},
		}
		cfg := FleetConfig{ManagedBy: "old"}
		for _, n := range all {
			if n.ID != self {
				cfg.Nodes = append(cfg.Nodes, n)
			}
		}
		return cfg
	}
	w.ap1.save(member("ap1"))
	w.ap2.save(member("ap2"))
	if err := SaveFleetConfig(member("new")); err != nil {
		t.Fatal(err)
	}
	return w
}

func (w *takeoverWorld) newBytes() string {
	w.t.Helper()
	raw, err := os.ReadFile(w.newPath)
	if err != nil {
		w.t.Fatal(err)
	}
	return string(raw)
}

func (w *takeoverWorld) claim() string {
	w.t.Helper()
	claim, err := CreateFleetClaim("")
	if err != nil {
		w.t.Fatal(err)
	}
	if claim.FromAddress != w.old.addr() {
		w.t.Fatalf("claim from %q, want the roster's manager %q", claim.FromAddress, w.old.addr())
	}
	return claim.Code
}

func (w *takeoverWorld) takeOver() {
	w.t.Helper()
	if _, err := TakeoverFleet(w.claim(), "Old Gateway"); err != nil {
		w.t.Fatalf("takeover: %v", err)
	}
}

func TestTakeoverRefusedWhileTheManagerAnswers(t *testing.T) {
	w := newTakeoverWorld(t)
	w.oldAnswers = true
	before := w.newBytes()
	code := w.claim()
	if _, err := TakeoverFleet(code, "Old Gateway"); !errors.Is(err, ErrFleetManagerReachable) {
		t.Fatalf("takeover with the manager up: %v, want use handover", err)
	}
	if w.newBytes() != before {
		t.Fatal("a refused takeover changed this node")
	}
	// Once it is really gone, the same claim still works.
	w.oldAnswers = false
	if _, err := TakeoverFleet(code, "Old Gateway"); err != nil {
		t.Fatalf("takeover after the manager went away: %v", err)
	}
}

func TestTakeoverWithoutAManagerIsAFreshClaim(t *testing.T) {
	w := newTakeoverWorld(t)
	if err := SaveFleetConfig(FleetConfig{}); err != nil {
		t.Fatal(err)
	}
	claim, _ := CreateFleetClaim("")
	if _, err := TakeoverFleet(claim.Code, "anything"); !errors.Is(err, ErrFleetNoManager) {
		t.Fatalf("takeover with no manager: %v", err)
	}
	_ = w
}

func TestTakeoverNeedsTheManagersNameTyped(t *testing.T) {
	w := newTakeoverWorld(t)
	before := w.newBytes()
	code := w.claim()
	for _, typed := range []string{"", "Gateway", "ap1", "new", "AP 1"} {
		if _, err := TakeoverFleet(code, typed); !errors.Is(err, ErrFleetTakeoverConfirm) {
			t.Fatalf("confirm %q: %v, want refused", typed, err)
		}
	}
	if w.newBytes() != before {
		t.Fatal("a takeover without the typed confirmation changed this node")
	}
	// Name or id, case and spaces ignored.
	res, err := TakeoverFleet(code, "  old gateway ")
	if err != nil {
		t.Fatalf("takeover: %v", err)
	}
	if res.Previous.ID != "old" || res.Manager.ID != "new" || res.PendingMembers != 3 {
		t.Fatalf("result = %+v", res)
	}
	cfg, _ := LoadFleetConfig()
	if !cfg.Manager || cfg.ManagedBy != "" || !FleetWritesAllowed() {
		t.Fatalf("not manager after takeover: %+v", cfg)
	}
	ov, _ := GetFleetOverview()
	for _, n := range ov.Nodes {
		if !n.NeedsPassword {
			t.Fatalf("%s should need its password after a takeover: %+v", n.ID, ov.Nodes)
		}
	}
	// The claim is spent.
	if _, err := TakeoverFleet(code, "old"); !errors.Is(err, ErrFleetClaimInvalid) {
		t.Fatalf("second takeover with the same code: %v", err)
	}
	// Members did not move: each one still follows the old manager.
	if w.ap1.config().ManagedBy != "old" || w.ap2.config().ManagedBy != "old" {
		t.Fatal("a member changed manager without its own owner credentials")
	}
}

func TestMemberFollowsTheNewManagerOnlyWithItsOwnerCredentials(t *testing.T) {
	w := newTakeoverWorld(t)
	w.takeOver()

	err := AuthorizeFleetNode("ap1", "", "not-the-password")
	if FleetErrorProblem(err) != "wrong_password" {
		t.Fatalf("wrong password: %v (problem %q)", err, FleetErrorProblem(err))
	}
	if r, _ := w.ap1.counts(); r != 0 || w.ap1.config().ManagedBy != "old" {
		t.Fatal("a wrong password moved the member")
	}
	cfg, _ := LoadFleetConfig()
	for _, n := range cfg.Nodes {
		if n.ID == "ap1" && n.Password != "" {
			t.Fatal("a wrong password was stored")
		}
	}

	// A viewer token reads but is no owner consent.
	if err := AuthorizeFleetNode("ap1", "", w.ap1.viewerToken); err == nil {
		t.Fatal("a viewer token took the member over")
	}
	if w.ap1.config().ManagedBy != "old" {
		t.Fatal("a viewer token moved the member")
	}
	cfg, _ = LoadFleetConfig()
	for _, n := range cfg.Nodes {
		if n.ID == "ap1" && (n.Password != "" || n.TakeOver) {
			t.Fatalf("a refused viewer token was kept: %+v", n)
		}
	}

	if err := AuthorizeFleetNode("ap1", "", "pw1"); err != nil {
		t.Fatalf("root password: %v", err)
	}
	if got := w.ap1.config(); got.ManagedBy != "new" {
		t.Fatalf("ap1 follows %q, want new", got.ManagedBy)
	}
	// The owner token works as well as the root password.
	if err := AuthorizeFleetNode("ap2", "", w.ap2.ownerToken); err != nil {
		t.Fatalf("owner token: %v", err)
	}
	if w.ap2.config().ManagedBy != "new" {
		t.Fatal("owner token did not move ap2")
	}
	cfg, _ = LoadFleetConfig()
	for _, n := range cfg.Nodes {
		if n.TakeOver {
			t.Fatalf("%s keeps the takeover mark after it was accepted", n.ID)
		}
	}
}

func TestMemberNotTakenOverStaysReadOnly(t *testing.T) {
	w := newTakeoverWorld(t)
	w.takeOver()
	if err := AuthorizeFleetNode("ap1", "", "pw1"); err != nil {
		t.Fatal(err)
	}
	if err := SyncFleetRoster(); err != nil {
		t.Fatal(err)
	}
	if r, f := w.ap2.counts(); r != 0 || f != 0 {
		t.Fatalf("ap2 was pushed without its password: rosters=%d refused=%d", r, f)
	}
	if w.ap2.config().ManagedBy != "old" {
		t.Fatal("ap2 changed manager")
	}
	ov, _ := GetFleetOverview()
	for _, n := range ov.Nodes {
		switch n.ID {
		case "ap1":
			if n.NeedsPassword {
				t.Fatal("ap1 still needs its password")
			}
		case "ap2", "old":
			if !n.NeedsPassword {
				t.Fatalf("%s should still need its password", n.ID)
			}
		}
	}
}

// The old manager comes back believing it manages: members that follow the
// new one refuse its sync, it records the conflict and stops; nothing pushes
// again on its own.
func TestReturningManagerIsRefusedAndStopsWithoutPingPong(t *testing.T) {
	w := newTakeoverWorld(t)
	w.takeOver()
	if err := AuthorizeFleetNode("ap1", "", "pw1"); err != nil {
		t.Fatal(err)
	}
	r1, _ := w.ap1.counts()

	var syncErr error
	w.old.do(func() { syncErr = SyncFleetRoster() })
	if syncErr != nil {
		t.Fatal(syncErr)
	}
	if _, refused := w.ap1.counts(); refused != 1 {
		t.Fatalf("ap1 refusals = %d, want 1", refused)
	}
	if w.ap1.config().ManagedBy != "new" {
		t.Fatal("the returning manager took ap1 back")
	}
	oc := w.old.config()
	if oc.SupersededBy != "new" || !oc.Manager {
		t.Fatalf("old manager did not record the conflict: %+v", oc)
	}
	var allowed bool
	var ov FleetOverview
	w.old.do(func() { allowed = FleetWritesAllowed(); ov, _ = GetFleetOverview() })
	if allowed || ov.CanManage || ov.SupersededBy == nil || ov.SupersededBy.ID != "new" || ov.SupersededBy.Name != "New AP" {
		t.Fatalf("old manager overview = %+v (writes %v)", ov, allowed)
	}

	// No ping-pong: the old manager does not push again, the new one keeps ap1.
	ap2r, _ := w.ap2.counts()
	w.old.do(func() { syncErr = SyncFleetRoster() })
	if _, refused := w.ap1.counts(); refused != 1 {
		t.Fatal("the superseded manager pushed again")
	}
	if r, _ := w.ap2.counts(); r != ap2r {
		t.Fatal("the superseded manager pushed again to ap2")
	}
	if err := SyncFleetRoster(); err != nil {
		t.Fatal(err)
	}
	if r, _ := w.ap1.counts(); r != r1+1 || w.ap1.config().ManagedBy != "new" {
		t.Fatal("the new manager lost ap1")
	}

	// It becomes a member only by its owner's action, keeping no password.
	var left FleetLeaveResult
	var err error
	w.old.do(func() { left, err = LeaveFleet() })
	if err != nil || left.Status != "member" || left.ManagedBy != "new" {
		t.Fatalf("leave = %+v, %v", left, err)
	}
	raw, _ := os.ReadFile(w.old.path)
	if strings.Contains(string(raw), "pw1") || strings.Contains(string(raw), `"password"`) || strings.Contains(string(raw), "superseded") {
		t.Fatalf("old manager after leave:\n%s", raw)
	}
}

// The new manager can take the returning old manager over too, with its
// root password: its owner's consent, so it steps down at once.
func TestReturningManagerTakenOverWithItsPassword(t *testing.T) {
	w := newTakeoverWorld(t)
	w.takeOver()
	if err := AuthorizeFleetNode("old", "", "pw-old"); err != nil {
		t.Fatalf("take the old manager over: %v", err)
	}
	oc := w.old.config()
	if oc.Manager || oc.ManagedBy != "new" {
		t.Fatalf("old manager after takeover: %+v", oc)
	}
	raw, _ := os.ReadFile(w.old.path)
	if strings.Contains(string(raw), `"password"`) {
		t.Fatalf("old manager kept passwords:\n%s", raw)
	}
}

func TestRoutineSyncFromAnotherManagerIsRefusedButARenameIsNot(t *testing.T) {
	tempFleetConfig(t)
	SetFleetGatewayForTest(t, func() bool { return false })
	cur := FleetConfig{ManagedBy: "gw", Nodes: []FleetNode{{ID: "gw", Name: "Gateway", Address: "192.168.1.1:8090"}}}
	if err := SaveFleetConfig(cur); err != nil {
		t.Fatal(err)
	}
	other := FleetRoster{ManagedBy: "intruder", Nodes: []FleetRosterNode{{ID: "intruder", Address: "192.168.1.66:8090", Gateway: true}}}
	_, err := ApplyFleetRoster(other)
	var mb *FleetManagedByError
	if !errors.As(err, &mb) || mb.ID != "gw" || mb.Name != "Gateway" || err.Error() != "managed by Gateway" {
		t.Fatalf("routine sync from another manager: %v", err)
	}
	renamed := FleetRoster{ManagedBy: "gw-renamed", Nodes: []FleetRosterNode{{ID: "gw-renamed", Address: "192.168.1.1:8090", Gateway: true}}}
	if _, err := ApplyFleetRoster(renamed); err != nil {
		t.Fatalf("renamed manager on the same host: %v", err)
	}
	cfg, _ := LoadFleetConfig()
	if cfg.ManagedBy != "gw-renamed" {
		t.Fatalf("managed_by = %q", cfg.ManagedBy)
	}
	// A takeover push from another host is accepted and reported.
	other.Takeover = true
	applied, err := ApplyFleetRoster(other)
	if err != nil || !applied.TookOver || applied.PreviousManager != "gw-renamed" {
		t.Fatalf("takeover push: %+v, %v", applied, err)
	}
}

func TestLeavingRemovesTheManagersTokenOnly(t *testing.T) {
	tempFleetConfig(t)
	t.Cleanup(auth.SetTokensPathForTest(filepath.Join(t.TempDir(), "tokens.json")))
	SetFleetGatewayForTest(t, func() bool { return false })
	plain := map[string]string{}
	for _, name := range []string{fleetManagerTokenPrefix + "gw-a1b2c3", fleetManagerTokenPrefix + "old-d4e5f6", "phone"} {
		tok, err := auth.AddToken(name, auth.RoleOwner)
		if err != nil {
			t.Fatal(err)
		}
		plain[name] = tok
	}
	member := FleetConfig{ManagedBy: "gw", Nodes: []FleetNode{{ID: "gw", Address: "a"}}}

	// A former manager that becomes a member still has a manager.
	superseded := member
	superseded.Manager, superseded.ManagedBy, superseded.SupersededBy = true, "", "gw"
	if err := SaveFleetConfig(superseded); err != nil {
		t.Fatal(err)
	}
	if res, err := LeaveFleet(); err != nil || res.Status != "member" {
		t.Fatalf("leave on a superseded manager = %+v, %v", res, err)
	}
	for name, tok := range plain {
		if _, ok := auth.LookupToken(tok); !ok {
			t.Errorf("%s was removed from a node that is still in the fleet", name)
		}
	}

	if err := SaveFleetConfig(member); err != nil {
		t.Fatal(err)
	}
	if res, err := LeaveFleet(); err != nil || res.Status != "detached" {
		t.Fatalf("leave on a member = %+v, %v", res, err)
	}
	for name, tok := range plain {
		if _, ok := auth.LookupToken(tok); ok != (name == "phone") {
			t.Errorf("after leaving, %s works = %v", name, ok)
		}
	}
}

func TestLeaveDetachesAMemberButNotAnActiveManager(t *testing.T) {
	tempFleetConfig(t)
	t.Cleanup(auth.SetTokensPathForTest(filepath.Join(t.TempDir(), "tokens.json")))
	SetFleetGatewayForTest(t, func() bool { return false })
	if err := SaveFleetConfig(FleetConfig{ManagedBy: "gw", SelfToken: "ngt_self", Nodes: []FleetNode{{ID: "gw", Address: "a"}}}); err != nil {
		t.Fatal(err)
	}
	res, err := LeaveFleet()
	if err != nil || res.Status != "detached" {
		t.Fatalf("leave on a member = %+v, %v", res, err)
	}
	cfg, _ := LoadFleetConfig()
	if cfg.ManagedBy != "" || len(cfg.Nodes) != 0 || cfg.Manager {
		t.Fatalf("member after leave: %+v", cfg)
	}

	if err := SaveFleetConfig(FleetConfig{Manager: true, Nodes: []FleetNode{{ID: "ap1", Address: "a", Password: "pw"}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := LeaveFleet(); !errors.Is(err, ErrFleetIsManager) {
		t.Fatalf("leave on an active manager: %v", err)
	}
	cfg, _ = LoadFleetConfig()
	if !cfg.Manager || cfg.Nodes[0].Password != "pw" {
		t.Fatal("a refused leave changed the manager")
	}
}

func TestSupersededManagerCannotClaimBeforeLeaving(t *testing.T) {
	tempFleetConfig(t)
	SetFleetGatewayForTest(t, func() bool { return false })
	if err := SaveFleetConfig(FleetConfig{Manager: true, SupersededBy: "new"}); err != nil {
		t.Fatal(err)
	}
	if _, err := CreateFleetClaim(""); !errors.Is(err, ErrFleetAlreadyManager) {
		t.Fatalf("claim on a superseded manager: %v", err)
	}
}
