package modules

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/gnacho/netgrip/internal/auth"
)

// Every load-modify-save cycle on fleet.json waits for fleetConfigMu: a
// writer that finishes while the test holds it would overwrite a concurrent
// change.
func TestFleetConfigWritersWaitForTheMutex(t *testing.T) {
	for _, tc := range []struct {
		name  string
		seed  FleetConfig
		write func(t *testing.T) func()
	}{
		{"add", FleetConfig{}, func(*testing.T) func() {
			return func() { _ = AddFleetNode(FleetNode{ID: "new", Address: "new.example"}) }
		}},
		{"remove", FleetConfig{}, func(*testing.T) func() { return func() { _ = RemoveFleetNode("ap") } }},
		{"address", FleetConfig{}, func(*testing.T) func() {
			return func() { _ = UpdateFleetNodeAddress("ap", "moved.example") }
		}},
		{"restore credentials", FleetConfig{}, func(*testing.T) func() {
			return func() { restoreFleetNodeCredentials(FleetNode{ID: "ap", Address: "ap.example"}) }
		}},
		{"minted tokens", FleetConfig{}, func(*testing.T) func() {
			return func() { _ = saveMintedFleetTokens("", map[string]string{"ap": "ngt_x"}) }
		}},
		{"end of a sync", FleetConfig{Manager: true}, func(t *testing.T) func() {
			tok, err := MintFleetReadToken()
			if err != nil {
				t.Fatal(err)
			}
			cfg, _ := LoadFleetConfig()
			cfg.SelfToken = tok
			if err := SaveFleetConfig(cfg); err != nil {
				t.Fatal(err)
			}
			return func() { _ = SyncFleetRoster() }
		}},
		{"roster from the manager", FleetConfig{ManagedBy: "gw"}, func(*testing.T) func() {
			return func() { _, _ = ApplyFleetRoster(FleetRoster{ManagedBy: "gw"}) }
		}},
		{"leave", FleetConfig{ManagedBy: "gw"}, func(*testing.T) func() { return func() { _, _ = LeaveFleet() } }},
		{"claim", FleetConfig{}, func(t *testing.T) func() {
			claim, err := CreateFleetClaim("")
			if err != nil {
				t.Fatal(err)
			}
			return func() { _ = ConfirmFleetClaim(claim.Code) }
		}},
		{"handover", FleetConfig{}, func(*testing.T) func() {
			return func() {
				_, _ = importFleetHandover(fleetHandoverPayload{From: FleetNode{ID: "old", Address: "old.example"}})
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tempFleetConfig(t)
			t.Cleanup(auth.SetTokensPathForTest(filepath.Join(t.TempDir(), "tokens.json")))
			SetFleetGatewayForTest(t, func() bool { return false })
			SetFleetRosterSeamsForTest(t,
				func() (string, string) { return "self", "Self" },
				func() string { return "self.example:443" },
				func(string, string) bool { return true },
			)
			tc.seed.Nodes = []FleetNode{{ID: "ap", Address: "ap.example"}}
			if err := SaveFleetConfig(tc.seed); err != nil {
				t.Fatal(err)
			}
			write := tc.write(t)
			fleetConfigMu.Lock()
			done := make(chan struct{})
			go func() { write(); close(done) }()
			select {
			case <-done:
				fleetConfigMu.Unlock()
				t.Fatal("fleet.json was written without waiting for fleetConfigMu")
			case <-time.After(100 * time.Millisecond):
			}
			fleetConfigMu.Unlock()
			<-done
		})
	}
}
