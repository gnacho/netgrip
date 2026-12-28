package modules

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gnacho/netgrip/internal/auth"
)

// The new manager got the members as they were when the handover started, so
// a change made here meanwhile would be lost with a "saved" on the screen.
func TestMembersCannotChangeDuringAHandover(t *testing.T) {
	p := newHandoverPair(t)
	var asked atomic.Int32
	member := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		asked.Add(1)
		_, _ = w.Write([]byte("{}"))
	}))
	t.Cleanup(member.Close)
	seed, _ := LoadFleetConfig()
	for i := range seed.Nodes {
		seed.Nodes[i].Address = member.URL
	}
	if err := SaveFleetConfig(seed); err != nil {
		t.Fatal(err)
	}
	code := p.claim("")
	errs := map[string]error{}
	synced := make(chan error, 1)
	p.during = func() {
		errs["add"] = AddFleetNode(FleetNode{ID: "ap9", Address: "ap9.example"})
		errs["remove"] = RemoveFleetNode("ap1")
		errs["address"] = UpdateFleetNodeAddress("ap1", "ap1.example")
		errs["authorize"] = AuthorizeFleetNode("ap1", "", "pw")
		errs["certificate"] = AcceptFleetCertificate("ap1", fingerprint([]byte("x")))
		go func() { synced <- SyncFleetRoster() }()
		select {
		case <-synced:
			t.Error("a sync ran during the handover")
		case <-time.After(100 * time.Millisecond):
		}
		if n := asked.Load(); n != 0 {
			t.Errorf("a sync sent %d requests to the members during the handover", n)
		}
	}
	if _, err := HandoverFleet(p.server.URL, "salon", code, ""); err != nil {
		t.Fatal(err)
	}
	for _, what := range []string{"add", "remove", "address", "authorize", "certificate"} {
		if !errors.Is(errs[what], ErrFleetHandoverBusy) {
			t.Errorf("%s during a handover = %v, want it refused", what, errs[what])
		}
	}
	// The one that waited finds a member and has nothing to push.
	if err := <-synced; err != nil {
		t.Errorf("sync after the handover: %v", err)
	}
	cfg, _ := LoadFleetConfig()
	if cfg.ManagedBy != "new-id" || len(cfg.Nodes) != 3 {
		t.Fatalf("old manager after the handover: %+v", cfg)
	}
	if err := AddFleetNode(FleetNode{ID: "ap9", Address: "ap9.example"}); err != nil {
		t.Errorf("a change after the handover: %v", err)
	}
}

// The new manager pushes its first roster as soon as it has the fleet. When
// it gets here before the answer, it is the newer one.
func TestHandoverKeepsTheRosterOfTheNewManager(t *testing.T) {
	p := newHandoverPair(t)
	code := p.claim("")
	p.during = func() {
		if _, err := ApplyFleetRoster(FleetRoster{ManagedBy: "new-id", Nodes: []FleetRosterNode{
			{ID: "new-id", Name: "New manager", Address: "192.168.1.13:8090", Gateway: true},
			{ID: "later", Name: "Added there", Address: "192.168.1.14:8090"},
		}}); err != nil {
			t.Errorf("roster during the handover: %v", err)
		}
	}
	if _, err := HandoverFleet(p.server.URL, "salon", code, ""); err != nil {
		t.Fatal(err)
	}
	cfg, _ := LoadFleetConfig()
	if cfg.ManagedBy != "new-id" || !fleetHasNode(cfg, "later") || fleetHasNode(cfg, "ap1") {
		t.Fatalf("the roster was replaced: %+v", cfg)
	}
	// The new manager reads this node with the token it was handed.
	handed := ""
	for _, n := range p.newConfig().Nodes {
		if n.ID == "old" {
			handed = n.FleetToken
		}
	}
	if handed == "" || cfg.SelfToken != handed {
		t.Errorf("own token = %q, the new manager was given %q", cfg.SelfToken, handed)
	}
}

