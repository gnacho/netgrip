package server

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gnacho/netgrip/internal/auth"
	"github.com/gnacho/netgrip/internal/modules"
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

// The page is only half of the terminal: the shell itself travels over a
// WebSocket, and a recorder cannot be hijacked, so this one needs a real
// server and a real socket on both sides of the proxy.
func TestTheTerminalUpgradesForTheOwnerOnly(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "ttyd.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	var reached atomic.Int32
	ttyd := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached.Add(1)
		if !isWebSocketUpgrade(r) {
			fmt.Fprint(w, "ttyd page")
			return
		}
		conn, rw, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Errorf("ttyd hijack: %v", err)
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
		fmt.Fprint(conn, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\nlogin:\n")
		line, err := rw.ReadString('\n')
		if err != nil {
			t.Errorf("ttyd read: %v", err)
			return
		}
		fmt.Fprintf(conn, "got %s", line)
	})}
	go func() { _ = ttyd.Serve(ln) }()
	defer ttyd.Close()

	old := terminalProxyTargetFn
	terminalProxyTargetFn = func() string { return sock }
	t.Cleanup(func() { terminalProxyTargetFn = old })

	t.Cleanup(modules.SetAuditPathForTest(filepath.Join(t.TempDir(), "audit.json")))
	s := newTokenServer(t)
	t.Cleanup(s.CloseTerminals)
	owner, err := auth.AddToken("laptop", auth.RoleOwner)
	if err != nil {
		t.Fatal(err)
	}
	viewer, err := auth.AddToken("phone", auth.RoleViewer)
	if err != nil {
		t.Fatal(err)
	}
	session, err := auth.NewSessionToken(10 * time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	panel := httptest.NewServer(s)
	defer panel.Close()

	for _, tc := range []struct {
		name, header, value string
		want                int
	}{
		{"owner session", "Cookie", s.sessionCookieFor(session, 3600).String(), http.StatusSwitchingProtocols},
		{"owner token", "Authorization", "Bearer " + owner, http.StatusSwitchingProtocols},
		{"viewer token", "Authorization", "Bearer " + viewer, http.StatusForbidden},
		{"anonymous", "", "", http.StatusUnauthorized},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := reached.Load()
			req, err := http.NewRequest(http.MethodGet, panel.URL+"/terminal/ws", nil)
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Connection", "Upgrade")
			req.Header.Set("Upgrade", "websocket")
			req.Header.Set("Origin", panel.URL)
			if tc.header != "" {
				value, _, _ := strings.Cut(tc.value, ";")
				req.Header.Set(tc.header, value)
			}
			conn, err := net.Dial("tcp", panel.Listener.Addr().String())
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
			if err := req.Write(conn); err != nil {
				t.Fatal(err)
			}
			br := bufio.NewReader(conn)
			resp, err := http.ReadResponse(br, req)
			if err != nil {
				t.Fatal(err)
			}
			if resp.StatusCode != tc.want {
				body, _ := io.ReadAll(io.LimitReader(resp.Body, 200))
				t.Fatalf("the upgrade answered %d %q, want %d", resp.StatusCode, body, tc.want)
			}
			if tc.want != http.StatusSwitchingProtocols {
				if reached.Load() != before {
					t.Fatal("a refused request reached the shell")
				}
				return
			}
			if line, err := br.ReadString('\n'); err != nil || line != "login:\n" {
				t.Fatalf("from the shell: %q, %v", line, err)
			}
			if _, err := io.WriteString(conn, "root\n"); err != nil {
				t.Fatal(err)
			}
			if line, err := br.ReadString('\n'); err != nil || line != "got root\n" {
				t.Fatalf("back from the shell: %q, %v", line, err)
			}
		})
	}

	if rec := doAs(t, s, http.MethodGet, "/terminal/", "", viewer); rec.Code != http.StatusForbidden {
		t.Errorf("the page answered a viewer %d, want 403", rec.Code)
	}
}

// The proxy makes a Transport per request; without closing the connection
// ttyd would keep an idle socket open for each page load (#1681).
func TestTheTerminalProxyLeavesNoIdleConnection(t *testing.T) {
	dir := t.TempDir()
	sock := filepath.Join(dir, "ttyd.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	var closed atomic.Bool
	var conns atomic.Int32
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		closed.Store(r.Close)
		conns.Add(1)
		fmt.Fprint(w, "ok")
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
	if !closed.Load() {
		t.Fatal("the proxy kept the connection to ttyd alive after the request")
	}
}
