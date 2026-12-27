package main

import (
	"net/http"
	"testing"
)

// Anything that reaches the panel's port can open a connection before any
// login, so one that never finishes its headers, or that sits idle between
// requests, must not be held for as long as the other end likes. Those two
// limits and no others: one on the whole request or on the answer would cut
// package installs, fleet operations and the terminal's WebSocket, which
// legitimately run long.
func TestPanelServerBoundsHeadersAndIdleConnectionsOnly(t *testing.T) {
	panel := http.NewServeMux()
	srv := newPanelServer("127.0.0.1:8090", panel)

	if srv.Addr != "127.0.0.1:8090" || srv.Handler != http.Handler(panel) {
		t.Fatalf("serving %v on %q, want the panel on the address given", srv.Handler, srv.Addr)
	}
	if srv.ReadHeaderTimeout <= 0 {
		t.Errorf("ReadHeaderTimeout = %v: a connection with half a header is never closed", srv.ReadHeaderTimeout)
	}
	if srv.IdleTimeout <= 0 {
		t.Errorf("IdleTimeout = %v: an idle keep-alive connection is never closed", srv.IdleTimeout)
	}
	if srv.ReadTimeout != 0 || srv.WriteTimeout != 0 {
		t.Errorf("ReadTimeout = %v, WriteTimeout = %v: either would cut a request that legitimately runs long",
			srv.ReadTimeout, srv.WriteTimeout)
	}
}
