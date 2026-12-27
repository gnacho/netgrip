package server

import (
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gnacho/netgrip/internal/auth"
)

// loginServer is a panel whose rpcd is answer: it gets the body of each
// session.login call and says whether the password is right. The clock of the
// throttle stands still, so a slow machine does not change the outcome.
func loginServer(t *testing.T, answer func(body string) bool) *Server {
	t.Helper()
	auth.SecretPathForTest(t, t.TempDir())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		if answer(string(body)) {
			_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":1,"result":[0,{"ubus_rpc_session":"tok"}]}`)
			return
		}
		_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":1,"result":[6]}`)
	}))
	t.Cleanup(srv.Close)
	s := New(srv.URL, "test", false, "", 0)
	s.rpcd.Socket = filepath.Join(t.TempDir(), "absent.sock")
	now := time.Now()
	s.logins.now = func() time.Time { return now }
	return s
}

func loginFrom(s *Server, addr string, body io.Reader) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", "/api/login", body)
	req.RemoteAddr = addr + ":40000"
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, req)
	return rec
}

// readSignal calls done when the first bytes of the body are read.
type readSignal struct {
	io.Reader
	done func()
}

func (b *readSignal) Read(p []byte) (int, error) {
	n, err := b.Reader.Read(p)
	if n > 0 {
		b.done()
	}
	return n, err
}

// loginTogether sends n logins from one address and holds the answers of rpcd
// until the panel has read all n bodies. It returns the count of each status
// and how many calls reached rpcd.
func loginTogether(t *testing.T, n int, right bool) (map[int]int, int64) {
	t.Helper()
	var asked atomic.Int64
	gate := make(chan struct{})
	s := loginServer(t, func(string) bool {
		asked.Add(1)
		<-gate
		return right
	})
	var read, finished sync.WaitGroup
	read.Add(n)
	var mu sync.Mutex
	codes := map[int]int{}
	for range n {
		finished.Go(func() {
			body := &readSignal{strings.NewReader(`{"password":"x"}`), sync.OnceFunc(read.Done)}
			code := loginFrom(s, "192.0.2.10", body).Code
			mu.Lock()
			codes[code]++
			mu.Unlock()
		})
	}
	read.Wait()
	close(gate)
	finished.Wait()
	return codes, asked.Load()
}

func TestLoginsOfOneAddressAreCheckedInOrder(t *testing.T) {
	codes, asked := loginTogether(t, 50, false)
	// The free attempts, and the one that starts the wait.
	const want = loginFreeAttempts + 1
	if asked != want || codes[http.StatusUnauthorized] != want || codes[http.StatusTooManyRequests] != 50-want {
		t.Errorf("rpcd was asked %d times, answers %v; want %d checked and the rest 429", asked, codes, want)
	}
}

func TestRightPasswordsTogetherAllSignIn(t *testing.T) {
	const n = 20
	if codes, asked := loginTogether(t, n, true); codes[http.StatusNoContent] != n || asked != n {
		t.Errorf("rpcd was asked %d times, answers %v; want %d times 204", asked, codes, n)
	}
}

// A login that rpcd is slow to answer holds its own address and no other.
func TestASlowLoginDoesNotHoldAnotherAddress(t *testing.T) {
	arrived, gate := make(chan struct{}), make(chan struct{})
	s := loginServer(t, func(body string) bool {
		if strings.Contains(body, "slow") {
			close(arrived)
			<-gate
		}
		return true
	})
	slow := make(chan int, 1)
	go func() { slow <- loginFrom(s, "192.0.2.10", strings.NewReader(`{"password":"slow"}`)).Code }()
	<-arrived
	other := make(chan int, 1)
	go func() { other <- loginFrom(s, "198.51.100.7", strings.NewReader(`{"password":"x"}`)).Code }()
	select {
	case code := <-other:
		if code != http.StatusNoContent {
			t.Errorf("the other address got %d, want 204", code)
		}
	case <-time.After(20 * time.Second):
		t.Error("the other address is waiting for the slow one")
	}
	close(gate)
	if code := <-slow; code != http.StatusNoContent {
		t.Errorf("the slow login got %d, want 204", code)
	}
}

// Behind a reverse proxy every client has the same address, so a request that
// is still arriving must not hold the ones that are complete.
func TestAnUnfinishedLoginBodyHoldsNobody(t *testing.T) {
	s := loginServer(t, func(string) bool { return true })
	body, feed := io.Pipe()
	started := make(chan struct{})
	unfinished := make(chan int, 1)
	go func() {
		unfinished <- loginFrom(s, "192.0.2.10", &readSignal{body, sync.OnceFunc(func() { close(started) })}).Code
	}()
	_, _ = io.WriteString(feed, `{"password":`)
	<-started
	complete := make(chan int, 1)
	go func() { complete <- loginFrom(s, "192.0.2.10", strings.NewReader(`{"password":"x"}`)).Code }()
	select {
	case code := <-complete:
		if code != http.StatusNoContent {
			t.Errorf("the complete login got %d, want 204", code)
		}
	case <-time.After(20 * time.Second):
		t.Error("the complete login is waiting for the unfinished one")
	}
	_, _ = io.WriteString(feed, `"x"}`)
	feed.Close()
	if code := <-unfinished; code != http.StatusNoContent {
		t.Errorf("the unfinished login got %d once complete, want 204", code)
	}
}

func TestAMalformedLoginCountsAsAnAttempt(t *testing.T) {
	s := loginServer(t, func(string) bool { return true })
	for i := range loginFreeAttempts + 1 {
		if code := loginFrom(s, "192.0.2.10", strings.NewReader("{")).Code; code != http.StatusBadRequest {
			t.Fatalf("malformed login %d = %d, want 400", i+1, code)
		}
	}
	rec := loginFrom(s, "192.0.2.10", strings.NewReader("{"))
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" {
		t.Errorf("after %d malformed logins = %d, Retry-After %q; want 429 with a wait",
			loginFreeAttempts+1, rec.Code, rec.Header().Get("Retry-After"))
	}
	if code := loginFrom(s, "198.51.100.7", strings.NewReader(`{"password":"x"}`)).Code; code != http.StatusNoContent {
		t.Errorf("another address = %d, want 204", code)
	}
}
