package server

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gnacho/netgrip/internal/auth"
	"github.com/gnacho/netgrip/internal/modules"
)

// The member here is the real panel: a session opened with the root password
// has to be enough to create, use and revoke the manager's token.
func TestFleetMemberIsAddedWithATokenOfItsOwn(t *testing.T) {
	dir := t.TempDir()
	auth.SecretPathForTest(t, dir)
	t.Cleanup(auth.SetTokensPathForTest(filepath.Join(dir, "tokens")))
	fleetPath := filepath.Join(dir, "fleet.json")
	t.Cleanup(modules.SetFleetConfigPathForTest(fleetPath))

	rpcd := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":[0,{"ubus_rpc_session":"tok"}]}`))
	}))
	defer rpcd.Close()
	member := New(rpcd.URL, "test", false, "", 0)
	member.rpcd.Socket = filepath.Join(dir, "absent.sock")
	panel := httptest.NewServer(member)
	defer panel.Close()

	if err := modules.AddFleetNode(modules.FleetNode{
		ID: "ap1", Name: "AP 1", Address: strings.TrimPrefix(panel.URL, "http://"), Password: "root-secret",
	}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(fleetPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "root-secret") {
		t.Fatalf("fleet.json holds the member's password:\n%s", raw)
	}
	cfg, err := modules.LoadFleetConfig()
	if err != nil {
		t.Fatal(err)
	}
	tok, ok := auth.LookupToken(cfg.Nodes[0].Password)
	if !ok || tok.Role != auth.RoleOwner || !strings.HasPrefix(tok.Name, "fleet-manager-") {
		t.Fatalf("stored credential is %+v on the member, want its fleet-manager owner token", tok)
	}
	if rec := doAs(t, member, "POST", "/api/fleet/read-token", "{}", cfg.Nodes[0].Password); rec.Code != http.StatusOK {
		t.Fatalf("owner route with the token = %d", rec.Code)
	}

	if err := modules.RemoveFleetNode("ap1"); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if _, still := auth.LookupToken(cfg.Nodes[0].Password); !still {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the token still works after removing the member")
		}
	}
}
