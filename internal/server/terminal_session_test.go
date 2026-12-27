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
	"testing"
	"time"

	"github.com/gnacho/netgrip/internal/auth"
	"github.com/gnacho/netgrip/internal/modules"
)

// terminalPanel is a panel on a real port in front of a stand-in ttyd that
// answers every line, with the login checked every few milliseconds.
type terminalPanel struct {
	*Server
	url, addr, auditFile string
}

func newTerminalPanel(t *testing.T) *terminalPanel {
	t.Helper()
	dir := t.TempDir()
	auditFile := filepath.Join(dir, "audit.json")
	t.Cleanup(modules.SetAuditPathForTest(auditFile))
	ln, err := net.Listen("unix", filepath.Join(dir, "ttyd.sock"))
	if err != nil {
		t.Fatal(err)
	}
	ttyd := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
		fmt.Fprint(conn, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n")
		for {
			line, err := rw.ReadString('\n')
			if err != nil {
				return
			}
			fmt.Fprintf(conn, "got %s", line)
		}
	})}
	go func() { _ = ttyd.Serve(ln) }()
	t.Cleanup(func() { ttyd.Close() })
	old := terminalProxyTargetFn
	terminalProxyTargetFn = ln.Addr().String
	t.Cleanup(func() { terminalProxyTargetFn = old })

	s := newTokenServer(t)
	s.terminalRecheck = 20 * time.Millisecond
	panel := httptest.NewServer(s)
	t.Cleanup(panel.Close)
	// Before the audit file goes: a session still open writes its last row.
	t.Cleanup(s.CloseTerminals)
	return &terminalPanel{s, panel.URL, panel.Listener.Addr().String(), auditFile}
}

type terminalClient struct {
	net.Conn
	r *bufio.Reader
}

// open upgrades to a WebSocket with the given headers.
func (p *terminalPanel) open(t *testing.T, headers map[string]string) *terminalClient {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, p.url+"/terminal/ws", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", "websocket")
	for name, value := range headers {
		req.Header.Set(name, value)
	}
	conn, err := net.Dial("tcp", p.addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	if err := req.Write(conn); err != nil {
		t.Fatal(err)
	}
	r := bufio.NewReader(conn)
	resp, err := http.ReadResponse(r, req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("the upgrade answered %d, want 101", resp.StatusCode)
	}
	return &terminalClient{conn, r}
}

func (c *terminalClient) echo(t *testing.T, text string) {
	t.Helper()
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := io.WriteString(c, text+"\n"); err != nil {
		t.Fatal(err)
	}
	if line, err := c.r.ReadString('\n'); err != nil || line != "got "+text+"\n" {
		t.Fatalf("from the shell: %q, %v", line, err)
	}
}

// closed reports whether the panel hung up within limit.
func (c *terminalClient) closed(limit time.Duration) bool {
	_ = c.SetDeadline(time.Now().Add(limit))
	_, err := c.r.ReadByte()
	netErr, ok := err.(net.Error)
	return err != nil && (!ok || !netErr.Timeout())
}

// rows waits for n audit rows and returns them oldest first.
func (p *terminalPanel) rows(t *testing.T, n int) []modules.AuditEntry {
	t.Helper()
	var list []modules.AuditEntry
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if list = modules.ListAudit(0); len(list) >= n {
			break
		}
	}
	if len(list) != n {
		t.Fatalf("audit rows = %+v, want %d", list, n)
	}
	for i, j := 0, len(list)-1; i < j; i, j = i+1, j-1 {
		list[i], list[j] = list[j], list[i]
	}
	return list
}

func sessionHeader(t *testing.T, s *Server, ttl time.Duration) (header, token string) {
	t.Helper()
	token, err := auth.NewSessionToken(ttl)
	if err != nil {
		t.Fatal(err)
	}
	return s.sessionCookieName() + "=" + token, token
}

func ownerToken(t *testing.T, name string) string {
	t.Helper()
	plain, err := auth.AddToken(name, auth.RoleOwner)
	if err != nil {
		t.Fatal(err)
	}
	return plain
}

// One row when the shell opens and one when it closes, with who and from
// where. What is typed stays out, and so does the page around the shell.
func TestATerminalSessionLeavesTwoAuditRows(t *testing.T) {
	for _, who := range []string{"owner", "laptop"} {
		t.Run(who, func(t *testing.T) {
			p := newTerminalPanel(t)
			headers := map[string]string{}
			if who == "owner" {
				headers["Cookie"], _ = sessionHeader(t, p.Server, 10*time.Minute)
			} else {
				headers["Authorization"] = "Bearer " + ownerToken(t, who)
			}
			if rec := doAs(t, p.Server, http.MethodGet, "/terminal/", "", ""); rec.Code != http.StatusOK {
				t.Fatalf("the page answered %d", rec.Code)
			}
			p.rows(t, 0)

			c := p.open(t, headers)
			c.echo(t, "hunter2")
			opened := p.rows(t, 1)[0]
			c.Close()
			closed := p.rows(t, 2)[1]

			for _, tc := range []struct {
				row    modules.AuditEntry
				method string
				status int
			}{{opened, "OPEN", http.StatusSwitchingProtocols}, {closed, "CLOSE", http.StatusOK}} {
				if tc.row.Time == 0 {
					t.Errorf("%s has no time", tc.method)
				}
				tc.row.Time = 0
				want := modules.AuditEntry{Subject: who, Method: tc.method, Path: "/terminal/ws", Status: tc.status, IP: "127.0.0.1"}
				if tc.row != want {
					t.Errorf("row = %+v, want %+v", tc.row, want)
				}
			}
			data, err := os.ReadFile(p.auditFile)
			if err != nil || strings.Contains(string(data), "hunter2") {
				t.Errorf("audit file: %v\n%s", err, data)
			}
		})
	}
}

