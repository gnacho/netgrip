package modules

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// connCounter follows the server side of every connection.
type connCounter struct {
	mu      sync.Mutex
	opened  int
	live    map[net.Conn]bool
	changed chan struct{}
}

func (c *connCounter) hook(conn net.Conn, state http.ConnState) {
	c.mu.Lock()
	switch state {
	case http.StateNew:
		c.opened++
		c.live[conn] = true
	case http.StateClosed, http.StateHijacked:
		delete(c.live, conn)
	}
	c.mu.Unlock()
	select {
	case c.changed <- struct{}{}:
	default:
	}
}

func (c *connCounter) counts() (opened, live int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.opened, len(c.live)
}

func setFleetIdleConnTimeout(t *testing.T, d time.Duration) {
	t.Helper()
	oldTimeout, oldPlain := fleetIdleConnTimeout, fleetPlainTransport
	fleetIdleConnTimeout = d
	fleetPlainTransport = newFleetPlainTransport()
	t.Cleanup(func() { fleetIdleConnTimeout, fleetPlainTransport = oldTimeout, oldPlain })
}

// A fleet query must not leave its connection open once the client is
// dropped: nobody else would ever close it, on either end.
func TestFleetClientsDoNotLeaveConnectionsOpen(t *testing.T) {
	for _, scheme := range []string{"https", "http"} {
		t.Run(scheme, func(t *testing.T) {
			setFleetIdleConnTimeout(t, 50*time.Millisecond)
			conns := &connCounter{live: map[net.Conn]bool{}, changed: make(chan struct{}, 1)}
			srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.WriteString(w, "{}")
			}))
			srv.Config.ConnState = conns.hook
			if scheme == "https" {
				srv.StartTLS()
			} else {
				srv.Start()
			}
			defer srv.Close()

			const queries = 5
			for range queries {
				client, base, err := fleetPeerClient(FleetNode{Address: srv.URL, FleetToken: "ngt_viewer"}, 30*time.Second)
				if err != nil {
					t.Fatal(err)
				}
				if !strings.HasPrefix(base, scheme+"://") {
					t.Fatalf("base = %s, want %s", base, scheme)
				}
				resp, err := client.Get(base + "/api/mode")
				if err != nil {
					t.Fatal(err)
				}
				_, _ = io.Copy(io.Discard, resp.Body)
				resp.Body.Close()
			}

			deadline := time.After(10 * time.Second)
			for {
				opened, live := conns.counts()
				if opened == 0 {
					t.Fatal("the server saw no connection")
				}
				if live == 0 {
					return
				}
				select {
				case <-conns.changed:
				case <-deadline:
					t.Fatalf("%d of %d connections still open after %d queries", live, opened, queries)
				}
			}
		})
	}
}

