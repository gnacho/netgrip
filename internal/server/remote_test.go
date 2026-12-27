package server

import (
	"bytes"
	"crypto/tls"
	"encoding/binary"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gnacho/netgrip/internal/auth"
)

func proxyV2(ip string, port int) []byte {
	b := append([]byte(proxyV2Signature), 0x21, 0x11, 0, 12)
	b = append(append(b, net.ParseIP(ip).To4()...), 127, 0, 0, 1)
	b = binary.BigEndian.AppendUint16(b, uint16(port))
	return binary.BigEndian.AppendUint16(b, 443)
}

func TestReadProxyV2(t *testing.T) {
	r := bytes.NewReader(append(proxyV2("203.0.113.9", 4242), "rest"...))
	addr, err := readProxyV2(r)
	if err != nil || addr.String() != "203.0.113.9:4242" {
		t.Fatalf("addr = %v, err = %v", addr, err)
	}
	if rest, _ := io.ReadAll(r); string(rest) != "rest" {
		t.Fatalf("the header took %q of the client's data", rest)
	}
	local := proxyV2("203.0.113.9", 1)
	local[12] = 0x20
	short := proxyV2("203.0.113.9", 1)
	short[15] = 4
	for name, in := range map[string][]byte{
		"none": []byte("GET / HTTP/1.1\r\nHost: x\r\n\r\n"), "v1": []byte("PROXY TCP4 203.0.113.9 127.0.0.1 1 2\r\n"),
		"local": local, "short": short, "cut": proxyV2("203.0.113.9", 1)[:20],
	} {
		if _, err := readProxyV2(bytes.NewReader(in)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func remoteFixture(t *testing.T) (*Server, http.Handler, string) {
	t.Helper()
	dir := t.TempDir()
	auth.SecretPathForTest(t, dir)
	t.Cleanup(auth.SetTokensPathForTest(filepath.Join(dir, "tokens")))
	token, err := auth.AddToken("phone", auth.RoleOwner)
	if err != nil {
		t.Fatal(err)
	}
	s := New("http://127.0.0.1/ubus", "test", true, "", 443)
	return s, s.remoteHandler(), token
}

func TestRemoteAcceptsOnlyTokensAndOnlyWhatIsNotACredential(t *testing.T) {
	s, h, token := remoteFixture(t)
	do := func(method, target, bearer string, cookie *http.Cookie) int {
		r := httptest.NewRequest(method, target, strings.NewReader("{}"))
		if bearer != "" {
			r.Header.Set("Authorization", "Bearer "+bearer)
		}
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	session, err := auth.NewSessionToken(1 << 40)
	if err != nil {
		t.Fatal(err)
	}
	if got := do("GET", "/api/version", token, nil); got != 200 {
		t.Errorf("version with a token = %d", got)
	}
	if got := do("GET", "/api/cron", token, nil); got != 200 {
		t.Errorf("reading the crontab = %d", got)
	}
	if got := do("GET", "/api/version", "", s.sessionCookieFor(session, 60)); got != 401 {
		t.Errorf("a session cookie from outside = %d", got)
	}
	if got := do("POST", "/api/login", "", nil); got != 401 {
		t.Errorf("login = %d", got)
	}
	if got := do("GET", "/", "", nil); got != 401 {
		t.Errorf("the page = %d", got)
	}
	for _, route := range []string{
		"POST /api/login", "POST /api/password", "POST /api/tokens", "GET /terminal/", "GET /terminal/ws", "POST /api/terminal", "POST /mcp",
		"GET /api/mcp", "GET /api/executor/token", "POST /api/executor/apply", "GET /api/tls/export", "GET /api/wifi/key",
		"GET /api/config/snapshot/export", "GET /api/push-config", "POST /api/fleet/pair", "POST /api/fleet/read-token",
		"POST /api/remote-tunnel", "DELETE /api/remote-tunnel", "GET //api/executor/token", "GET /api/x/../executor/token", "GET /",
		"POST /api/pair", "POST /api/cron", "POST /api/cron/delete",
	} {
		method, target, _ := strings.Cut(route, " ")
		if got := do(method, "http://router.example.com"+target, token, nil); got != 403 {
			t.Errorf("%s = %d, want 403", route, got)
		}
	}
}

func TestRemoteThrottleIsPerSender(t *testing.T) {
	_, h, token := remoteFixture(t)
	do := func(ip, bearer string) int {
		r := httptest.NewRequest("GET", "/api/version", nil)
		r.RemoteAddr = ip + ":1000"
		r.Header.Set("Authorization", "Bearer "+bearer)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	last := 0
	for range loginFreeAttempts + 2 {
		last = do("203.0.113.9", "guess")
	}
	if last != 429 {
		t.Errorf("a sender guessing tokens = %d, want 429", last)
	}
	if got := do("198.51.100.7", token); got != 200 {
		t.Errorf("the owner, from another address = %d", got)
	}
}

// The whole door: TLS behind the header, the sender's address in the log, and
// nothing for a connection without the header.
func TestRemoteDoor(t *testing.T) {
	s, _, token := remoteFixture(t)
	ts := httptest.NewUnstartedServer(nil)
	ts.StartTLS()
	cfg := &tls.Config{Certificates: ts.TLS.Certificates}
	ts.Close()
	port, closeDoor, err := s.openRemoteDoor(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer closeDoor()
	ask := func(header []byte) (string, error) {
		c, err := net.DialTCP("tcp", nil, &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port})
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		c.Write(header)
		tc := tls.Client(c, &tls.Config{InsecureSkipVerify: true})
		if err := tc.Handshake(); err != nil {
			return "", err
		}
		io.WriteString(tc, "GET /api/version HTTP/1.1\r\nHost: x\r\nConnection: close\r\nAuthorization: Bearer "+token+"\r\n\r\n")
		b, err := io.ReadAll(tc)
		return string(b), err
	}
	if got, err := ask(proxyV2("203.0.113.9", 4242)); err != nil || !strings.HasPrefix(got, "HTTP/1.1 200") {
		t.Errorf("answer = %q, err = %v", got, err)
	}
	if _, err := ask(nil); err == nil {
		t.Error("a connection without the header was served")
	}
}
