package server

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/gnacho/netgrip/internal/auth"
	"github.com/gnacho/netgrip/internal/modules"
)

// fakeNode stands for a fleet member: it records what reached it and
// answers as a member that understands relayed requests, unless outdated.
type fakeNode struct {
	mu       sync.Mutex
	outdated bool
	got      *http.Request
	body     string
}

func (n *fakeNode) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	n.mu.Lock()
	n.got, n.body = r.Clone(r.Context()), string(b)
	outdated := n.outdated
	n.mu.Unlock()
	if outdated {
		http.NotFound(w, r)
		return
	}
	w.Header().Set(relayHeader, "1")
	http.SetCookie(w, &http.Cookie{Name: "__Secure-netgrip_session", Value: "node"})
	w.Header().Set("Content-Type", "application/json")
	w.Write([]byte(`{"ok":true}`))
}

func relayFixture(t *testing.T) (http.Handler, string, *fakeNode, string) {
	t.Helper()
	_, door, token := remoteFixture(t)
	node := &fakeNode{}
	ts := httptest.NewTLSServer(node)
	t.Cleanup(ts.Close)
	cfg := modules.FleetConfig{Nodes: []modules.FleetNode{{ID: "ap", Name: "ap", Address: strings.TrimPrefix(ts.URL, "https://")}}}
	data, _ := json.Marshal(cfg)
	p := filepath.Join(t.TempDir(), "fleet.json")
	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(modules.SetFleetConfigPathForTest(p))
	sum := sha256.Sum256(ts.Certificate().Raw)
	return door, token, node, hex.EncodeToString(sum[:])
}

type relayCall struct {
	method, target, bearer, nodeToken, pin string
}

func (c relayCall) do(h http.Handler) *httptest.ResponseRecorder {
	method := c.method
	if method == "" {
		method = http.MethodGet
	}
	r := httptest.NewRequest(method, c.target, strings.NewReader(`{"x":1}`))
	if c.bearer != "" {
		r.Header.Set("Authorization", "Bearer "+c.bearer)
	}
	if c.nodeToken != "" {
		r.Header.Set(nodeTokenHeader, c.nodeToken)
	}
	if c.pin != "" {
		r.Header.Set(nodePinHeader, c.pin)
	}
	r.AddCookie(&http.Cookie{Name: "__Secure-netgrip_session", Value: "phone"})
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func problemOf(w *httptest.ResponseRecorder) string {
	var body struct {
		Problem string `json:"problem"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &body)
	return body.Problem
}

func TestRelayForwardsToTheMemberWithTheNodeTokenOnly(t *testing.T) {
	door, token, node, pin := relayFixture(t)

	w := relayCall{method: "POST", target: "/api/fleet/relay/ap/api/wifi?radio=1", bearer: token, nodeToken: "ngt_node", pin: strings.ToUpper(pin)}.do(door)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"ok":true`) {
		t.Fatalf("relay = %d %s", w.Code, w.Body.String())
	}
	if c := w.Header().Get("Set-Cookie"); c != "" {
		t.Errorf("the node's cookie reached the app: %q", c)
	}
	got := node.got
	if got.URL.Path != "/api/relayed/api/wifi" || got.URL.RawQuery != "radio=1" || got.Method != "POST" || node.body != `{"x":1}` {
		t.Errorf("node got %s %s?%s body %q", got.Method, got.URL.Path, got.URL.RawQuery, node.body)
	}
	if a := got.Header.Get("Authorization"); a != "Bearer ngt_node" {
		t.Errorf("Authorization at the node = %q, want the node token only", a)
	}
	for _, h := range []string{"Cookie", nodeTokenHeader, nodePinHeader} {
		if v := got.Header.Get(h); v != "" {
			t.Errorf("%s reached the node: %q", h, v)
		}
	}
}

// Without a pin the relay accepts the node's certificate, as the rest of the
// fleet traffic over the LAN does: the app may not know it yet. That is the
// one branch where any certificate passes, so it is nailed down here instead
// of living only in a comment.
func TestRelayWithoutAPinAcceptsTheNodeCertificate(t *testing.T) {
	door, token, node, _ := relayFixture(t)

	w := relayCall{target: "/api/fleet/relay/ap/api/status", bearer: token, nodeToken: "ngt_node"}.do(door)
	if w.Code != http.StatusOK {
		t.Fatalf("relay without a pin = %d %s, want 200", w.Code, w.Body.String())
	}
	if node.got == nil {
		t.Fatal("the request did not reach the node")
	}
}

func TestRelayWithoutAPinUsesTheStoredCertificate(t *testing.T) {
	door, token, node, pin := relayFixture(t)
	other := strings.Repeat("AB:", 31) + "AB"
	cfg, err := modules.LoadFleetConfig()
	if err != nil {
		t.Fatal(err)
	}
	address := cfg.Nodes[0].Address
	for _, tc := range []struct {
		name, address, stored, sent string
		code                        int
	}{
		{"stored certificate", address, strings.ToUpper(pin), "", http.StatusOK},
		{"another certificate", address, other, "", http.StatusBadGateway},
		{"the app knows better", address, other, pin, http.StatusOK},
		{"http address", "http://" + address, other, "", http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			node.mu.Lock()
			node.got = nil
			node.mu.Unlock()
			cfg.Nodes[0].Address, cfg.Nodes[0].CertSHA256 = tc.address, tc.stored
			if err := modules.SaveFleetConfig(cfg); err != nil {
				t.Fatal(err)
			}
			w := relayCall{target: "/api/fleet/relay/ap/api/status", bearer: token, nodeToken: "ngt_node", pin: tc.sent}.do(door)
			if w.Code != tc.code {
				t.Fatalf("relay = %d %s, want %d", w.Code, w.Body.String(), tc.code)
			}
			if tc.code == http.StatusOK {
				return
			}
			if p := problemOf(w); p != "node_certificate_mismatch" {
				t.Errorf("problem = %q", p)
			}
			if node.got != nil {
				t.Error("the app's token reached a node with another certificate")
			}
		})
	}
}