// Asking the old manager takes seconds, and a roster can arrive meanwhile.
func TestTakeoverSeesTheRosterThatArrivedWhileItAsked(t *testing.T) {
	w := newTakeoverWorld(t)
	code := w.claim()
	push := func(manager string) {
		if _, err := ApplyFleetRoster(FleetRoster{ManagedBy: manager, Takeover: true, Nodes: []FleetRosterNode{
			{ID: manager, Name: "Old Gateway", Address: w.old.addr(), Gateway: true},
			{ID: "ap3", Name: "AP 3", Address: "ap3.example"},
		}}); err != nil {
			t.Error(err)
		}
	}
	SetFleetManagerProbeForTest(t, func(string) bool { push("other"); return false })
	if _, err := TakeoverFleet(code, "Old Gateway"); !errors.Is(err, ErrFleetManagerReachable) {
		t.Fatalf("takeover over a new manager = %v, want it refused", err)
	}
	if cfg, _ := LoadFleetConfig(); cfg.Manager || cfg.ManagedBy != "other" {
		t.Fatalf("the new manager was dropped: %+v", cfg)
	}

	push("old")
	SetFleetManagerProbeForTest(t, func(string) bool { push("old"); return false })
	if err := UpdateFleetNodeAddress("ap3", "stale.example"); err != nil {
		t.Fatal(err)
	}
	if _, err := TakeoverFleet(code, "Old Gateway"); err != nil {
		t.Fatal(err)
	}
	cfg, _ := LoadFleetConfig()
	if !cfg.Manager || len(cfg.Nodes) != 2 || cfg.Nodes[1].Address != "ap3.example" {
		t.Fatalf("the roster that arrived meanwhile was lost: %+v", cfg)
	}
}

// Two changes in a row start two syncs. Each member must end with the token
// this node really has, and be asked for its own only once.
func TestSyncsAtTheSameTimeLeaveWorkingTokens(t *testing.T) {
	tempFleetConfig(t)
	t.Cleanup(auth.SetTokensPathForTest(filepath.Join(t.TempDir(), "tokens.json")))
	SetFleetRosterSeamsForTest(t,
		func() (string, string) { return "gw", "Gateway" },
		func() string { return "gw.example:443" },
		func(_, token string) bool { return token == "ngt_member" },
	)
	var mints, inside atomic.Int32
	var mu sync.Mutex
	var pushed []string
	mux := http.NewServeMux()
	mux.HandleFunc("/api/login", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	mux.HandleFunc("/api/fleet/read-token", func(w http.ResponseWriter, _ *http.Request) {
		if inside.Add(1) > 1 {
			t.Error("two syncs asked the member at the same time")
		}
		time.Sleep(20 * time.Millisecond)
		inside.Add(-1)
		mints.Add(1)
		_ = json.NewEncoder(w).Encode(map[string]string{"token": "ngt_member"})
	})
	mux.HandleFunc("/api/fleet/roster", func(w http.ResponseWriter, r *http.Request) {
		var roster FleetRoster
		_ = json.NewDecoder(r.Body).Decode(&roster)
		mu.Lock()
		defer mu.Unlock()
		for _, n := range roster.Nodes {
			if n.Gateway {
				pushed = append(pushed, n.FleetToken)
			}
		}
		_, _ = w.Write([]byte("{}"))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	if err := SaveFleetConfig(FleetConfig{Nodes: []FleetNode{{ID: "ap", Address: srv.URL, Password: "pw"}}}); err != nil {
		t.Fatal(err)
	}

	const syncs = 4
	var wg sync.WaitGroup
	for range syncs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := SyncFleetRoster(); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if got := mints.Load(); got != 1 {
		t.Errorf("the member minted %d tokens, want 1", got)
	}
	if len(pushed) != syncs {
		t.Fatalf("%d pushes, want %d", len(pushed), syncs)
	}
	for _, tok := range pushed {
		if !fleetSelfTokenValid(tok) {
			t.Errorf("a member got a token of this node that does not work")
		}
	}
	if cfg, _ := LoadFleetConfig(); !fleetSelfTokenValid(cfg.SelfToken) || cfg.Nodes[0].FleetToken != "ngt_member" {
		t.Errorf("fleet.json after the syncs: %+v", cfg)
	}
}

func TestMintFleetReadTokenAtTheSameTime(t *testing.T) {
	t.Cleanup(auth.SetTokensPathForTest(filepath.Join(t.TempDir(), "tokens.json")))
	var wg sync.WaitGroup
	start := make(chan struct{})
	for range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for range 25 {
				if _, err := MintFleetReadToken(); err != nil {
					t.Error(err)
					return
				}
			}
		}()
	}
	close(start)
	wg.Wait()
}
