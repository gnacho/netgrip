package server

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gnacho/netgrip/internal/auth"
	"github.com/gnacho/netgrip/internal/modules"
)

// ownedRequest is a request with an owner session and an address of its own,
// because what the guard counts is the address and the handlers under it need
// a session. loginServer has already pointed the session secret at a temp dir.
func ownedRequest(t *testing.T, s *Server, addr, target, body string) *httptest.ResponseRecorder {
	t.Helper()
	tok, err := auth.NewSessionToken(10 * time.Minute)
	if err != nil {
		t.Fatalf("issue session: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(body))
	req.RemoteAddr = addr + ":40000"
	req.AddCookie(s.sessionCookieFor(tok, 3600))
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, req)
	return rec
}

// changeFrom tries a password change whose current password is wrong unless
// right says otherwise. The new one is long enough to pass the policy, so
// what the answer depends on is the current one.
func changeFrom(t *testing.T, s *Server, addr string, right bool) *httptest.ResponseRecorder {
	t.Helper()
	current := "wrong-one"
	if right {
		current = "letmein"
	}
	return ownedRequest(t, s, addr, "/api/password",
		`{"current":"`+current+`","next":"a-long-enough-one"}`)
}

// rpcdKnows is a panel whose rpcd accepts exactly one password.
func rpcdKnows(t *testing.T, password string) *Server {
	t.Helper()
	return loginServer(t, func(body string) bool { return strings.Contains(body, `"`+password+`"`) })
}

// The form that changes the root password checks the current one against the
// same rpcd as the login, and had no limit of any kind: an owner token, which
// is revocable, could read the root password out of it as fast as rpcd would
// answer, and the password is not revocable (#1754).
func TestThePasswordFormIsThrottledLikeTheLogin(t *testing.T) {
	s := rpcdKnows(t, "letmein")
	for i := range loginFreeAttempts + 1 {
		if code := changeFrom(t, s, "192.0.2.10", false).Code; code != http.StatusBadRequest {
			t.Fatalf("wrong current password %d = %d, want 400", i+1, code)
		}
	}
	rec := changeFrom(t, s, "192.0.2.10", false)
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" {
		t.Errorf("the next one = %d with Retry-After %q, want 429 and a wait",
			rec.Code, rec.Header().Get("Retry-After"))
	}
}

// One budget per address, not one per endpoint: guessing the same password
// through another door is the same guessing.
func TestTheLoginAndThePasswordFormShareOneBudget(t *testing.T) {
	s := rpcdKnows(t, "letmein")
	for i := range loginFreeAttempts + 1 {
		if code := changeFrom(t, s, "192.0.2.10", false).Code; code != http.StatusBadRequest {
			t.Fatalf("wrong current password %d = %d, want 400", i+1, code)
		}
	}
	if rec := loginFrom(s, "192.0.2.10", strings.NewReader(`{"password":"x"}`)); rec.Code != http.StatusTooManyRequests {
		t.Errorf("the login after burning the budget on the form = %d, want 429", rec.Code)
	}
	// And the other way round, from an address that has not spent anything.
	for i := range loginFreeAttempts + 1 {
		if code := loginFrom(s, "198.51.100.7", strings.NewReader(`{"password":"x"}`)).Code; code != http.StatusUnauthorized {
			t.Fatalf("wrong login %d = %d, want 401", i+1, code)
		}
	}
	if rec := changeFrom(t, s, "198.51.100.7", false); rec.Code != http.StatusTooManyRequests {
		t.Errorf("the form after burning the budget on the login = %d, want 429", rec.Code)
	}
}

// A new password the panel will not accept anyway never reaches rpcd, so it
// must not spend an attempt either: that would let a typo in the field nobody
// is guessing lock the form. The current one is wrong here on purpose,
// because that is the only arrangement where the order of the two checks
// shows: get it the other way round and ten tries end in a wait.
func TestANewPasswordThatIsTooShortSpendsNoAttempt(t *testing.T) {
	s := rpcdKnows(t, "letmein")
	for i := range 10 {
		rec := ownedRequest(t, s, "192.0.2.10", "/api/password", `{"current":"wrong-one","next":"short"}`)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("short password %d = %d, want 400", i+1, rec.Code)
		}
	}
	if rec := loginFrom(s, "192.0.2.10", strings.NewReader(`{"password":"letmein"}`)); rec.Code != http.StatusNoContent {
		t.Errorf("the login after ten short passwords = %d, want 204", rec.Code)
	}
}

