// remote.go - the door for the requests that come from the Internet through
// the reverse proxy (#1544).
//
// It is a listener of its own, on loopback and only while remote access is on,
// and not the panel's port with a rule on top: what arrives here is known to
// come from outside, whatever its headers say.
package server

import (
	"context"
	"crypto/tls"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/gnacho/netgrip/internal/auth"
	"github.com/gnacho/netgrip/internal/modules"
)

// remoteMaxConns bounds what an outsider can hold open on a small router.
const remoteMaxConns = 64

// StartRemoteAccess lets the tunnel open its door. certs is the pair the panel
// serves, nil when the panel is on plain HTTP: the door has TLS regardless.
func (s *Server) StartRemoteAccess(certs *CertReloader) {
	modules.StartRemoteTunnel(func() (int, func(), error) {
		if certs == nil {
			var err error
			if certs, _, err = OpenCertificate("", ""); err != nil {
				return 0, nil, fmt.Errorf("no usable certificate: %w", err)
			}
		}
		return s.openRemoteDoor(certs.TLSConfig())
	})
}

func (s *Server) openRemoteDoor(cfg *tls.Config) (int, func(), error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, nil, err
	}
	srv := &http.Server{
		Handler:           s.remoteHandler(),
		TLSConfig:         cfg,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       time.Minute,
		// Anyone can open a connection here and send nonsense: it must not
		// fill the log.
		ErrorLog: log.New(io.Discard, "", 0),
	}
	go func() {
		if err := srv.ServeTLS(newProxyListener(l, remoteMaxConns), "", ""); !errors.Is(err, http.ErrServerClosed) {
			log.Printf("remote access: %v", err)
		}
	}()
	return l.Addr().(*net.TCPAddr).Port, func() { srv.Close() }, nil
}

// remoteBlocked are the routes that stay at home even with an owner's token:
// the ones that give out or change credentials, and the ones that run
// commands. A phone that is lost can then be revoked, and that is the end of
// it.
//
// VPN access and the services the router reports to are set up at home too
// (#1692). Their status can still be read, and the mobile app does. The guest
// portal follows the same rule (#1833). Turning Tailscale on or off stays
// available because the mobile app does it; changing its login server does not.
//
// DELETE /api/tokens/<name> is not here on purpose: revoking from outside is
// how a lost phone is cut off while travelling.
func remoteBlocked(method, p string) bool {
	under := func(prefixes ...string) bool {
		for _, prefix := range prefixes {
			if p == prefix || strings.HasPrefix(p, prefix+"/") {
				return true
			}
		}
		return false
	}
	if under("/api/login", "/api/password", "/api/pair", "/api/terminal", "/api/executor", "/api/mcp",
		"/api/fleet/pair", "/api/fleet/claim", "/api/fleet/handover", "/api/fleet/takeover") {
		return true
	}
	read := method == http.MethodGet || method == http.MethodHead
	return !read && (p == "/api/tokens" || strings.HasPrefix(p, "/api/remote-tunnel") ||
		under("/api/cron", "/api/wireguard", "/api/openvpn", "/api/storage/webdav", "/api/netpulse",
			"/api/mqtt", "/api/push-config", "/api/tls/import", "/api/fleet/address", "/api/fleet/certificate",
			"/api/captiveportal", "/api/tailscale/server"))
}

// remoteHandler lets through API requests with a valid token, and nothing
// else: no login page, because its password is the router's root password.
func (s *Server) remoteHandler() http.Handler {
	guesses := newLoginThrottle()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.serveRemote(w, r, guesses)
	})
}

