package modules

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gnacho/netpulse/agent/runtime"
)

// fakeNetPulse is a NetPulse server that accepts any enrollment and writes
// down everything it is sent.
type fakeNetPulse struct {
	*httptest.Server
	mu       sync.Mutex
	requests []string
}

func newFakeNetPulse(t *testing.T) *fakeNetPulse {
	t.Helper()
	f := &fakeNetPulse{}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		f.mu.Lock()
		f.requests = append(f.requests, r.Method+" "+r.URL.Path)
		f.mu.Unlock()
		if r.URL.Path == "/api/agents/pair" {
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"slug":"router","token":"agent-token"}`))
			return
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(f.Close)
	return f
}

func (f *fakeNetPulse) seen() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.requests...)
}

func (f *fakeNetPulse) answer() *netPulseDiscoveryResult {
	return &netPulseDiscoveryResult{V: 1, Type: "netpulse-server", URL: f.URL, Autoenroll: true, PairingToken: "ptok"}
}

// longSilent puts the agent where the configured server has not accepted a
// push for longer than netPulseStaleAfter.
func longSilent(t *testing.T) {
	t.Helper()
	npMu.Lock()
	oldStarted := npStartedAt
	npStartedAt = time.Now().Add(-time.Hour)
	npStatus = runtime.Status{Running: true, LastPush: time.Now().Add(-netPulseStaleAfter - time.Minute)}
	npMu.Unlock()
	t.Cleanup(func() {
		npMu.Lock()
		npStartedAt = oldStarted
		npMu.Unlock()
	})
}

const enrolledEnv = "NETPULSE_SERVER=http://netpulse.invalid:3000\nNETPULSE_SLUG=s\nNETPULSE_TOKEN=t\nNETPULSE_ENABLED=1\n"

// Finding a server sends it nothing and writes nothing, on a router with no
// server and on one whose own server has been silent for a long time (#1697).
func TestNetPulseDiscoveryDoesNotEnrollWithoutOwner(t *testing.T) {
	for name, env := range map[string]string{"no server yet": "", "own server silent": enrolledEnv} {
		t.Run(name, func(t *testing.T) {
			resetDiscoveryState(t)
			p := tmpPaths(t)
			if env != "" {
				mustWrite(t, p.env, env)
				longSilent(t)
			}
			srv := newFakeNetPulse(t)
			withFakeDiscovery(t, func(int, time.Duration) *netPulseDiscoveryResult { return srv.answer() }, enrollNetPulse)

			netPulseTryDiscovery(p)
			time.Sleep(500 * time.Millisecond)

			if got := srv.seen(); len(got) != 0 {
				t.Errorf("the server received %s before any confirmation", strings.Join(got, ", "))
			}
			if data, _ := os.ReadFile(p.env); string(data) != env {
				t.Error("the stored configuration changed before any confirmation")
			}
		})
	}
}

func offeredURL(p netpulsePaths) string {
	cfg, _ := ReadNetPulseConfig(p.env)
	return netPulseOffer(cfg).URL
}

func answering(url string) func(int, time.Duration) *netPulseDiscoveryResult {
	return func(int, time.Duration) *netPulseDiscoveryResult {
		return &netPulseDiscoveryResult{V: 1, Type: "netpulse-server", URL: url, Autoenroll: true, PairingToken: "ptok"}
	}
}

// Confirming is what enrolls, with the address the owner was shown.
func TestConfirmNetPulseServerEnrolls(t *testing.T) {
	resetDiscoveryState(t)
	p := tmpPaths(t)
	srv := newFakeNetPulse(t)
	withFakeDiscovery(t, func(int, time.Duration) *netPulseDiscoveryResult { return srv.answer() }, enrollNetPulse)

	netPulseTryDiscovery(p)
	if got := offeredURL(p); got != srv.URL {
		t.Fatalf("offered %q, want %q", got, srv.URL)
	}
	if err := confirmNetPulseServerAt(p, srv.URL); err != nil {
		t.Fatalf("confirm: %v", err)
	}
	if got := srv.seen(); len(got) == 0 || got[0] != "POST /api/agents/pair" {
		t.Errorf("requests after confirming: %v", got)
	}
	cfg, err := ReadNetPulseConfig(p.env)
	if err != nil || cfg.Server != srv.URL || cfg.Token != "agent-token" {
		t.Errorf("configuration after confirming: server=%q configured=%v err=%v", cfg.Server, cfg.configured(), err)
	}
	if got := offeredURL(p); got != "" {
		t.Errorf("%s is still on offer after confirming it", got)
	}
}

// What the owner confirms is an address, not "whatever was found last".
func TestConfirmNetPulseServerOnlyTheOneShown(t *testing.T) {
	resetDiscoveryState(t)
	p := tmpPaths(t)
	enrolled := ""
	withFakeDiscovery(t, answering("http://192.0.2.10:3000"), func(_ netpulsePaths, server, _ string) error {
		enrolled = server
		return nil
	})
	if err := confirmNetPulseServerAt(p, "http://192.0.2.10:3000"); !errors.Is(err, ErrNetPulseNotOffered) {
		t.Errorf("confirming with nothing on offer = %v", err)
	}
	netPulseTryDiscovery(p)
	npProbe = answering("http://192.0.2.20:3000")
	netPulseTryDiscovery(p)
	if err := confirmNetPulseServerAt(p, "http://192.0.2.10:3000"); !errors.Is(err, ErrNetPulseNotOffered) {
		t.Errorf("confirming an address that was replaced = %v", err)
	}
	if enrolled != "" {
		t.Errorf("enrolled in %s", enrolled)
	}
	npDiscMu.Lock()
	npEnrolling = true
	npDiscMu.Unlock()
	if err := confirmNetPulseServerAt(p, "http://192.0.2.20:3000"); !errors.Is(err, ErrNetPulseEnrolling) {
		t.Errorf("confirming twice at once = %v", err)
	}
}

// A failed enrollment keeps the offer, so the owner can try again.
func TestConfirmNetPulseServerFailureKeepsTheOffer(t *testing.T) {
	resetDiscoveryState(t)
	p := tmpPaths(t)
	withFakeDiscovery(t, answering("http://192.0.2.10:3000"), func(netpulsePaths, string, string) error {
		return errors.New("no answer")
	})
	netPulseTryDiscovery(p)
	if err := confirmNetPulseServerAt(p, "http://192.0.2.10:3000"); err == nil {
		t.Fatal("the enrollment error was lost")
	}
	if got := netPulseDiscoverySnapshot().LastEnrollNote; got != "no answer" {
		t.Errorf("note = %q", got)
	}
	if offeredURL(p) == "" {
		t.Error("the offer is gone after a failed attempt")
	}
}

// A server without automatic enrollment is shown, but it cannot be confirmed:
// its slug and token are typed by hand.
func TestNetPulseServerWithoutAutoenrollIsShownOnly(t *testing.T) {
	resetDiscoveryState(t)
	p := tmpPaths(t)
	withFakeDiscovery(t, func(int, time.Duration) *netPulseDiscoveryResult {
		return &netPulseDiscoveryResult{V: 1, Type: "netpulse-server", URL: "http://192.0.2.10:3000"}
	}, func(netpulsePaths, string, string) error {
		t.Error("enrolled without a pairing token")
		return nil
	})
	netPulseTryDiscovery(p)
	if offeredURL(p) == "" {
		t.Fatal("the server is not shown")
	}
	if err := confirmNetPulseServerAt(p, "http://192.0.2.10:3000"); !errors.Is(err, ErrNetPulseNotOffered) {
		t.Errorf("confirm = %v", err)
	}
}

// A different server is offered only when the configured one has been silent
// for netPulseStaleAfter, and the offer goes away once the agent connects.
func TestNetPulseOfferOnAnEnrolledRouter(t *testing.T) {
	resetDiscoveryState(t)
	p := tmpPaths(t)
	mustWrite(t, p.env, enrolledEnv)
	longSilent(t)
	withFakeDiscovery(t, answering("http://192.0.2.10:3000"), func(netpulsePaths, string, string) error { return nil })

	storeNetPulseStatus(runtime.Status{Running: true, LastPush: time.Now().Add(-5 * time.Minute)})
	netPulseTryDiscovery(p)
	if got := offeredURL(p); got != "" {
		t.Errorf("%s offered while the configured server was accepting pushes 5 minutes ago", got)
	}
	storeNetPulseStatus(runtime.Status{Running: true, LastPush: time.Now().Add(-netPulseStaleAfter - time.Minute)})
	netPulseTryDiscovery(p)
	if got := offeredURL(p); got != "http://192.0.2.10:3000" {
		t.Errorf("offered %q after the configured server went silent", got)
	}
	storeNetPulseStatus(runtime.Status{Running: true, PushOk: true, LastPush: time.Now()})
	if got := offeredURL(p); got != "" {
		t.Errorf("%s still offered with the agent connected", got)
	}
}

func TestNetPulseOfferExpires(t *testing.T) {
	resetDiscoveryState(t)
	p := tmpPaths(t)
	withFakeDiscovery(t, answering("http://192.0.2.10:3000"), func(netpulsePaths, string, string) error { return nil })
	netPulseTryDiscovery(p)
	npDiscMu.Lock()
	npDisc.LastDiscovery = time.Now().Add(-netPulseOfferTTL - time.Second)
	npDiscMu.Unlock()
	if got := offeredURL(p); got != "" {
		t.Errorf("%s is still offered after it stopped answering", got)
	}
}

// The switch stops the probes and withdraws the offer. It keeps the stored
// configuration, does not restart the agent, and outlives a later save.
func TestNetPulseDiscoverySwitch(t *testing.T) {
	resetDiscoveryState(t)
	p := tmpPaths(t)
	mustWrite(t, p.env, enrolledEnv)
	longSilent(t)
	probes := 0
	found := answering("http://192.0.2.10:3000")
	withFakeDiscovery(t, func(port int, timeout time.Duration) *netPulseDiscoveryResult {
		probes++
		return found(port, timeout)
	}, func(netpulsePaths, string, string) error { return nil })
	netPulseTryDiscovery(p)

	npMu.Lock()
	gen := npGen
	npMu.Unlock()
	if err := setNetPulseDiscoveryAt(p, false); err != nil {
		t.Fatal(err)
	}
	netPulseTryDiscovery(p)
	if probes != 1 {
		t.Errorf("%d probes, want only the one before the switch", probes)
	}
	if got := offeredURL(p); got != "" {
		t.Errorf("%s still offered with the search off", got)
	}
	if err := confirmNetPulseServerAt(p, "http://192.0.2.10:3000"); !errors.Is(err, ErrNetPulseNotOffered) {
		t.Errorf("confirm with the search off = %v", err)
	}
	npMu.Lock()
	if npGen != gen {
		t.Error("the switch restarted the agent")
	}
	npMu.Unlock()

	cfg, _ := ReadNetPulseConfig(p.env)
	if !cfg.DiscoveryOff || !cfg.configured() {
		t.Errorf("after the switch: off=%v configured=%v", cfg.DiscoveryOff, cfg.configured())
	}
	if !MergeNetPulseConfig(cfg, NetPulseConfig{Server: "http://192.0.2.30:3000"}).DiscoveryOff {
		t.Error("saving the server turned the search back on")
	}
	if err := setNetPulseDiscoveryAt(p, true); err != nil {
		t.Fatal(err)
	}
	netPulseTryDiscovery(p)
	if probes != 2 {
		t.Error("the search did not come back")
	}
}

// Turning the search off on a router with no server leaves a file with only
// the switch. A standalone agent installed later is still migrated.
func TestStandaloneIsAdoptedAfterTheSwitch(t *testing.T) {
	p := tmpPaths(t)
	if err := setNetPulseDiscoveryAt(p, false); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, p.standaloneEnv, sampleStandaloneEnv)
	if _, err := adoptNetPulseStandalone(p); err != nil {
		t.Fatal(err)
	}
	cfg, err := ReadNetPulseConfig(p.env)
	if err != nil || !cfg.configured() || !cfg.DiscoveryOff {
		t.Errorf("after adopting: configured=%v off=%v err=%v", cfg.configured(), cfg.DiscoveryOff, err)
	}
}

// A router that was enrolled before the update keeps reporting: the stored
// server needs no confirmation and the file is not rewritten.
func TestEnrolledRouterKeepsReportingWithoutConfirming(t *testing.T) {
	resetDiscoveryState(t)
	p := tmpPaths(t)
	srv := newFakeNetPulse(t)
	env := "NETPULSE_SERVER=" + srv.URL + "\nNETPULSE_SLUG=router\nNETPULSE_TOKEN=t\nNETPULSE_ENABLED=1\n"
	mustWrite(t, p.env, env)
	// A test that ran before can leave its cancelled context behind.
	npMu.Lock()
	oldBase := npBaseCtx
	npBaseCtx = context.Background()
	npMu.Unlock()
	t.Cleanup(func() {
		npMu.Lock()
		npBaseCtx = oldBase
		npMu.Unlock()
	})

	applyNetPulseAgent(p)
	deadline := time.Now().Add(10 * time.Second)
	for !strings.Contains(strings.Join(srv.seen(), "\n"), "POST /api/ingest/agent") {
		if time.Now().After(deadline) {
			t.Fatalf("no push reached the configured server: %v", srv.seen())
		}
		time.Sleep(20 * time.Millisecond)
	}
	if data, _ := os.ReadFile(p.env); string(data) != env {
		t.Error("the stored configuration was rewritten")
	}
}

func TestNetPulseServerURLHasNoUserInfo(t *testing.T) {
	if netPulseValidServerURL("http://netpulse.example.com@192.0.2.10:3000") {
		t.Error("an address with user info is not what it looks like")
	}
	if !netPulseValidServerURL("http://192.0.2.10:3000") {
		t.Error("a plain address was refused")
	}
}