// The right current password clears the failures like a login does, so the
// administrator who mistypes it twice and then gets it right starts over.
func TestTheRightCurrentPasswordForgetsTheFailures(t *testing.T) {
	s := rpcdKnows(t, "letmein")
	for i := range loginFreeAttempts {
		if code := changeFrom(t, s, "192.0.2.10", false).Code; code != http.StatusBadRequest {
			t.Fatalf("wrong current password %d = %d, want 400", i+1, code)
		}
	}
	// The change itself cannot finish here - rpc-sys is a router's - and what
	// matters is that the check passed and the count went back to zero.
	changeFrom(t, s, "192.0.2.10", true)
	for i := range loginFreeAttempts {
		if code := changeFrom(t, s, "192.0.2.10", false).Code; code != http.StatusBadRequest {
			t.Fatalf("wrong current password %d after the right one = %d, want 400", i+1, code)
		}
	}
}

// fleetManagerPanel is a panel that may hand its fleet over, which is the
// other place that checks this router's root password.
func fleetManagerPanel(t *testing.T, answer func(body string) bool) *Server {
	t.Helper()
	s := loginServer(t, answer)
	t.Cleanup(modules.SetFleetConfigPathForTest(filepath.Join(t.TempDir(), "fleet.json")))
	modules.SetFleetGatewayForTest(t, func() bool { return false })
	if err := modules.SaveFleetConfig(modules.FleetConfig{Manager: true}); err != nil {
		t.Fatal(err)
	}
	return s
}

func handoverFrom(t *testing.T, s *Server, addr string) *httptest.ResponseRecorder {
	t.Helper()
	return ownedRequest(t, s, addr, "/api/fleet/handover",
		`{"to_address":"192.0.2.60","code":"abcdef","self_password":"wrong-one"}`)
}

// The handover counted its failures but did not take its turn, so a burst
// from one address was checked in full before any of it was recorded: the
// budget of three only ever applied to attempts sent one after another.
func TestTheHandoverChecksItsPasswordInTurn(t *testing.T) {
	const n = 20
	var asked atomic.Int64
	gate := make(chan struct{})
	s := fleetManagerPanel(t, func(string) bool {
		asked.Add(1)
		<-gate
		return false
	})

	var started, finished sync.WaitGroup
	started.Add(n)
	codes := map[int]int{}
	var mu sync.Mutex
	for range n {
		finished.Go(func() {
			started.Done()
			code := handoverFrom(t, s, "192.0.2.10").Code
			mu.Lock()
			codes[code]++
			mu.Unlock()
		})
	}
	started.Wait()
	close(gate)
	finished.Wait()

	const want = loginFreeAttempts + 1
	if asked.Load() > want {
		t.Errorf("rpcd was asked %d times for %d handovers, want at most %d: the attempts are not taking their turn",
			asked.Load(), n, want)
	}
	if codes[http.StatusTooManyRequests] == 0 {
		t.Errorf("no handover was throttled (answers %v)", codes)
	}
}

// And its 429 says how long to wait, like every other one. It used to answer
// without a Retry-After, which the panel's client reads as a default half
// minute whatever the real wait is.
func TestAThrottledHandoverSaysHowLongToWait(t *testing.T) {
	s := fleetManagerPanel(t, func(string) bool { return false })
	for i := range loginFreeAttempts + 1 {
		if code := handoverFrom(t, s, "192.0.2.10").Code; code != http.StatusBadRequest {
			t.Fatalf("wrong self_password %d = %d, want 400", i+1, code)
		}
	}
	rec := handoverFrom(t, s, "192.0.2.10")
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" {
		t.Errorf("the next handover = %d with Retry-After %q, want 429 and a wait",
			rec.Code, rec.Header().Get("Retry-After"))
	}
}
