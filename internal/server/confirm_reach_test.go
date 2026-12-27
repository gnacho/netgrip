package server

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/gnacho/netgrip/internal/auth"
	"github.com/gnacho/netgrip/internal/modules"
)

// TestReachingTheNewAddressKeepsTheChange is the fix for #1328. Changing the
// LAN address is the one risky change the operator cannot confirm from the
// page they are on: the session cookie is bound to the host the browser used
// and does not travel to the new address, so they have to get there, possibly
// renew a lease and log in again. Arriving, authenticated, answers the only
// question the window asks.
func TestReachingTheNewAddressKeepsTheChange(t *testing.T) {
	pendingTestbed(t)
	fakeUCI(t)
	s := newTokenServer(t)

	id, _ := s.armConfirmReachable(map[string]string{"network": "original\n"},
		[]string{"network"}, time.Minute, "192.168.5.1")

	// A request to the address the panel came from proves nothing: it is the
	// address that may have stopped working.
	rec := doAsHost(t, s, "192.168.1.1", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("the old address answered %d", rec.Code)
	}
	if _, _, pending := s.confirmStatus(); !pending {
		t.Fatal("a request to the old address kept the change")
	}

	rec = doAsHost(t, s, "192.168.5.1:443", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("the new address answered %d: %s", rec.Code, rec.Body.String())
	}
	if _, _, pending := s.confirmStatus(); pending {
		t.Fatalf("reaching the new address did not keep the change (%s still pending)", id)
	}
	// Kept means kept: the marker has to go, or the detached watchdog would
	// revert a change the operator already proved works (#1325).
	if _, ok := readApplyPending(); ok {
		t.Fatal("the marker on flash outlived the confirmation")
	}
}

// Writing the marker takes milliseconds of flash, and a client that already
// polls the new address can arrive in the middle. If that confirmed the
// change, it would remove a marker that is not there yet, and the one written
// right after would have the watchdog revert a confirmed change (#1597).
//
// The snapshot blob is what gets written first, so a FIFO in its place, with
// more content than a pipe holds, stops the arming exactly there.
func TestArrivingWhileTheMarkerIsWrittenLeavesNoMarkerBehind(t *testing.T) {
	pendingTestbed(t)
	fakeUCI(t)
	s := newTokenServer(t)

	content := strings.Repeat("original\n", 1<<17)
	sum := sha256.Sum256([]byte(content))
	fifo := modules.SnapshotBlobPath(hex.EncodeToString(sum[:])) + ".tmp"
	if err := os.MkdirAll(filepath.Dir(fifo), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}

	armed := make(chan struct{})
	go func() {
		defer close(armed)
		s.armConfirmReachable(map[string]string{"network": content},
			[]string{"network"}, time.Minute, "192.168.5.1")
	}()
	writing := make(chan *os.File, 1)
	go func() {
		// Returns once the other end is open: the blob is being written.
		f, err := os.Open(fifo)
		if err != nil {
			t.Error(err)
		}
		writing <- f
	}()
	var blob *os.File
	select {
	case blob = <-writing:
	case <-time.After(5 * time.Second):
		t.Fatal("arming the window never wrote the snapshot blob")
	}
	defer blob.Close()

	if _, ok := readApplyPending(); ok {
		t.Fatal("the marker is already there: this is not the gap under test")
	}
	if rec := doAsHost(t, s, "192.168.5.1", ""); rec.Code != http.StatusOK {
		t.Fatalf("the new address answered %d: %s", rec.Code, rec.Body.String())
	}

	if _, err := io.Copy(io.Discard, blob); err != nil {
		t.Fatal(err)
	}
	select {
	case <-armed:
	case <-time.After(5 * time.Second):
		t.Fatal("arming the window never finished")
	}
	_, _, pending := s.confirmStatus()
	_, marker := readApplyPending()
	if !pending && marker {
		t.Fatal("the change was confirmed but its marker is on flash: the watchdog will revert it")
	}
	if !pending || !marker {
		t.Fatalf("pending = %v, marker = %v, want a live window with its marker", pending, marker)
	}

	// Arriving early must not cost the confirmation, only delay it.
	doAsHost(t, s, "192.168.5.1", "")
	if _, _, pending := s.confirmStatus(); pending {
		t.Fatal("the next request to the new address did not keep the change")
	}
	if _, ok := readApplyPending(); ok {
		t.Fatal("the marker on flash outlived the confirmation")
	}
}