// A shell lasts as long as the login that opened it, whichever way it ends.
func TestATerminalClosesWithItsLogin(t *testing.T) {
	bearer := func(t *testing.T, _ *terminalPanel) map[string]string {
		return map[string]string{"Authorization": "Bearer " + ownerToken(t, "laptop")}
	}
	cookie := func(t *testing.T, p *terminalPanel) map[string]string {
		header, _ := sessionHeader(t, p.Server, 10*time.Minute)
		return map[string]string{"Cookie": header}
	}
	for _, tc := range []struct {
		name  string
		login func(*testing.T, *terminalPanel) map[string]string
		end   func(*testing.T, *terminalPanel, map[string]string)
	}{
		{"token deleted in the panel", bearer, func(t *testing.T, p *terminalPanel, _ map[string]string) {
			if rec := doAs(t, p.Server, http.MethodDelete, "/api/tokens/laptop", "", ""); rec.Code != http.StatusNoContent {
				t.Fatalf("delete = %d", rec.Code)
			}
		}},
		{"token gone from the file", bearer, func(t *testing.T, _ *terminalPanel, _ map[string]string) {
			if err := os.WriteFile(auth.TokensPath(), []byte("[]\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{"token made read only", bearer, func(t *testing.T, _ *terminalPanel, _ map[string]string) {
			data, err := os.ReadFile(auth.TokensPath())
			if err != nil {
				t.Fatal(err)
			}
			data = []byte(strings.Replace(string(data), `"owner"`, `"viewer"`, 1))
			if err := os.WriteFile(auth.TokensPath(), data, 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{"logout", cookie, func(t *testing.T, p *terminalPanel, headers map[string]string) {
			req := httptest.NewRequest(http.MethodPost, "/api/logout", nil)
			req.Header.Set("Cookie", headers["Cookie"])
			rec := httptest.NewRecorder()
			p.ServeHTTP(rec, req)
			if rec.Code != http.StatusNoContent {
				t.Fatalf("logout = %d", rec.Code)
			}
		}},
		{"password changed", cookie, func(*testing.T, *terminalPanel, map[string]string) { auth.BumpEpoch() }},
		{"session expired", func(t *testing.T, p *terminalPanel) map[string]string {
			header, _ := sessionHeader(t, p.Server, time.Second)
			return map[string]string{"Cookie": header}
		}, func(*testing.T, *terminalPanel, map[string]string) {}},
		{"another login in the same request", func(t *testing.T, p *terminalPanel) map[string]string {
			return map[string]string{"Cookie": cookie(t, p)["Cookie"], "Authorization": bearer(t, p)["Authorization"]}
		}, func(*testing.T, *terminalPanel, map[string]string) { auth.BumpEpoch() }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newTerminalPanel(t)
			headers := tc.login(t, p)
			c := p.open(t, headers)
			c.echo(t, "hello")
			tc.end(t, p, headers)
			if !c.closed(4 * time.Second) {
				t.Fatal("the shell is still open")
			}
			// The hang-up reaches the client just before the row is written.
			var last modules.AuditEntry
			for end := time.Now().Add(3 * time.Second); last.Method != "CLOSE" && time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
				if rows := modules.ListAudit(1); len(rows) > 0 {
					last = rows[0]
				}
			}
			if last.Method != "CLOSE" || last.Status != http.StatusUnauthorized {
				t.Fatalf("last row = %+v, want a CLOSE with 401", last)
			}
		})
	}
}

func TestATerminalStaysOpenWhileItsLoginIsGood(t *testing.T) {
	p := newTerminalPanel(t)
	cookie, _ := sessionHeader(t, p.Server, 10*time.Minute)
	bySession := p.open(t, map[string]string{"Cookie": cookie})
	byToken := p.open(t, map[string]string{"Authorization": "Bearer " + ownerToken(t, "laptop")})
	ownerToken(t, "other")
	if err := auth.DeleteToken("other"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(10 * p.terminalRecheck)
	bySession.echo(t, "still here")
	byToken.echo(t, "me too")
}

// The process exits right after this returns, so the row has to be there.
func TestClosingTheTerminalsWaitsForTheirLastRow(t *testing.T) {
	p := newTerminalPanel(t)
	p.terminalRecheck = time.Hour
	cookie, _ := sessionHeader(t, p.Server, 10*time.Minute)
	c := p.open(t, map[string]string{"Cookie": cookie})
	c.echo(t, "hello")
	p.CloseTerminals()
	if rows := modules.ListAudit(0); len(rows) != 2 || rows[0].Method != "CLOSE" || rows[0].Status != http.StatusOK {
		t.Fatalf("rows = %+v, want an OPEN and a CLOSE", rows)
	}
	if !c.closed(time.Second) {
		t.Fatal("the shell is still open")
	}
}
