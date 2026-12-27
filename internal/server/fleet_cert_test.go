package server

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/gnacho/netgrip/internal/auth"
	"github.com/gnacho/netgrip/internal/modules"
)

func TestFleetCertificateIsAcceptedByAnOwnerOnTheManager(t *testing.T) {
	s, _, owner := remoteFixture(t)
	t.Cleanup(modules.SetFleetConfigPathForTest(filepath.Join(t.TempDir(), "fleet.json")))
	viewer, err := auth.AddToken("viewer", auth.RoleViewer)
	if err != nil {
		t.Fatal(err)
	}
	synced, sync := 0, syncFleetRosterAsync
	syncFleetRosterAsync = func() { synced++ }
	t.Cleanup(func() { syncFleetRosterAsync = sync })
	save := func(cfg modules.FleetConfig) {
		t.Helper()
		cfg.Nodes = []modules.FleetNode{{ID: "ap", Name: "AP", Address: "127.0.0.1:2"}}
		if err := modules.SaveFleetConfig(cfg); err != nil {
			t.Fatal(err)
		}
	}
	// The relay asks this rule before it forwards anything to a member.
	if !remoteBlocked("POST", "/api/fleet/certificate") {
		t.Error("the remote door lets it through")
	}
	sha := strings.TrimSuffix(strings.Repeat("AB:", 32), ":")
	body := func(id, fingerprint string) string {
		return `{"id":"` + id + `","fingerprint":"` + fingerprint + `"}`
	}
	for _, tc := range []struct {
		name, body, bearer string
		member             bool
		code               int
		stored             string
	}{
		{"viewer", body("ap", sha), viewer, false, 403, ""},
		{"not the manager", body("ap", sha), owner, true, 403, ""},
		{"not json", "nope", owner, false, 400, ""},
		{"not a fingerprint", body("ap", "AB:CD"), owner, false, 400, ""},
		{"unknown member", body("nobody", sha), owner, false, 404, ""},
		{"owner", body("ap", sha), owner, false, 200, sha},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.member {
				save(modules.FleetConfig{ManagedBy: "gw"})
			} else {
				save(modules.FleetConfig{Manager: true})
			}
			w := doAs(t, s, "POST", "/api/fleet/certificate", tc.body, tc.bearer)
			if w.Code != tc.code {
				t.Fatalf("= %d %s, want %d", w.Code, w.Body, tc.code)
			}
			cfg, err := modules.LoadFleetConfig()
			if err != nil || cfg.Nodes[0].CertSHA256 != tc.stored {
				t.Fatalf("stored %q (%v), want %q", cfg.Nodes[0].CertSHA256, err, tc.stored)
			}
		})
	}
	if synced != 1 {
		t.Errorf("the roster was synced %d times, want once, after the accepted one", synced)
	}
}