func TestFleetClientsTransportPolicy(t *testing.T) {
	secure, plain, err := newFleetClients(nil, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	st, ok := secure.Transport.(*http.Transport)
	if !ok || st.IdleConnTimeout != 30*time.Second {
		t.Fatalf("https transport is a %T, want its own with a 30s idle timeout", secure.Transport)
	}
	if st.TLSClientConfig == nil || !st.TLSClientConfig.InsecureSkipVerify {
		t.Fatal("fleet nodes are self-signed by design: the TLS policy changed")
	}
	pt, ok := plain.Transport.(*http.Transport)
	if !ok || pt == http.DefaultTransport || pt.IdleConnTimeout != 30*time.Second {
		t.Fatalf("http transport is a %T, want its own with a 30s idle timeout", plain.Transport)
	}
}

// Each reply below is valid JSON behind more padding than a node may send, so
// a reader without a limit accepts it.
func TestFleetReadersRefuseOversizedReplies(t *testing.T) {
	padding := strings.Repeat(" ", 2<<20)
	big := map[string]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if body, ok := big[r.URL.Path]; ok {
			_, _ = io.WriteString(w, padding+body)
			return
		}
		switch r.URL.Path {
		case "/api/wifi":
			_, _ = io.WriteString(w, `{"interfaces":[{"section":"default_radio0","ssid":"home","has_key":true}]}`)
		default:
			_, _ = io.WriteString(w, "{}")
		}
	}))
	defer srv.Close()
	node := FleetNode{ID: "ap", Name: "AP", Address: srv.URL, Password: "pw"}
	session := fleetSession{node: node, client: srv.Client(), base: srv.URL}

	for _, tc := range []struct {
		name, path, body string
		accepted         func() bool
	}{
		{"update check", "/api/selfupdate", `{}`, func() bool { return checkNodeUpdate(node).Reachable }},
		{"topology", "/api/topology", `{}`, func() bool { return fetchTopologyPeer(node).Reachable }},
		{"drift", "/api/drift", `{}`, func() bool { return fetchFleetDriftMember(node).Reachable }},
		{"wifi drift", "/api/wifi", `{}`, func() bool { return fetchFleetWifiMember(node).Reachable }},
		{"wifi key", "/api/wifi/key", `{"key":"k"}`, func() bool {
			g := fetchFleetWifiMember(node)
			if len(g.Nets) != 1 {
				t.Fatalf("nets = %+v", g)
			}
			return g.Nets[0].KeyKnown
		}},
		{"wifi sections", "/api/wifi", `{}`, func() bool {
			_, err := fleetWifiSections(srv.Client(), srv.URL, "home")
			return err == nil
		}},
		{"usteer profile", "/api/usteer/profile", `{"role":"ap"}`, func() bool { return fetchUsteerPeer(node).Reachable }},
		{"role", "/api/mode", `{"role":"ap"}`, func() bool { return fetchFleetPeerRole(srv.Client(), srv.URL) != "" }},
		{"usteer apply", "/api/usteer/profile", `{}`, func() bool {
			tempFleetConfig(t)
			if err := SaveFleetConfig(FleetConfig{Nodes: []FleetNode{node}}); err != nil {
				t.Fatal(err)
			}
			report, err := ApplyFleetUsteer([]string{"ap"}, UsteerSettings{}, nil)
			if err != nil || len(report.Results) != 1 {
				t.Fatalf("report = %+v err = %v", report, err)
			}
			return !strings.Contains(report.Results[0].Error, "usteer decode")
		}},
		{"sqm", "/api/sqm", `{"has_wan":true}`, func() bool { return fleetSQMPreflight(session, SQMConfig{}) == nil }},
		{"read token", "/api/fleet/read-token", `{"token":"ngt_x"}`, func() bool {
			_, err := mintPeerFleetToken(node)
			return err == nil
		}},
		{"pair", "/api/pair", `{"link":"l"}`, func() bool {
			_, _, _, err := pairFleetNode(node, "phone", "viewer", false)
			return err == nil
		}},
		{"token list", "/api/tokens", `{"tokens":[{"name":"phone","role":"viewer"}]}`, func() bool {
			return dropPeerToken(srv.Client(), srv.URL, "phone", "viewer")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clear(big)
			big[tc.path] = tc.body
			if tc.accepted() {
				t.Fatal("a reply over the limit was accepted")
			}
		})
	}
}

// Replies whose body is only drained must stop at the limit too: the peer here
// never ends its answer until the client hangs up.
func TestFleetDiscardedRepliesAreBounded(t *testing.T) {
	const flood = 64 << 20
	hungUp := make(chan bool, 4)
	var path string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != path {
			return
		}
		chunk := make([]byte, 64<<10)
		for sent := 0; sent < flood; sent += len(chunk) {
			if _, err := w.Write(chunk); err != nil {
				hungUp <- true
				return
			}
		}
		hungUp <- false
	}))
	defer srv.Close()

	for _, tc := range []struct {
		name, path string
		call       func()
	}{
		{"login", "/api/login", func() { _, _ = fleetPostLogin(srv.Client(), srv.URL, "pw") }},
		{"token check", "/api/me", func() { _, _, _ = fleetTokenLogin(srv.URL, "ngt_x", nil, 30*time.Second) }},
		{"reboot", "/api/reboot", func() { rebootFleetNode(FleetNode{ID: "ap", Address: srv.URL, Password: "pw"}) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path = tc.path
			tc.call()
			if !<-hungUp {
				t.Fatalf("the whole %d MiB reply was read", flood>>20)
			}
		})
	}
}
