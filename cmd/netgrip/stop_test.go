package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"testing"
	"time"
)

// An event stream left open must not keep the panel alive after SIGTERM.
func TestServeUntilStopsWithAnOpenStream(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	})}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	terminalsClosed := false
	go func() {
		done <- serveUntil(ctx, srv, func() error { return srv.Serve(ln) }, func() { terminalsClosed = true })
	}()
	res, err := http.Get("http://" + ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("a requested stop is not a failure: %v", err)
		}
		if !terminalsClosed {
			t.Fatal("the web terminal outlives the panel")
		}
	case <-time.After(stopGrace + 2*time.Second):
		t.Fatal("still running after the stop")
	}
}

func TestServeUntilReportsAPortInUse(t *testing.T) {
	want := errors.New("address already in use")
	if err := serveUntil(context.Background(), &http.Server{}, func() error { return want }, func() {}); err != want {
		t.Fatal(err)
	}
}
