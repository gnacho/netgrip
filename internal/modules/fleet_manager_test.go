package modules

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gnacho/netgrip/internal/auth"
)

func TestFleetWritesAllowedPrecedence(t *testing.T) {
	tempFleetConfig(t)
	for _, tc := range []struct {
		name    string
		cfg     FleetConfig
		gateway bool
		want    bool
	}{
		{"explicit manager on an access point", FleetConfig{Manager: true}, false, true},
		{"explicit manager wins over a stray managed_by", FleetConfig{Manager: true, ManagedBy: "x"}, false, true},
		{"member on a router", FleetConfig{ManagedBy: "mgr"}, true, false},
		{"member on an access point", FleetConfig{ManagedBy: "mgr"}, false, false},
		{"legacy gateway", FleetConfig{}, true, true},
		{"nobody", FleetConfig{}, false, false},
	} {
		if err := SaveFleetConfig(tc.cfg); err != nil {
			t.Fatal(err)
		}
		gw := tc.gateway
		SetFleetGatewayForTest(t, func() bool { return gw })
		if got := FleetWritesAllowed(); got != tc.want {
			t.Errorf("%s: FleetWritesAllowed = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// claimClock is a settable clock for the claim TTL.
type claimClock struct{ now time.Time }

func (c *claimClock) Now() time.Time { return c.now }

func freshClaimNode(t *testing.T) (*claimClock, string) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "fleet.json")
	t.Cleanup(SetFleetConfigPathForTest(path))
	t.Cleanup(auth.SetTokensPathForTest(filepath.Join(dir, "tokens.json")))
	SetFleetGatewayForTest(t, func() bool { return false })
	clock := &claimClock{now: time.Unix(1_800_000_000, 0)}
	SetFleetClaimClockForTest(t, clock.Now)
	return clock, path
}

func TestFleetClaimCodeIsLongAndShownGrouped(t *testing.T) {
	freshClaimNode(t)
	claim, err := CreateFleetClaim("")
	if err != nil {
		t.Fatal(err)
	}
	raw := normalizeFleetCode(claim.Code)
	// 32 base32 characters = 160 bits.
	if len(raw) != 32 || strings.Count(claim.Code, "-") != 7 {
		t.Fatalf("code %q: want 32 base32 chars in groups of four", claim.Code)
	}
	if claim.ExpiresIn != 600 || claim.FromAddress != "" {
		t.Fatalf("claim = %+v", claim)
	}
	other, _ := CreateFleetClaim("")
	if other.Code == claim.Code {
		t.Fatal("two claims got the same code")
	}
}

func TestFleetClaimConfirmMakesAFreshManagerOnce(t *testing.T) {
	freshClaimNode(t)
	claim, err := CreateFleetClaim("")
	if err != nil {
		t.Fatal(err)
	}
	// Typed in lower case without separators: still the same code.
	if err := ConfirmFleetClaim(strings.ToLower(normalizeFleetCode(claim.Code))); err != nil {
		t.Fatalf("confirm: %v", err)
	}
	cfg, _ := LoadFleetConfig()
	if !cfg.Manager || cfg.ManagedBy != "" || !FleetWritesAllowed() {
		t.Fatalf("not manager after confirm: %+v", cfg)
	}
	// Single use.
	if err := ConfirmFleetClaim(claim.Code); !errors.Is(err, ErrFleetClaimInvalid) {
		t.Fatalf("second confirm: %v, want invalid", err)
	}
	// A manager has nothing to claim.
	if _, err := CreateFleetClaim(""); !errors.Is(err, ErrFleetAlreadyManager) {
		t.Fatalf("claim on a manager: %v", err)
	}
}

func TestFleetClaimExpires(t *testing.T) {
	clock, _ := freshClaimNode(t)
	claim, _ := CreateFleetClaim("")
	clock.now = clock.now.Add(fleetClaimTTL)
	if err := ConfirmFleetClaim(claim.Code); !errors.Is(err, ErrFleetClaimInvalid) {
		t.Fatalf("confirm after TTL: %v, want invalid", err)
	}
	cfg, _ := LoadFleetConfig()
	if cfg.Manager {
		t.Fatal("an expired claim made this node manager")
	}
}

func TestFleetClaimBurnsAfterRepeatedWrongCodes(t *testing.T) {
	freshClaimNode(t)
	claim, _ := CreateFleetClaim("")
	for i := 0; i < fleetClaimMaxFailures; i++ {
		if err := ConfirmFleetClaim("AAAA-BBBB"); !errors.Is(err, ErrFleetClaimInvalid) {
			t.Fatalf("wrong code %d: %v", i, err)
		}
	}
	if err := ConfirmFleetClaim(claim.Code); !errors.Is(err, ErrFleetClaimInvalid) {
		t.Fatalf("the right code after %d wrong ones: %v, want the claim burnt", fleetClaimMaxFailures, err)
	}
}

func TestFleetClaimOnAMemberNeedsTheCurrentManager(t *testing.T) {
	freshClaimNode(t)
	if err := SaveFleetConfig(FleetConfig{ManagedBy: "gw", Nodes: []FleetNode{
		{ID: "gw", Name: "Gateway", Address: "192.168.1.1:8090", FleetToken: "ngt_gw"},
	}}); err != nil {
		t.Fatal(err)
	}
	claim, err := CreateFleetClaim("")
	if err != nil {
		t.Fatal(err)
	}
	if claim.FromAddress != "192.168.1.1:8090" {
		t.Fatalf("from_address = %q, want the roster's manager", claim.FromAddress)
	}
	if err := ConfirmFleetClaim(claim.Code); !errors.Is(err, ErrFleetClaimNeedsHandover) {
		t.Fatalf("local confirm on a member: %v, want needs handover", err)
	}
	cfg, _ := LoadFleetConfig()
	if cfg.Manager || cfg.ManagedBy != "gw" {
		t.Fatalf("member config changed: %+v", cfg)
	}
}

func TestApplyFleetRosterRefusedOnAnExplicitManager(t *testing.T) {
	tempFleetConfig(t)
	if err := SaveFleetConfig(FleetConfig{Manager: true, Nodes: []FleetNode{{ID: "ap1", Address: "a", Password: "pw"}}}); err != nil {
		t.Fatal(err)
	}
	_, err := ApplyFleetRoster(FleetRoster{ManagedBy: "stale", Nodes: []FleetRosterNode{{ID: "x", Address: "y"}}})
	if !errors.Is(err, ErrFleetIsManager) {
		t.Fatalf("roster on a manager: %v", err)
	}
	cfg, _ := LoadFleetConfig()
	if !cfg.Manager || cfg.Nodes[0].Password != "pw" {
		t.Fatalf("manager config changed: %+v", cfg)
	}
}

// handoverPair is two nodes in one process: the old manager uses the
// package's config path, the new node is an HTTP server that swaps the path
// and identity in while it handles the handover.
type handoverPair struct {
	t          *testing.T
	oldPath    string
	newPath    string
	server     *httptest.Server
	dropAnswer int
	calls      int
	imports    int
	during     func() // runs on the old node after the import, before the answer
}

func newHandoverPair(t *testing.T) *handoverPair {
	t.Helper()
	dir := t.TempDir()
	p := &handoverPair{t: t, oldPath: filepath.Join(dir, "old.json"), newPath: filepath.Join(dir, "new.json")}
	t.Cleanup(SetFleetConfigPathForTest(p.oldPath))
	t.Cleanup(auth.SetTokensPathForTest(filepath.Join(dir, "tokens.json")))
	SetFleetGatewayForTest(t, func() bool { return false })
	SetFleetClaimClockForTest(t, time.Now)
	SetFleetRosterSeamsForTest(t,
		func() (string, string) { return "old", "Old manager" },
		func() string { return "127.0.0.1:1" },
		func(string, string) bool { return true },
	)
	if err := SaveFleetConfig(FleetConfig{Manager: true, SelfToken: "ngt_old", Nodes: []FleetNode{
		{ID: "ap1", Name: "AP 1", Address: "192.168.1.11:8090", Password: "pw1", FleetToken: "ngt_ap1"},
		{ID: "ap2", Name: "AP 2", Address: "192.168.1.12:8090", Password: "pw2", FleetToken: "ngt_ap2"},
		{ID: "salon", Name: "Salon", Address: "192.168.1.13:8090", Password: "pw3", FleetToken: "ngt_new"},
	}}); err != nil {
		t.Fatal(err)
	}
	p.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/fleet/claim/complete" {
			http.NotFound(w, r)
			return
		}
		p.calls++
		var req FleetSealed
		_ = json.NewDecoder(r.Body).Decode(&req)
		var out FleetSealed
		var imported bool
		var err error
		p.asNew(func() { out, imported, err = CompleteFleetHandover(req) })
		if imported {
			p.imports++
		}
		if err != nil {
			status := http.StatusInternalServerError
			if errors.Is(err, ErrFleetClaimInvalid) {
				status = http.StatusForbidden
			}
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
			return
		}
		if p.during != nil {
			p.during()
		}
		if p.dropAnswer > 0 {
			p.dropAnswer--
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		_ = json.NewEncoder(w).Encode(out)
	}))
	t.Cleanup(p.server.Close)
	return p
}

