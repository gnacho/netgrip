// relay.go - a fleet manager reached through its remote tunnel forwards
// requests to the members of its fleet (#1557).
//
// Only the manager has a public address. An access point behind it has none,
// so the app asks the manager: /api/fleet/relay/<node id>/api/... arrives
// through the remote door, and the manager sends /api/relayed/api/... to the
// node over the LAN. The node then applies the rules of its own remote door:
// to the member, the request still comes from outside.
package server

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"net"
	"net/http"
	"net/http/httputil"
	"path"
	"strings"
	"time"

	"github.com/gnacho/netgrip/internal/modules"
)

const (
	relayPrefix   = "/api/fleet/relay/"
	relayedPrefix = "/api/relayed"
	// relayHeader is what a member that understands relayed requests puts
	// on every answer to them. An older member answers /api/relayed/ with a
	// 404 and no side effect, and the missing header tells the manager why.
	relayHeader = "X-NetGrip-Relay"
	// The app's credential for the node, and the SHA-256 of the node's
	// certificate it expects. Neither goes further than the manager.
	nodeTokenHeader = "X-NetGrip-Node-Token"
	nodePinHeader   = "X-NetGrip-Node-Pin"
)

var (
	errRelayOutdated = errors.New("the node does not understand relayed requests")
	errRelayPin      = errors.New("the node certificate does not match the pin")
)

// relayLoop refuses an inner path that would relay again: one hop is all a
// relay is for, and a chain of them could bounce between two nodes.
func relayLoop(p string) bool {
	return strings.HasPrefix(p, relayPrefix) || p == relayedPrefix || strings.HasPrefix(p, relayedPrefix+"/")
}

// handleFleetRelay is the manager's side. Reached only through the remote
// door: inside the LAN the app talks to the node itself, and a relay there
// would only be a way around the node's own checks.
func (s *Server) handleFleetRelay(w http.ResponseWriter, r *http.Request) {
	if !isRemote(r) {
		http.NotFound(w, r)
		return
	}
	id, rest, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, relayPrefix), "/")
	inner := "/" + rest
	if id == "" || !strings.HasPrefix(inner, "/api/") || inner != path.Clean(inner) ||
		remoteBlocked(r.Method, inner) || relayLoop(inner) {
		writeError(w, http.StatusForbidden, "not available from outside: connect at home to do this")
		return
	}
	node, ok := fleetNodeByID(id)
	if !ok {
		writeProblem(w, http.StatusNotFound, "this router is not in the fleet", "node_unknown")
		return
	}
	host := relayHost(node.Address)
	if host == "" {
		writeProblem(w, http.StatusBadGateway, "the fleet has no address for this router", "node_unreachable")
		return
	}
	token := strings.TrimSpace(r.Header.Get(nodeTokenHeader))
	if token == "" {
		writeProblem(w, http.StatusUnauthorized, "a token of the router is required", "node_token_required")
		return
	}
	pin, ok := normalizePin(r.Header.Get(nodePinHeader))
	if !ok {
		writeProblem(w, http.StatusBadRequest, "the certificate pin is not a SHA-256", "node_pin_invalid")
		return
	}
	if pin == "" {
		pin = storedPin(node)
	}
	proxy := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL.Scheme = "https"
			pr.Out.URL.Host = host
			pr.Out.URL.Path = relayedPrefix + inner
			pr.Out.URL.RawPath = ""
			pr.Out.Host = host
			for _, h := range []string{"Cookie", nodeTokenHeader, nodePinHeader, "Origin", "Referer"} {
				pr.Out.Header.Del(h)
			}
			// The manager's own token stops here.
			pr.Out.Header.Set("Authorization", "Bearer "+token)
		},
		Transport:     relayTransport(pin),
		FlushInterval: -1,
		ModifyResponse: func(resp *http.Response) error {
			if resp.Header.Get(relayHeader) != "1" {
				resp.Body.Close()
				return errRelayOutdated
			}
			resp.Header.Del("Set-Cookie")
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			switch {
			case errors.Is(err, errRelayOutdated):
				writeProblem(w, http.StatusBadGateway, "update this router to reach it from outside", "node_outdated")
			case errors.Is(err, errRelayPin):
				writeProblem(w, http.StatusBadGateway, "the router answered with another certificate", "node_certificate_mismatch")
			case errors.Is(err, context.Canceled):
				// The app went away; nobody reads the answer.
			default:
				writeProblem(w, http.StatusBadGateway, "the router does not answer", "node_unreachable")
			}
		},
	}
	proxy.ServeHTTP(w, r)
}

// handleRelayed is the member's side: what a manager forwards meets the
// rules of this node's own remote door. A client on the LAN that calls it
// directly only gets less than it already had.
func (s *Server) handleRelayed(w http.ResponseWriter, r *http.Request) {
	w.Header().Set(relayHeader, "1")
	inner := strings.TrimPrefix(r.URL.Path, relayedPrefix)
	if relayLoop(inner) {
		writeError(w, http.StatusForbidden, "not available from outside: connect at home to do this")
		return
	}
	r2 := r.Clone(r.Context())
	r2.URL.Path = inner
	r2.URL.RawPath = ""
	r2.RequestURI = ""
	s.serveRemote(w, r2, s.relayed)
}

func fleetNodeByID(id string) (modules.FleetNode, bool) {
	cfg, err := modules.LoadFleetConfig()
	if err != nil {
		return modules.FleetNode{}, false
	}
	for _, n := range cfg.Nodes {
		if n.ID == id {
			return n, true
		}
	}
	return modules.FleetNode{}, false
}

// relayHost is the node's address as host[:port], without scheme or path.
func relayHost(address string) string {
	a := strings.TrimSpace(address)
	a = strings.TrimPrefix(strings.TrimPrefix(a, "https://"), "http://")
	a, _, _ = strings.Cut(a, "/")
	return a
}

// normalizePin accepts the fingerprint as the panel shows it (AB:CD:...) or
// as plain hex. Empty is valid: the app may not know the node's certificate.
func normalizePin(v string) (string, bool) {
	v = strings.ToLower(strings.ReplaceAll(strings.TrimSpace(v), ":", ""))
	if v == "" {
		return "", true
	}
	if b, err := hex.DecodeString(v); err != nil || len(b) != sha256.Size {
		return "", false
	}
	return v, true
}

// storedPin is the certificate the manager remembers for the node (#1737), for
// an app that sends none. A node saved with http:// has nothing to compare.
func storedPin(node modules.FleetNode) string {
	if strings.HasPrefix(strings.TrimSpace(node.Address), "http://") {
		return ""
	}
	pin, _ := normalizePin(node.CertSHA256)
	return pin
}

// relayTransport talks to the node over HTTPS. The node's certificate is
// self-signed, as everywhere in the fleet; with a pin, from the app or stored
// by the manager, it must be exactly that one. Without any the relay trusts
// the LAN.
func relayTransport(pin string) http.RoundTripper {
	return &http.Transport{
		DialContext:           (&net.Dialer{Timeout: 5 * time.Second}).DialContext,
		TLSHandshakeTimeout:   5 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
		DisableKeepAlives:     true,
		TLSClientConfig: &tls.Config{
			InsecureSkipVerify: true, // self-signed by design; the pin below is the check
			VerifyConnection: func(cs tls.ConnectionState) error {
				if pin == "" {
					return nil
				}
				if len(cs.PeerCertificates) == 0 {
					return errRelayPin
				}
				sum := sha256.Sum256(cs.PeerCertificates[0].Raw)
				if hex.EncodeToString(sum[:]) != pin {
					return errRelayPin
				}
				return nil
			},
		},
	}
}
