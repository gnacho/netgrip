package server

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// TestTheTerminalIsProxiedOverTheSocket covers the half of #1333 that could
// break silently: the shell no longer listens on TCP, so the proxy has to
// dial a unix socket. If it did not, the page would be a 502 with the fix
// looking fine in the module's own tests.
func TestTheTerminalIsProxiedOverTheSocket(t *testing.T) {
	dir := t.TempDir()
	sock := filepath.Join(dir, "ttyd.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The credentials are gone, so the shell must be reachable without
		// any Authorization header reaching it.
		if _, _, ok := r.BasicAuth(); ok {
			fmt.Fprint(w, "unexpected credentials")
			return
		}
		fmt.Fprintf(w, "ttyd saw %s", r.URL.Path)
	})}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()

	old := terminalProxyTargetFn
	terminalProxyTargetFn = func() string { return sock }
	t.Cleanup(func() { terminalProxyTargetFn = old })

	s := newTokenServer(t)
	rec := doAs(t, s, http.MethodGet, "/terminal/", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("the terminal answered %d: %s", rec.Code, rec.Body.String())
	}
	if got := rec.Body.String(); got != "ttyd saw /terminal/" {
		t.Fatalf("the shell answered %q", got)
	}
}

// With no shell running there is nothing to dial, and the panel says so
// instead of hanging on a socket that is not there.
func TestTheTerminalIsNotProxiedWhenItIsNotRunning(t *testing.T) {
	old := terminalProxyTargetFn
	terminalProxyTargetFn = func() string { return "" }
	t.Cleanup(func() { terminalProxyTargetFn = old })

	s := newTokenServer(t)
	rec := doAs(t, s, http.MethodGet, "/terminal/", "", "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("answered %d, want 404", rec.Code)
	}
}

// And it is behind the session like every other route: an anonymous request
// must not reach a root shell.
func TestTheTerminalNeedsASession(t *testing.T) {
	dir := t.TempDir()
	sock := filepath.Join(dir, "ttyd.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	reached := false
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		reached = true
		fmt.Fprint(w, "shell")
	})}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()

	old := terminalProxyTargetFn
	terminalProxyTargetFn = func() string { return sock }
	t.Cleanup(func() { terminalProxyTargetFn = old })

	s := newTokenServer(t)
	req := httptest.NewRequest(http.MethodGet, "/terminal/", nil)
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("an anonymous request answered %d, want 401", rec.Code)
	}
	if reached {
		t.Fatal("an anonymous request reached the shell")
	}
	_ = os.Remove(sock)
}