// asNew runs fn as the new node: its config file and its identity.
func (p *handoverPair) asNew(fn func()) {
	restorePath := SetFleetConfigPathForTest(p.newPath)
	oldID, oldAddr := fleetOwnIDFn, fleetOwnAddrFn
	fleetOwnIDFn = func() (string, string) { return "new-id", "New manager" }
	fleetOwnAddrFn = func() string { return "192.168.1.13:8090" }
	defer func() {
		restorePath()
		fleetOwnIDFn, fleetOwnAddrFn = oldID, oldAddr
	}()
	fn()
}

func (p *handoverPair) claim(from string) string {
	p.t.Helper()
	var claim FleetClaim
	var err error
	p.asNew(func() {
		if err = SaveFleetConfig(FleetConfig{ManagedBy: "old", Nodes: []FleetNode{
			{ID: "old", Name: "Old manager", Address: "127.0.0.1:8090", FleetToken: "ngt_old"},
		}}); err == nil {
			claim, err = CreateFleetClaim(from)
		}
	})
	if err != nil {
		p.t.Fatal(err)
	}
	return claim.Code
}

func (p *handoverPair) newConfig() FleetConfig {
	var cfg FleetConfig
	p.asNew(func() { cfg, _ = LoadFleetConfig() })
	return cfg
}

