package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"strings"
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

// The update is confirmed from this callback. A version that cannot open its
// port must not get that far, or the watchdog stands down with no panel up.
func TestListenAndServeAnnouncesOnlyAnOpenPort(t *testing.T) {
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer taken.Close()
	called := false
	if err := listenAndServe(&http.Server{Addr: taken.Addr().String()}, func() { called = true }); err == nil {
		t.Fatal("serving on a port in use did not fail")
	}
	if called {
		t.Fatal("announced as listening with the port in use")
	}

	srv := &http.Server{Addr: "127.0.0.1:0"}
	listening := make(chan struct{})
	done := make(chan error, 1)
	go func() { done <- listenAndServe(srv, func() { close(listening) }) }()
	select {
	case <-listening:
	case <-time.After(2 * time.Second):
		t.Fatal("never announced as listening")
	}
	_ = srv.Close()
	if err := <-done; !errors.Is(err, http.ErrServerClosed) {
		t.Fatal(err)
	}
}

// Everything main runs before it listens can end the process. Confirming the
// update there disarmed the watchdog for exactly those failures.
func TestMainConfirmsTheUpdateOnlyWhenListening(t *testing.T) {
	src, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(src), "modules.ConfirmSelfUpdate("); n != 1 {
		t.Fatalf("ConfirmSelfUpdate is called %d times, want once", n)
	}
	if !strings.Contains(string(src), "listenAndServe(srv, func() { modules.ConfirmSelfUpdate(version) })") {
		t.Fatal("the update is confirmed before the panel listens")
	}
}