func TestRelayRefusals(t *testing.T) {
	door, token, node, _ := relayFixture(t)
	other := strings.Repeat("ab", 32)
	for name, tc := range map[string]struct {
		call    relayCall
		code    int
		problem string
	}{
		"no manager token":    {relayCall{target: "/api/fleet/relay/ap/api/status", nodeToken: "n"}, 401, ""},
		"unknown node":        {relayCall{target: "/api/fleet/relay/nope/api/status", bearer: token, nodeToken: "n"}, 404, "node_unknown"},
		"no node token":       {relayCall{target: "/api/fleet/relay/ap/api/status", bearer: token}, 401, "node_token_required"},
		"bad pin":             {relayCall{target: "/api/fleet/relay/ap/api/status", bearer: token, nodeToken: "n", pin: "zz"}, 400, "node_pin_invalid"},
		"other certificate":   {relayCall{target: "/api/fleet/relay/ap/api/status", bearer: token, nodeToken: "n", pin: other}, 502, "node_certificate_mismatch"},
		"login stays home":    {relayCall{method: "POST", target: "/api/fleet/relay/ap/api/login", bearer: token, nodeToken: "n"}, 403, ""},
		"terminal stays home": {relayCall{target: "/api/fleet/relay/ap/api/terminal", bearer: token, nodeToken: "n"}, 403, ""},
		"vpn stays home":      {relayCall{method: "POST", target: "/api/fleet/relay/ap/api/wireguard/peers", bearer: token, nodeToken: "n"}, 403, ""},
		"no second hop":       {relayCall{target: "/api/fleet/relay/ap/api/fleet/relay/x/api/status", bearer: token, nodeToken: "n"}, 403, ""},
		"no relayed hop":      {relayCall{target: "/api/fleet/relay/ap/api/relayed/api/status", bearer: token, nodeToken: "n"}, 403, ""},
		"not the api":         {relayCall{target: "/api/fleet/relay/ap/index.html", bearer: token, nodeToken: "n"}, 403, ""},
		"dot segments":        {relayCall{target: "/api/fleet/relay/ap/api/../api/login", bearer: token, nodeToken: "n"}, 403, ""},
	} {
		node.got = nil
		w := tc.call.do(door)
		if w.Code != tc.code || (tc.problem != "" && problemOf(w) != tc.problem) {
			t.Errorf("%s: %d %s, want %d %s", name, w.Code, w.Body.String(), tc.code, tc.problem)
		}
		if tc.code != http.StatusOK && tc.problem != "node_certificate_mismatch" && node.got != nil {
			t.Errorf("%s: the request reached the node", name)
		}
	}
}