func TestHandoverMovesTheFleetToTheNewManager(t *testing.T) {
	p := newHandoverPair(t)
	code := p.claim("")

	result, err := HandoverFleet(p.server.URL, "salon", code, "")
	if err != nil {
		t.Fatalf("HandoverFleet: %v", err)
	}
	if result.Manager.ID != "new-id" || result.FleetToken == "" || result.Imported != 3 {
		t.Fatalf("result = %+v", result)
	}

	// New side: manager, with the members and their passwords, the old
	// manager as a member without a password, and not itself.
	nc := p.newConfig()
	if !nc.Manager || nc.ManagedBy != "" {
		t.Fatalf("new node is not manager: %+v", nc)
	}
	byID := map[string]FleetNode{}
	for _, n := range nc.Nodes {
		byID[n.ID] = n
	}
	if _, ok := byID["salon"]; ok {
		t.Fatal("the new manager imported itself")
	}
	if byID["ap1"].Password != "pw1" || byID["ap2"].Password != "pw2" {
		t.Fatalf("member passwords not imported: %+v", nc.Nodes)
	}
	oc, _ := LoadFleetConfig()
	if o := byID["old"]; o.Password != "" || o.FleetToken == "" || o.FleetToken != oc.SelfToken || o.Address != "127.0.0.1:1" {
		t.Fatalf("old manager entry = %+v", o)
	}

	// Old side: a member of the new manager, holding no root password.
	if oc.Manager || oc.ManagedBy != "new-id" || FleetWritesAllowed() {
		t.Fatalf("old node did not step down: %+v", oc)
	}
	raw, _ := os.ReadFile(p.oldPath)
	if strings.Contains(string(raw), "pw1") || strings.Contains(string(raw), `"password"`) {
		t.Fatalf("old manager kept root passwords:\n%s", raw)
	}
	var mgr *FleetNode
	for i := range oc.Nodes {
		if oc.Nodes[i].ID == "new-id" {
			mgr = &oc.Nodes[i]
		}
		if oc.Nodes[i].ID == "salon" {
			t.Fatal("old side kept the new manager under its old id")
		}
	}
	if mgr == nil || mgr.FleetToken != result.FleetToken {
		t.Fatalf("old side lacks the new manager with its read token: %+v", oc.Nodes)
	}

	// The code is spent: replaying it from elsewhere imports nothing more.
	if p.imports != 1 {
		t.Fatalf("imports = %d", p.imports)
	}
}

func TestHandoverSealsTheFleet(t *testing.T) {
	key, _ := fleetHandoverKey("ABCD")
	sealed, err := sealFleet(key, fleetAADRequest, fleetHandoverPayload{Nodes: []FleetNode{{ID: "a", Password: "hunter2"}}})
	if err != nil {
		t.Fatal(err)
	}
	wire, _ := json.Marshal(sealed)
	if strings.Contains(string(wire), "hunter2") || strings.Contains(string(wire), "ABCD") {
		t.Fatalf("credential or code visible on the wire: %s", wire)
	}
	other, _ := fleetHandoverKey("ABCE")
	var out fleetHandoverPayload
	if err := openFleet(other, fleetAADRequest, sealed, &out); !errors.Is(err, ErrFleetClaimInvalid) {
		t.Fatalf("opened with the wrong code: %v", err)
	}
	// A request cannot be replayed as a response.
	if err := openFleet(key, fleetAADResponse, sealed, &out); !errors.Is(err, ErrFleetClaimInvalid) {
		t.Fatalf("request accepted as a response: %v", err)
	}
}