// Persisting is best effort: with a full or read-only flash the change stays
// applied and the window lives in this process only. Arriving still confirms
// it, and not confirming it still reverts it.
func TestAWindowThatCannotBePersistedStillWorks(t *testing.T) {
	for _, broken := range []string{"marker", "blob"} {
		for _, arrives := range []bool{true, false} {
			name := broken + " fails, nobody arrives"
			if arrives {
				name = broken + " fails, the operator arrives"
			}
			t.Run(name, func(t *testing.T) {
				pendingTestbed(t)
				_, importDir := fakeUCI(t)
				s := newTokenServer(t)
				// A path under a regular file cannot be created, not even by root.
				file := filepath.Join(t.TempDir(), "file")
				if err := os.WriteFile(file, nil, 0o600); err != nil {
					t.Fatal(err)
				}
				if broken == "marker" {
					applyPendingPath = filepath.Join(file, "apply-pending")
				} else {
					t.Cleanup(modules.SetChangesDirForTest(file))
				}
				watchdog := false
				armApplyWatchdog = func(*applyPending) { watchdog = true }

				id, _ := s.armConfirmReachable(map[string]string{"network": "original\n"},
					[]string{"network"}, time.Minute, "192.168.5.1")
				if got, _, pending := s.confirmStatus(); !pending || got != id {
					t.Fatal("the window was dropped because it could not be persisted")
				}
				if _, ok := readApplyPending(); ok || watchdog {
					t.Fatalf("marker = %v, watchdog = %v, want neither", ok, watchdog)
				}

				if arrives {
					doAsHost(t, s, "192.168.5.1", "")
					if _, _, pending := s.confirmStatus(); pending {
						t.Fatal("reaching the new address did not keep the change")
					}
					return
				}
				s.expireConfirm(id)
				if got, err := os.ReadFile(filepath.Join(importDir, "network")); err != nil || string(got) != "original\n" {
					t.Fatalf("the expired window restored %q (%v), want the original", got, err)
				}
			})
		}
	}
}

// An unauthenticated request is not a confirmation. Only somebody with the
// router's password gets as far as requireAuth, which is what makes the
// arrival meaningful without needing a token.
func TestAnAnonymousRequestDoesNotKeepTheChange(t *testing.T) {
	pendingTestbed(t)
	fakeUCI(t)
	s := newTokenServer(t)

	s.armConfirmReachable(map[string]string{"network": "original\n"},
		[]string{"network"}, time.Minute, "192.168.5.1")

	req := httptest.NewRequest(http.MethodGet, "/api/lan", nil)
	req.Host = "192.168.5.1"
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("an anonymous request answered %d, want 401", rec.Code)
	}
	if _, _, pending := s.confirmStatus(); !pending {
		t.Fatal("an anonymous request kept the change")
	}
}

// A window that is not about an address is unaffected: nothing to reach, so
// no request keeps it by accident.
func TestAnOrdinaryWindowIsNotKeptByArrival(t *testing.T) {
	pendingTestbed(t)
	fakeUCI(t)
	s := newTokenServer(t)

	s.armConfirmSnapshots(map[string]string{"firewall": "original\n"}, []string{"firewall"}, time.Minute)
	if rec := doAsHost(t, s, "192.168.1.1", ""); rec.Code != http.StatusOK {
		t.Fatalf("answered %d", rec.Code)
	}
	if _, _, pending := s.confirmStatus(); !pending {
		t.Fatal("an ordinary window was kept just because a request arrived")
	}
}

// movedAddress decides whether a LAN change moved the panel at all, judged
// against the address the request came in on.
func TestMovedAddress(t *testing.T) {
	addr := func(s string) *string { return &s }
	for _, tc := range []struct {
		name string
		set  *string
		host string
		want string
	}{
		{"a different address", addr("192.168.5.1"), "192.168.1.1", "192.168.5.1"},
		{"with a prefix length", addr("192.168.5.1/24"), "192.168.1.1:8080", "192.168.5.1"},
		{"the address it already answers on", addr("192.168.1.1"), "192.168.1.1", ""},
		{"same address, with a port", addr("192.168.1.1"), "192.168.1.1:443", ""},
		{"no address in the request", nil, "192.168.1.1", ""},
		{"not an address at all", addr("nonsense"), "192.168.1.1", ""},
		{"reached by name, not by address", addr("192.168.5.1"), "router.lan", "192.168.5.1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodPost, "/api/lan", nil)
			r.Host = tc.host
			if got := movedAddress(tc.set, r); got != tc.want {
				t.Fatalf("movedAddress = %q, want %q", got, tc.want)
			}
		})
	}
}

// The longer window only applies to the change that needs it.
func TestOnlyAnAddressChangeGetsTheLongWindow(t *testing.T) {
	if addressConfirmTimeout <= confirmTimeout {
		t.Fatalf("the address window (%s) is not longer than the ordinary one (%s)",
			addressConfirmTimeout, confirmTimeout)
	}
	// A re-armed window after a reboot has to get the same treatment, or the
	// operator loses the extra time exactly when a reboot ate it.
	if got := timeoutFor(&applyPending{ReachAt: "192.168.5.1"}); got != addressConfirmTimeout {
		t.Fatalf("a re-armed address window gets %s, want %s", got, addressConfirmTimeout)
	}
	if got := timeoutFor(&applyPending{}); got != confirmTimeout {
		t.Fatalf("a re-armed ordinary window gets %s, want %s", got, confirmTimeout)
	}
}

// doAsHost is doAs with control over the Host the request arrives on, which
// is the whole point here: the address is what decides the confirmation.
func doAsHost(t *testing.T, s *Server, host, bearer string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/lan", nil)
	req.Host = host
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	} else {
		tok, err := auth.NewSessionToken(10 * time.Minute)
		if err != nil {
			t.Fatalf("issue session: %v", err)
		}
		req.AddCookie(s.sessionCookieFor(tok, 3600))
	}
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, req)
	return rec
}
