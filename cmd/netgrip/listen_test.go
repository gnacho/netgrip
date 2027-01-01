package main

import (
	"net"
	"testing"
)

// A version that cannot open the panel's port must not confirm its update:
// the watchdog is what rolls it back, and confirming calls it off (#1888).
func TestListenThenConfirmSkipsConfirmWhenThePortIsBusy(t *testing.T) {
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer busy.Close()

	confirmed := false
	ln, err := listenThenConfirm(busy.Addr().String(), func() { confirmed = true })
	if err == nil {
		ln.Close()
		t.Fatal("listening on a busy port succeeded")
	}
	if confirmed {
		t.Fatal("the update was confirmed although the port could not be opened")
	}
}

// With the port free, confirm runs once and only after the port is open: a
// connection made from inside confirm must be accepted by the listener.
func TestListenThenConfirmConfirmsOnceThePortIsOpen(t *testing.T) {
	probe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := probe.Addr().String()
	probe.Close()

	calls, reachable := 0, false
	ln, err := listenThenConfirm(addr, func() {
		calls++
		if c, err := net.Dial("tcp", addr); err == nil {
			reachable = true
			c.Close()
		}
	})
	if err != nil {
		t.Fatalf("listenThenConfirm: %v", err)
	}
	defer ln.Close()
	if calls != 1 {
		t.Fatalf("confirm ran %d times, want once", calls)
	}
	if !reachable {
		t.Fatal("confirm ran before the port was open")
	}
}