func oldConfigBytes(t *testing.T, p *handoverPair) []byte {
	t.Helper()
	raw, err := os.ReadFile(p.oldPath)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestHandoverWithAWrongCodeChangesNothing(t *testing.T) {
	p := newHandoverPair(t)
	p.claim("")
	before := oldConfigBytes(t, p)
	newBefore := p.newConfig()

	_, err := HandoverFleet(p.server.URL, "salon", "AAAA-BBBB-CCCC", "")
	var he *FleetHandoverError
	if !errors.As(err, &he) || he.Problem != FleetHandoverCodeRejected || he.PeerStatus != http.StatusForbidden {
		t.Fatalf("err = %#v", err)
	}
	if string(oldConfigBytes(t, p)) != string(before) {
		t.Fatal("old manager changed after a refused handover")
	}
	if nc := p.newConfig(); nc.Manager || nc.ManagedBy != newBefore.ManagedBy {
		t.Fatalf("new node changed after a refused handover: %+v", nc)
	}
}

func TestHandoverToAnUnreachableNodeChangesNothing(t *testing.T) {
	p := newHandoverPair(t)
	code := p.claim("")
	before := oldConfigBytes(t, p)
	dead := httptest.NewServer(http.NotFoundHandler())
	addr := dead.URL
	dead.Close()

	_, err := HandoverFleet(addr, "salon", code, "")
	var he *FleetHandoverError
	if !errors.As(err, &he) || he.Problem != FleetHandoverUnreachable {
		t.Fatalf("err = %#v", err)
	}
	if string(oldConfigBytes(t, p)) != string(before) {
		t.Fatal("old manager changed after an unreachable handover")
	}
}

func TestHandoverAnswerThatCannotBeVerifiedChangesNothing(t *testing.T) {
	p := newHandoverPair(t)
	code := p.claim("")
	before := oldConfigBytes(t, p)
	liar := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(FleetSealed{V: 1, Nonce: make([]byte, 12), Box: []byte("forged")})
	}))
	defer liar.Close()

	_, err := HandoverFleet(liar.URL, "salon", code, "")
	var he *FleetHandoverError
	if !errors.As(err, &he) || he.Problem != FleetHandoverPeerError {
		t.Fatalf("err = %#v", err)
	}
	if string(oldConfigBytes(t, p)) != string(before) {
		t.Fatal("old manager stepped down on a forged answer")
	}
}

// The new node imported but its answer was lost: the old side is unchanged,
// and a retry with the same code finishes without importing twice.
func TestHandoverRetryAfterALostAnswerIsIdempotent(t *testing.T) {
	p := newHandoverPair(t)
	code := p.claim("")
	before := oldConfigBytes(t, p)
	p.dropAnswer = 1

	if _, err := HandoverFleet(p.server.URL, "salon", code, ""); err == nil {
		t.Fatal("a lost answer reported success")
	}
	if string(oldConfigBytes(t, p)) != string(before) {
		t.Fatal("old manager changed without the new node's answer")
	}
	if !p.newConfig().Manager {
		t.Fatal("new node should already manage after importing")
	}

	result, err := HandoverFleet(p.server.URL, "salon", code, "")
	if err != nil {
		t.Fatalf("retry: %v", err)
	}
	if p.imports != 1 || p.calls != 2 {
		t.Fatalf("imports = %d calls = %d, want one import over two calls", p.imports, p.calls)
	}
	oc, _ := LoadFleetConfig()
	if oc.ManagedBy != result.Manager.ID || oc.Manager {
		t.Fatalf("old side after retry: %+v", oc)
	}
}

func TestHandoverFromAnotherManagerThanTheClaimNamedIsRefused(t *testing.T) {
	p := newHandoverPair(t)
	code := p.claim("10.9.9.9")
	before := oldConfigBytes(t, p)

	_, err := HandoverFleet(p.server.URL, "salon", code, "")
	var he *FleetHandoverError
	if !errors.As(err, &he) || he.Problem != FleetHandoverCodeRejected {
		t.Fatalf("err = %#v", err)
	}
	if string(oldConfigBytes(t, p)) != string(before) || p.newConfig().Manager {
		t.Fatal("a handover from the wrong manager changed a node")
	}
}

