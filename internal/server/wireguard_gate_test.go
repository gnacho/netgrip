package server

import (
	"net/http"
	"testing"
)

// Two peers added at once picked the same section and the same address, and
// the second overwrote the first (#1672).
func TestWireGuardWritesTakeTheGate(t *testing.T) {
	shortApplyGateWait(t)
	s := newTokenServer(t)
	t.Cleanup(holdApplyGate(t, s))
	for _, path := range []string{"", "/peers", "/peers/qr", "/peers/delete", "/peers/rename", "/peers/routing", "/peers/rotate"} {
		rec := doAs(t, s, http.MethodPost, "/api/wireguard"+path, "{", "")
		wantGateRefusal(t, rec.Code, rec.Body.String())
	}
}
