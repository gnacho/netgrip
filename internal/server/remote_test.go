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

// remoteDo sends one request through the remote door. The body is not JSON on
// purpose: a route that gets past the door stops at its own decoder instead of
// changing anything on the machine that runs the test.
func remoteDo(h http.Handler, route, bearer string) *httptest.ResponseRecorder {
	method, target, _ := strings.Cut(route, " ")
	r := httptest.NewRequest(method, "http://router.example.com"+target, strings.NewReader("not json"))
	r.Header.Set("Authorization", "Bearer "+bearer)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

// VPN access and the services the router reports to are set up at home
// (#1692). The answer is checked by its text: a 403 can also come from the
// handler behind the door.
func TestRemoteKeepsVPNAndIntegrationsAtHome(t *testing.T) {
	s, h, token := remoteFixture(t)
	for family, routes := range map[string][]string{
		"wireguard": {
			"POST /api/wireguard", "POST /api/wireguard/endpoint", "POST /api/wireguard/peers",
			"POST /api/wireguard/peers/qr", "POST /api/wireguard/peers/delete", "POST /api/wireguard/peers/rename",
			"POST /api/wireguard/peers/routing", "POST /api/wireguard/peers/config", "POST /api/wireguard/peers/rotate",
		},
		"openvpn": {
			"POST /api/openvpn", "POST /api/openvpn/clients", "POST /api/openvpn/clients/delete", "POST /api/openvpn/host",
		},
		"webdav": {"POST /api/storage/webdav", "POST /api/storage/webdav/password"},
		"netpulse": {
			"POST /api/netpulse", "POST /api/netpulse/agent/restart",
			"POST /api/netpulse/discovery", "POST /api/netpulse/discovery/confirm",
		},
		"mqtt":         {"PUT /api/mqtt", "POST /api/mqtt/test"},
		"push-config":  {"POST /api/push-config", "POST /api/push-config/push"},
		"certificate":  {"POST /api/tls/import"},
		"fleet member": {"POST /api/fleet/address", "POST /api/fleet/certificate"},
		"tailscale":    {"POST /api/tailscale/server"},
	} {
		t.Run(family, func(t *testing.T) {
			for _, route := range routes {
				method, target, _ := strings.Cut(route, " ")
				if _, pattern := s.mux.Handler(httptest.NewRequest(method, target, nil)); pattern != route {
					t.Errorf("%s is served by %q: the table is out of date", route, pattern)
				}
				if w := remoteDo(h, route, token); w.Code != 403 || !strings.Contains(w.Body.String(), "not available from outside") {
					t.Errorf("%s = %d %s, want the door's 403", route, w.Code, strings.TrimSpace(w.Body.String()))
				}
			}
		})
	}
	for _, route := range []string{
		"GET /api/wireguard", "GET /api/openvpn", "GET /api/netpulse", "GET /api/mqtt", "GET /api/tls", "GET /api/storage",
	} {
		if w := remoteDo(h, route, token); w.Code == 403 {
			t.Errorf("%s = 403 %s, reading stays available", route, w.Body.String())
		}
	}
}

// The guest portal is set up at home (#1833). Turning the guest network on or
// off stays available, because the mobile app does it.
func TestRemoteKeepsTheGuestPortalAtHome(t *testing.T) {
	s, h, token := remoteFixture(t)
	for _, route := range []string{"POST /api/captiveportal", "POST /api/captiveportal/image"} {
		method, target, _ := strings.Cut(route, " ")
		if _, pattern := s.mux.Handler(httptest.NewRequest(method, target, nil)); pattern != route {
			t.Errorf("%s is served by %q: the table is out of date", route, pattern)
		}
		if w := remoteDo(h, route, token); w.Code != 403 || !strings.Contains(w.Body.String(), "not available from outside") {
			t.Errorf("%s = %d %s, want the door's 403", route, w.Code, strings.TrimSpace(w.Body.String()))
		}
	}
	if w := remoteDo(h, "GET /api/captiveportal", token); w.Code != 200 {
		t.Errorf("GET /api/captiveportal = %d %s, reading stays available", w.Code, w.Body.String())
	}
}

func TestRemoteRefusesFleetManagerTokens(t *testing.T) {
	_, h, _ := remoteFixture(t)
	fleet, err := auth.AddToken("fleet-manager-gw-a1b2c3", auth.RoleOwner)
	if err != nil {
		t.Fatal(err)
	}
	for _, route := range []string{"GET /api/version", "GET /api/tokens", "GET /api/cron"} {
		if w := remoteDo(h, route, fleet); w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "not available from outside") {
			t.Errorf("%s with a fleet manager token = %d %s, want the door's 403", route, w.Code, strings.TrimSpace(w.Body.String()))
		}
	}
}