// serveRemote applies the rules of the remote door and hands what passes to
// the panel marked as remote. The relayed route (#1557) uses it too, so a
// request that a fleet manager forwards from the Internet meets on the member
// exactly what it would meet on the member's own door.
func (s *Server) serveRemote(w http.ResponseWriter, r *http.Request, guesses *loginThrottle) {
	// The session cookie belongs to the panel at home, and the
	// forwarding headers are whatever the sender wrote.
	for _, h := range []string{"Cookie", "Forwarded", "X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto", "X-Real-Ip"} {
		r.Header.Del(h)
	}
	addr := clientAddr(r)
	if wait := guesses.retryAfter(addr); wait > 0 {
		writeError(w, http.StatusTooManyRequests, "too many attempts, try again later")
		return
	}
	plain, bearer := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	tok, ok := auth.LookupToken(strings.TrimSpace(plain))
	if !bearer || !ok {
		if bearer {
			if wait := guesses.failed(addr); wait > 0 {
				log.Printf("remote access: unknown token from %s, throttled for %s", addr, wait)
			}
		}
		writeError(w, http.StatusUnauthorized, "a paired device is required")
		return
	}
	guesses.succeeded(addr)
	if modules.IsFleetManagerTokenName(tok.Name) {
		writeError(w, http.StatusForbidden, "not available from outside: connect at home to do this")
		return
	}
	p := r.URL.Path
	if !strings.HasPrefix(p, "/api/") || p != path.Clean(p) || remoteBlocked(r.Method, p) {
		writeError(w, http.StatusForbidden, "not available from outside: connect at home to do this")
		return
	}
	s.mux.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), remoteKey{}, true)))
}

type remoteKey struct{}

func isRemote(r *http.Request) bool { return r.Context().Value(remoteKey{}) != nil }

// proxyListener takes the PROXY protocol v2 header frpc puts before each
// connection, and drops the ones without it: without the sender's address the
// throttle and the audit would see everybody as 127.0.0.1.
type proxyListener struct {
	net.Listener
	slots chan struct{}
}

func newProxyListener(l net.Listener, limit int) net.Listener {
	return &proxyListener{l, make(chan struct{}, limit)}
}

func (l *proxyListener) Accept() (net.Conn, error) {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		select {
		case l.slots <- struct{}{}:
			return &proxyConn{Conn: c, release: func() { <-l.slots }}, nil
		default:
			c.Close()
		}
	}
}

// proxyConn reads the header on first use, which is in the connection's own
// goroutine: a silent sender does not hold the listener.
type proxyConn struct {
	net.Conn
	header  sync.Once
	from    net.Addr
	err     error
	closing sync.Once
	release func()
}

func (c *proxyConn) readHeader() {
	c.header.Do(func() {
		c.Conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		c.from, c.err = readProxyV2(c.Conn)
		c.Conn.SetReadDeadline(time.Time{})
	})
}

func (c *proxyConn) Read(b []byte) (int, error) {
	c.readHeader()
	if c.err != nil {
		return 0, c.err
	}
	return c.Conn.Read(b)
}

func (c *proxyConn) RemoteAddr() net.Addr {
	c.readHeader()
	if c.err != nil {
		return c.Conn.RemoteAddr()
	}
	return c.from
}

func (c *proxyConn) Close() error {
	c.closing.Do(c.release)
	return c.Conn.Close()
}

const proxyV2Signature = "\r\n\r\n\x00\r\nQUIT\n"

// readProxyV2 reads exactly the header: the byte after it is the client's.
func readProxyV2(r io.Reader) (net.Addr, error) {
	var head [16]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return nil, err
	}
	if string(head[:12]) != proxyV2Signature {
		return nil, errors.New("no PROXY v2 header")
	}
	size := int(binary.BigEndian.Uint16(head[14:]))
	ipLen := map[byte]int{0x11: 4, 0x21: 16}[head[13]] // TCP over IPv4, IPv6
	if head[12] != 0x21 || ipLen == 0 || size < 2*ipLen+4 || size > 1024 {
		return nil, errors.New("unsupported PROXY v2 header")
	}
	body := make([]byte, size)
	if _, err := io.ReadFull(r, body); err != nil {
		return nil, err
	}
	return &net.TCPAddr{IP: net.IP(body[:ipLen]), Port: int(binary.BigEndian.Uint16(body[2*ipLen:]))}, nil
}

func (s *Server) handleRemoteTunnelGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.ProbeRemoteTunnel())
}

func (s *Server) handleRemoteTunnelSet(w http.ResponseWriter, r *http.Request) {
	var req modules.RemoteTunnelConfig
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	probe, err := modules.SetRemoteTunnel(req)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, probe)
}

func (s *Server) handleRemoteTunnelDelete(w http.ResponseWriter, _ *http.Request) {
	probe, err := modules.DeleteRemoteTunnel()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, probe)
}

func (s *Server) handleRemoteTunnelInstall(w http.ResponseWriter, _ *http.Request) {
	job, err := modules.StartRemoteTunnelInstall()
	if err != nil {
		writePackageError(w, err)
		return
	}
	writeJSON(w, map[string]any{"job": job})
}