func TestRelayLetsAViewerTokenOfTheManagerCarryAWriteTheNodeDecides(t *testing.T) {
	door, _, node, pin := relayFixture(t)
	viewer, err := auth.AddToken("viewer", auth.RoleViewer)
	if err != nil {
		t.Fatal(err)
	}
	w := relayCall{method: "POST", target: "/api/fleet/relay/ap/api/wifi", bearer: viewer, nodeToken: "ngt_owner", pin: pin}.do(door)
	if w.Code != http.StatusOK || node.got == nil || node.got.Header.Get("Authorization") != "Bearer ngt_owner" {
		t.Fatalf("viewer relay write = %d %s", w.Code, w.Body.String())
	}
}

func TestRelayToAnOlderNodeSaysSoInsteadOfPassingIts404(t *testing.T) {
	door, token, node, pin := relayFixture(t)
	node.outdated = true
	w := relayCall{target: "/api/fleet/relay/ap/api/status", bearer: token, nodeToken: "n", pin: pin}.do(door)
	if w.Code != http.StatusBadGateway || problemOf(w) != "node_outdated" {
		t.Fatalf("outdated node = %d %s", w.Code, w.Body.String())
	}
}

func TestRelayIsOnlyForTheRemoteDoor(t *testing.T) {
	_, token, _, pin := relayFixture(t)
	s := New("http://127.0.0.1/ubus", "test", true, "", 443)
	w := relayCall{target: "/api/fleet/relay/ap/api/status", bearer: token, nodeToken: "n", pin: pin}.do(s)
	if w.Code != http.StatusNotFound {
		t.Fatalf("relay from the LAN = %d, want 404", w.Code)
	}
}

func TestRelayedRequestsMeetTheRemoteRulesOnTheMember(t *testing.T) {
	s, _, token := remoteFixture(t)
	do := func(method, target, bearer string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, target, nil)
		if bearer != "" {
			r.Header.Set("Authorization", "Bearer "+bearer)
		}
		session, _ := auth.NewSessionToken(1 << 40)
		r.AddCookie(&http.Cookie{Name: "__Secure-netgrip_session", Value: session})
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w
	}
	if w := do("GET", "/api/relayed/api/version", token); w.Code != 200 || w.Header().Get(relayHeader) != "1" {
		t.Errorf("relayed read = %d, relay header %q", w.Code, w.Header().Get(relayHeader))
	}
	// The owner's session cookie is worth nothing relayed.
	if w := do("GET", "/api/relayed/api/version", ""); w.Code != 401 || w.Header().Get(relayHeader) != "1" {
		t.Errorf("relayed with only a cookie = %d, relay header %q", w.Code, w.Header().Get(relayHeader))
	}
	for _, target := range []string{
		"/api/relayed/api/login",    // remoteBlocked
		"/api/relayed/api/wifi/key", // requireOwner: credentials stay home
		"/api/relayed/api/fleet/relay/x/api/version",
		"/api/relayed/api/relayed/api/version",
	} {
		method := "GET"
		if strings.HasSuffix(target, "/login") {
			method = "POST"
		}
		if w := do(method, target, token); w.Code != http.StatusForbidden {
			t.Errorf("%s = %d %s, want 403", target, w.Code, w.Body.String())
		}
	}
}
