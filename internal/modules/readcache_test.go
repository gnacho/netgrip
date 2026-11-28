package modules

import (
	"errors"
	"testing"
	"time"
)

// A failed compute must not be cached: the next caller has to retry, or a
// two-second uci hiccup (the router busy with a commit) blanks every page
// that reads that package for the rest of the window (#862).
func TestCachedReadDoesNotCacheErrors(t *testing.T) {
	InvalidateKey("test|errcache")
	t.Cleanup(func() { InvalidateKey("test|errcache") })

	calls := 0
	compute := func() (string, error) {
		calls++
		if calls == 1 {
			return "", errors.New("uci busy")
		}
		return "firewall.@zone[0]=zone", nil
	}

	if _, err := CachedRead("test|errcache", time.Minute, compute); err == nil {
		t.Fatal("first call must return the compute error")
	}
	got, err := CachedRead("test|errcache", time.Minute, compute)
	if err != nil {
		t.Fatalf("the retry must reach the compute again, got cached error: %v", err)
	}
	if got == "" || calls != 2 {
		t.Fatalf("compute ran %d times (want 2) and returned %q", calls, got)
	}
}

// A successful read is still served from cache inside the ttl.
func TestCachedReadServesFreshValue(t *testing.T) {
	InvalidateKey("test|fresh")
	t.Cleanup(func() { InvalidateKey("test|fresh") })

	calls := 0
	compute := func() (int, error) { calls++; return 7, nil }
	for i := 0; i < 3; i++ {
		if v, err := CachedRead("test|fresh", time.Minute, compute); err != nil || v != 7 {
			t.Fatalf("call %d: v=%d err=%v", i, v, err)
		}
	}
	if calls != 1 {
		t.Fatalf("compute ran %d times, want 1", calls)
	}
}
