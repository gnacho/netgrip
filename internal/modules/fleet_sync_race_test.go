package modules

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/gnacho/netgrip/internal/auth"
)

// The operator adds, removes and moves nodes while a sync waits for a slow
// member. All of it was answered as saved, so all of it must outlive the sync,
// and so must the token the sync minted.
func TestSyncFleetRosterKeepsChangesMadeWhileItRuns(t *testing.T) {
	tempFleetConfig(t)
	t.Cleanup(auth.SetTokensPathForTest(filepath.Join(t.TempDir(), "tokens.json")))
	SetFleetRosterSeamsForTest(t,
		func() (string, string) { return "gw", "Gateway" },
		func() string { return "gw.example:443" },
		func(address, token string) bool { return token != "" },
	)

	minting := make(chan struct{})
	release := make(chan struct{})
	mux := http.NewServeMux()
	mux.HandleFunc("/api/login", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/api/fleet/read-token", func(w http.ResponseWriter, r *http.Request) {
		close(minting)
		<-release
		_ = json.NewEncoder(w).Encode(map[string]string{"token": "ngt_slow"})
	})
	mux.HandleFunc("/api/fleet/roster", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "{}")
	})
	slow := httptest.NewServer(mux)
	defer slow.Close()
	var once sync.Once
	letGo := func() { once.Do(func() { close(release) }) }
	defer letGo()

	if err := SaveFleetConfig(FleetConfig{Nodes: []FleetNode{
		{ID: "slow", Address: slow.URL, Password: "pw"},
		{ID: "gone", Address: slow.URL, Password: "pw", FleetToken: "ngt_gone"},
		{ID: "moved", Address: slow.URL + "/", Password: "pw", FleetToken: "ngt_moved"},
	}}); err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() { done <- SyncFleetRoster() }()
	select {
	case <-minting:
	case err := <-done:
		t.Fatalf("the sync ended without minting: %v", err)
	}
	if err := AddFleetNode(FleetNode{ID: "added", Address: "added.example", Password: "pw"}); err != nil {
		t.Fatal(err)
	}
	if err := RemoveFleetNode("gone"); err != nil {
		t.Fatal(err)
	}
	if err := UpdateFleetNodeAddress("moved", "moved.example"); err != nil {
		t.Fatal(err)
	}
	letGo()
	if err := <-done; err != nil {
		t.Fatal(err)
	}

	cfg, err := LoadFleetConfig()
	if err != nil {
		t.Fatal(err)
	}
	nodes := map[string]FleetNode{}
	for _, n := range cfg.Nodes {
		nodes[n.ID] = n
	}
	if _, ok := nodes["added"]; !ok {
		t.Error("the node added during the sync is lost")
	}
	if _, ok := nodes["gone"]; ok {
		t.Error("the node removed during the sync came back")
	}
	if got := nodes["moved"].Address; got != "moved.example" {
		t.Errorf("moved node address = %q, want the one saved during the sync", got)
	}
	if got := nodes["moved"].FleetToken; got != "ngt_moved" {
		t.Errorf("moved node token = %q, want it untouched", got)
	}
	if got := nodes["slow"].FleetToken; got != "ngt_slow" {
		t.Errorf("minted token = %q, want ngt_slow", got)
	}
	if !fleetSelfTokenValid(cfg.SelfToken) {
		t.Error("the manager's own token was not saved")
	}
}

// Every change that returned nil is in the file at the end, whatever else was
// writing it at the same time.
func TestFleetConfigChangesDoNotOverwriteEachOther(t *testing.T) {
	tempFleetConfig(t)
	if err := SaveFleetConfig(FleetConfig{Nodes: []FleetNode{{ID: "ap", Address: "ap.example"}}}); err != nil {
		t.Fatal(err)
	}
	const rounds = 40
	run := func(wg *sync.WaitGroup, fn func(i int) error) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range rounds {
				if err := fn(i); err != nil {
					t.Error(err)
				}
			}
		}()
	}
	var wg sync.WaitGroup
	for w := range 2 {
		run(&wg, func(i int) error {
			return AddFleetNode(FleetNode{ID: fmt.Sprintf("n%d-%d", w, i), Address: "n.example"})
		})
	}
	run(&wg, func(i int) error { return UpdateFleetNodeAddress("ap", fmt.Sprintf("ap%d.example", i)) })
	run(&wg, func(int) error { return RemoveFleetNode("absent") })
	run(&wg, func(int) error {
		restoreFleetNodeCredentials(FleetNode{ID: "ap", Address: "ap.example"})
		return nil
	})
	wg.Wait()

	cfg, err := LoadFleetConfig()
	if err != nil {
		t.Fatal(err)
	}
	if got, want := len(cfg.Nodes), 1+2*rounds; got != want {
		t.Fatalf("%d nodes in fleet.json, want %d", got, want)
	}
}

// A reader that opened fleet.json before a save must still read the whole old
// file: that only holds when the save replaces the file instead of truncating
// it.
func TestSaveFleetConfigDoesNotTruncateUnderAReader(t *testing.T) {
	path := tempFleetConfig(t)
	if err := SaveFleetConfig(FleetConfig{ManagedBy: "old", Nodes: []FleetNode{}}); err != nil {
		t.Fatal(err)
	}
	reader, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	if err := SaveFleetConfig(FleetConfig{ManagedBy: "new", Nodes: []FleetNode{}}); err != nil {
		t.Fatal(err)
	}
	var seen FleetConfig
	if err := json.NewDecoder(reader).Decode(&seen); err != nil || seen.ManagedBy != "old" {
		t.Fatalf("open reader saw managed_by=%q err=%v, want the old file intact", seen.ManagedBy, err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("fleet.json mode = %v, want 0600", info.Mode().Perm())
	}
}