// After a handover the new manager pushes the roster with itself as manager,
// using the passwords it received.
func TestNewManagerSyncsTheRoster(t *testing.T) {
	p := newHandoverPair(t)
	ap1 := newFakeMember(t, "ngt_ap1")
	cfg, _ := LoadFleetConfig()
	cfg.Nodes[0].Address = ap1.server.URL
	// ap2 refuses connections at once instead of timing out on the LAN.
	closed := httptest.NewServer(http.NotFoundHandler())
	cfg.Nodes[1].Address = closed.URL
	closed.Close()
	if err := SaveFleetConfig(cfg); err != nil {
		t.Fatal(err)
	}
	code := p.claim("")
	if _, err := HandoverFleet(p.server.URL, "salon", code, ""); err != nil {
		t.Fatal(err)
	}
	var syncErr error
	p.asNew(func() { syncErr = SyncFleetRoster() })
	if syncErr != nil {
		t.Fatal(syncErr)
	}
	if len(ap1.rosters) != 1 || ap1.rosters[0].ManagedBy != "new-id" {
		t.Fatalf("member rosters = %+v", ap1.rosters)
	}
}

func TestFleetOverviewNamesTheManager(t *testing.T) {
	freshClaimNode(t)
	SetFleetRosterSeamsForTest(t,
		func() (string, string) { return "me", "Me" },
		func() string { return "192.168.1.5:8090" },
		nil,
	)
	ov, err := GetFleetOverview()
	if err != nil {
		t.Fatal(err)
	}
	if ov.Manager != nil || ov.CanManage || ov.Self.ID != "me" {
		t.Fatalf("fresh node overview = %+v", ov)
	}

	if err := SaveFleetConfig(FleetConfig{ManagedBy: "gw", Nodes: []FleetNode{
		{ID: "gw", Name: "Gateway", Address: "192.168.1.1:8090"},
		{ID: "ap2", Name: "AP 2", Address: "192.168.1.12:8090"},
	}}); err != nil {
		t.Fatal(err)
	}
	ov, _ = GetFleetOverview()
	if ov.Manager == nil || ov.Manager.ID != "gw" || ov.Manager.Address != "192.168.1.1:8090" || ov.CanManage {
		t.Fatalf("member overview = %+v", ov)
	}
	if !ov.Nodes[0].Manager || ov.Nodes[1].Manager {
		t.Fatalf("manager flag per node = %+v", ov.Nodes)
	}

	if err := SaveFleetConfig(FleetConfig{Manager: true, Nodes: []FleetNode{
		{ID: "ap1", Name: "AP 1", Address: "a", Password: "pw"},
		{ID: "old", Name: "Old", Address: "b", FleetToken: "ngt"},
	}}); err != nil {
		t.Fatal(err)
	}
	ov, _ = GetFleetOverview()
	if ov.Manager == nil || ov.Manager.ID != "me" || !ov.CanManage {
		t.Fatalf("manager overview = %+v", ov)
	}
	if ov.Nodes[0].NeedsPassword || !ov.Nodes[1].NeedsPassword {
		t.Fatalf("needs_password = %+v", ov.Nodes)
	}
}

// With its owner's root password, the old manager stays fully manageable.
func TestHandoverCarriesTheOldManagersPasswordWhenGiven(t *testing.T) {
	p := newHandoverPair(t)
	code := p.claim("")
	if _, err := HandoverFleet(p.server.URL, "salon", code, "pw-old"); err != nil {
		t.Fatal(err)
	}
	for _, n := range p.newConfig().Nodes {
		if n.ID == "old" && n.Password != "pw-old" {
			t.Fatalf("old manager entry = %+v", n)
		}
	}
	raw, _ := os.ReadFile(p.oldPath)
	if strings.Contains(string(raw), "pw-old") {
		t.Fatal("the old manager stored its own password")
	}
}

func TestHandoverTargetMustBeHostPort(t *testing.T) {
	for addr, want := range map[string]bool{
		"192.168.1.13":             true,
		"192.168.1.13:8090":        true,
		"http://ap.lan:8090/":      true,
		"[fd00::13]:8090":          true,
		"":                         false,
		"evil@192.168.1.13":        false,
		"192.168.1.13/api/reboot":  false,
		"192.168.1.13:8090?x=1":    false,
		"192.168.1.13#frag":        false,
		"192.168.1.13 :8090":       false,
		"192.168.1.13:8090\\other": false,
	} {
		if _, ok := fleetTargetHost(addr); ok != want {
			t.Errorf("fleetTargetHost(%q) ok = %v, want %v", addr, ok, want)
		}
	}
}
