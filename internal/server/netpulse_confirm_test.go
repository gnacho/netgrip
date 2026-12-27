package server

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gnacho/netgrip/internal/auth"
)

// Only an owner decides which NetPulse server the router reports to, and
// whether it looks for one (#1697).
func TestNetPulseDiscoveryIsForTheOwner(t *testing.T) {
	s, _, owner := remoteFixture(t)
	viewer, err := auth.AddToken("viewer", auth.RoleViewer)
	if err != nil {
		t.Fatal(err)
	}
	do := func(route, bearer, body string) int {
		method, target, _ := strings.Cut(route, " ")
		r := httptest.NewRequest(method, target, strings.NewReader(body))
		if bearer != "" {
			r.Header.Set("Authorization", "Bearer "+bearer)
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w.Code
	}
	for _, route := range []string{"POST /api/netpulse/discovery", "POST /api/netpulse/discovery/confirm"} {
		if got := do(route, "", "{}"); got != 401 {
			t.Errorf("%s without a session = %d, want 401", route, got)
		}
		if got := do(route, viewer, "{}"); got != 403 {
			t.Errorf("%s as viewer = %d, want 403", route, got)
		}
		if got := do(route, owner, "{}"); got != 400 {
			t.Errorf("%s as owner with an empty body = %d, want 400", route, got)
		}
	}
	if got := do("POST /api/netpulse/discovery/confirm", owner, `{"server":"http://192.0.2.10:3000"}`); got != 409 {
		t.Errorf("confirming a server that is not on offer = %d, want 409", got)
	}
}
