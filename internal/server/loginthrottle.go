// loginthrottle.go — slows password guessing against the panel's login.
//
// The panel authenticates with the router's ROOT password, and nothing
// rate-limited the endpoint: anything on the LAN could try passwords as fast
// as rpcd would answer them. This does not make a weak password strong. It
// turns thousands of guesses a second into a couple a minute, which is the
// difference between a short password falling in an afternoon and not.
//
// Per source address, not global, deliberately: a global counter would let
// anyone on the LAN lock the administrator out of their own router by
// failing a few logins, which trades one denial of service for another. The
// cost is that an attacker with several addresses gets several budgets -
// they must still complete a TCP handshake from each, so the addresses are
// real ones, and anyone able to forge those at will on the LAN has easier
// paths than guessing the password.
package server

import (
	"context"
	"sync"
	"time"
)

const (
	// loginFreeAttempts: mistyping a password should cost nothing. Only
	// after this many consecutive failures does the wait start.
	loginFreeAttempts = 3

	// loginMaxDelay caps the wait. Long enough that guessing is hopeless
	// (about two attempts a minute), short enough that the administrator
	// who genuinely forgot which password it was is not locked out for the
	// afternoon.
	loginMaxDelay = 30 * time.Second

	// loginForget: how long a record outlives its last attempt.
	loginForget = time.Hour

	// loginMaxTracked bounds the memory an unauthenticated caller can make
	// the panel spend. A router has tens of megabytes, and this map must
	// never be a way to eat them.
	loginMaxTracked = 1024

	// loginMaxWaiting is how many logins from one address may wait for
	// their turn. A fleet manager signs in to a node several times at once,
	// and behind a reverse proxy everybody has the same address, so it is
	// well above what those need.
	loginMaxWaiting = 32
)

type loginAttempts struct {
	failures     int
	blockedUntil time.Time
	touched      time.Time
}

// loginTurn lets the logins of one address through one at a time.
type loginTurn struct {
	busy  chan struct{} // holds one value while a login is being checked
	users int           // the one being checked and those waiting
}

type loginThrottle struct {
	mu    sync.Mutex
	seen  map[string]*loginAttempts
	turns map[string]*loginTurn // only addresses with a login in progress
	now   func() time.Time      // replaced in tests
}

func newLoginThrottle() *loginThrottle {
	return &loginThrottle{seen: map[string]*loginAttempts{}, turns: map[string]*loginTurn{}, now: time.Now}
}

// retryAfter is how long this address must wait, or zero if it may try now.
func (t *loginThrottle) retryAfter(addr string) time.Duration {
	t.mu.Lock()
	defer t.mu.Unlock()
	rec, ok := t.seen[addr]
	if !ok {
		return 0
	}
	if wait := rec.blockedUntil.Sub(t.now()); wait > 0 {
		return wait
	}
	return 0
}

// enter waits until no other login from this address is being checked. The
// caller asks retryAfter again once in, because the logins before it may have
// failed, and calls leave when its own result is recorded. It returns false
// when too many are waiting already or ctx ends first.
func (t *loginThrottle) enter(ctx context.Context, addr string) (leave func(), ok bool) {
	t.mu.Lock()
	turn := t.turns[addr]
	if turn == nil {
		turn = &loginTurn{busy: make(chan struct{}, 1)}
		t.turns[addr] = turn
	}
	if turn.users > loginMaxWaiting {
		t.mu.Unlock()
		return nil, false
	}
	turn.users++
	t.mu.Unlock()

	done := func() {
		t.mu.Lock()
		defer t.mu.Unlock()
		if turn.users--; turn.users == 0 {
			delete(t.turns, addr)
		}
	}
	select {
	case turn.busy <- struct{}{}:
		return func() { <-turn.busy; done() }, true
	case <-ctx.Done():
		done()
		return nil, false
	}
}

// passwordCheck is what check answers. Ran false is the only outcome where
// the password was not looked at: the address has to wait, and Wait says for
// how long (zero when the queue of that address is full rather than blocked).
// With Ran true, Wait is the wait the failure just earned, for the log.
type passwordCheck struct {
	Ran  bool
	OK   bool
	Wait time.Duration
	Err  error
}

// check runs one password check for addr under the whole guard: the wait, one
// at a time per address, the wait again once in - the attempts ahead may have
// used the budget up - and the attempt counted either way.
//
// It exists because the panel checks the router's root password in three
// places, and only the login did all of that. The password change form did
// none of it, and the fleet handover counted its failures without taking its
// turn, so two of them answered faster than the login does and one of them
// answered forever (#1754).
func (t *loginThrottle) check(ctx context.Context, addr string, password func() (bool, error)) passwordCheck {
	if wait := t.retryAfter(addr); wait > 0 {
		return passwordCheck{Wait: wait}
	}
	leave, ok := t.enter(ctx, addr)
	if !ok {
		return passwordCheck{}
	}
	defer leave()
	if wait := t.retryAfter(addr); wait > 0 {
		return passwordCheck{Wait: wait}
	}
	good, err := password()
	if err != nil {
		return passwordCheck{Ran: true, Err: err}
	}
	if !good {
		return passwordCheck{Ran: true, Wait: t.failed(addr)}
	}
	t.succeeded(addr)
	return passwordCheck{Ran: true, OK: true}
}

// failed records a rejected attempt and returns how long the address must
// now wait before the next one.
func (t *loginThrottle) failed(addr string) time.Duration {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.now()
	rec, ok := t.seen[addr]
	if !ok {
		t.prune(now)
		rec = &loginAttempts{}
		t.seen[addr] = rec
	}
	rec.failures++
	rec.touched = now
	delay := loginDelay(rec.failures)
	rec.blockedUntil = now.Add(delay)
	return delay
}

// succeeded forgets an address: the budget is for consecutive failures, so
// getting in resets it.
func (t *loginThrottle) succeeded(addr string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.seen, addr)
}

// prune keeps the map bounded. Called only when adding an address, so the
// work is paid by whoever causes it. Call with t.mu held.
func (t *loginThrottle) prune(now time.Time) {
	for addr, rec := range t.seen {
		if now.Sub(rec.touched) > loginForget {
			delete(t.seen, addr)
		}
	}
	if len(t.seen) < loginMaxTracked {
		return
	}
	// Still full of live records: drop the least recently active, so an
	// attacker spraying addresses cannot push out everyone's state and
	// cannot grow the map either.
	var oldest string
	var oldestAt time.Time
	for addr, rec := range t.seen {
		if oldest == "" || rec.touched.Before(oldestAt) {
			oldest, oldestAt = addr, rec.touched
		}
	}
	delete(t.seen, oldest)
}

// loginDelay is the wait after n consecutive failures. Pure, so the policy
// can be read and tested without a clock: nothing, nothing, nothing, then
// 1s, 2s, 4s, 8s, 16s, and 30s from then on.
func loginDelay(failures int) time.Duration {
	n := failures - loginFreeAttempts
	if n <= 0 {
		return 0
	}
	if n > 8 {
		n = 8 // past the cap anyway, and shifting further overflows
	}
	if d := time.Second << (n - 1); d < loginMaxDelay {
		return d
	}
	return loginMaxDelay
}
