package server

import (
	"encoding/json"
	"testing"
)

// The QR endpoint used to drop the split networks on the floor: the request
// type had no field for them, so "specific networks" could never be created
// from that path, no matter what the panel sent (#1357).
func TestWGPeerQRRequestCarriesTheSplitNetworks(t *testing.T) {
	body := `{"name":"portatil","admin":false,"routing":"split",` +
		`"networks":["192.168.1.0/24","10.0.0.0/8"]}`
	var req wgPeerQRRequest
	if err := json.Unmarshal([]byte(body), &req); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if req.Routing != "split" {
		t.Fatalf("routing = %q, want split", req.Routing)
	}
	if len(req.Networks) != 2 {
		t.Fatalf("networks = %v, want two entries", req.Networks)
	}
	if req.Networks[0] != "192.168.1.0/24" || req.Networks[1] != "10.0.0.0/8" {
		t.Fatalf("networks = %v, want the two sent", req.Networks)
	}
}

// The other two modes build their networks on the router, so the field stays
// absent and must not turn into an empty list that looks like a choice.
func TestWGPeerQRRequestWithoutNetworks(t *testing.T) {
	var req wgPeerQRRequest
	if err := json.Unmarshal([]byte(`{"name":"movil","routing":"full"}`), &req); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if req.Networks != nil {
		t.Fatalf("networks = %v, want nil", req.Networks)
	}
}