// What the mobile app calls away from home. Only the rule is asked, because
// many of these act on the router.
func TestRemoteLeavesTheMobileAppItsRoutes(t *testing.T) {
	for _, route := range []string{
		"GET /api/wireguard", "GET /api/openvpn", "GET /api/storage", "GET /api/fleet",
		"GET /api/tokens", "POST /api/changes/undo", "POST /api/client-limits", "POST /api/client-limits/install",
		"POST /api/clients/block", "POST /api/clients/meta", "POST /api/clients/reserve", "POST /api/config/confirm",
		"POST /api/config/confirm/rollback", "POST /api/config/rollback", "DELETE /api/config/snapshot", "POST /api/config/snapshot",
		"POST /api/ddns/force", "POST /api/diagnostics", "POST /api/disk/clean", "POST /api/email",
		"POST /api/email/test", "DELETE /api/fleet", "POST /api/fleet", "POST /api/fleet/adopt",
		"POST /api/fleet/check", "POST /api/fleet/check-all", "POST /api/fleet/discovery-config", "POST /api/fleet/leave",
		"POST /api/fleet/reboot", "POST /api/fleet/update", "POST /api/guestwifi", "POST /api/iotwifi",
		"POST /api/ipv6", "POST /api/leds/edit", "POST /api/logout", "POST /api/mdns",
		"POST /api/ntfy", "POST /api/ntfy/test", "DELETE /api/parental", "POST /api/parental",
		"DELETE /api/quotas", "POST /api/quotas", "POST /api/reboot", "POST /api/remoteaccess",
		"POST /api/selfupdate", "PUT /api/selfupdate/schedule", "POST /api/sqm", "POST /api/sqm/test",
		"POST /api/storage/mount", "POST /api/storage/unmount", "POST /api/system/display-name", "POST /api/tailscale",
		"POST /api/telegram", "POST /api/telegram/test", "POST /api/time", "DELETE /api/tokens/phone",
		"POST /api/update", "POST /api/wifi", "POST /api/wifi/radio", "POST /api/wifischedule",
		"POST /api/wol",
	} {
		method, target, _ := strings.Cut(route, " ")
		if remoteBlocked(method, target) {
			t.Errorf("%s is blocked, and the mobile app uses it from outside", route)
		}
	}
}

// Revoking a token from outside is deliberate: it is how a lost phone is cut
// off while travelling. Creating one is not possible.
func TestRemoteCanRevokeALostPhone(t *testing.T) {
	_, h, token := remoteFixture(t)
	lost, err := auth.AddToken("lost", auth.RoleOwner)
	if err != nil {
		t.Fatal(err)
	}
	if w := remoteDo(h, "GET /api/version", lost); w.Code != 200 {
		t.Fatalf("the lost phone before = %d", w.Code)
	}
	if w := remoteDo(h, "DELETE /api/tokens/lost", token); w.Code != 204 {
		t.Fatalf("revoking from outside = %d %s", w.Code, w.Body.String())
	}
	if w := remoteDo(h, "GET /api/version", lost); w.Code != 401 {
		t.Errorf("the lost phone after = %d, want 401", w.Code)
	}
	if w := remoteDo(h, "POST /api/tokens", token); w.Code != 403 {
		t.Errorf("creating a token = %d, want 403", w.Code)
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
