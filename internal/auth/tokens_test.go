package auth

import (
	"crypto/rand"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

func tokensAt(t *testing.T) string {
	t.Helper()
	path := t.TempDir() + "/netgrip.tokens"
	restore := SetTokensPathForTest(path)
	t.Cleanup(restore)
	return path
}

func TestAddTokenReturnsPlaintextOnceAndStoresOnlyItsHash(t *testing.T) {
	path := tokensAt(t)
	plain, err := AddToken("phone", RoleViewer)
	if err != nil {
		t.Fatalf("AddToken: %v", err)
	}
	if !strings.HasPrefix(plain, "ngt_") || len(plain) < 30 {
		t.Fatalf("plain = %q, want a prefixed random token", plain)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read registry: %v", err)
	}
	if strings.Contains(string(raw), plain) {
		t.Fatal("the plaintext token was written to disk")
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %o, want 600", info.Mode().Perm())
	}
	entry, ok := LookupToken(plain)
	if !ok || entry.Name != "phone" || entry.Role != RoleViewer {
		t.Fatalf("LookupToken = %+v, %v", entry, ok)
	}
}

func TestAddTokenRejectsADuplicateName(t *testing.T) {
	tokensAt(t)
	if _, err := AddToken("phone", RoleViewer); err != nil {
		t.Fatalf("first: %v", err)
	}
	if _, err := AddToken("phone", RoleOwner); err == nil {
		t.Fatal("a duplicate name was accepted")
	}
}

func TestAddTokenRejectsBadNamesAndRoles(t *testing.T) {
	tokensAt(t)
	for _, name := range []string{"", "with space", "a/b", strings.Repeat("x", 41)} {
		if _, err := AddToken(name, RoleViewer); err == nil {
			t.Fatalf("name %q was accepted", name)
		}
	}
	if _, err := AddToken("phone", Role("admin")); err == nil {
		t.Fatal("an unknown role was accepted")
	}
}

func TestListHidesHashesAndDeleteKillsTheToken(t *testing.T) {
	tokensAt(t)
	plain, err := AddToken("phone", RoleViewer)
	if err != nil {
		t.Fatalf("AddToken: %v", err)
	}
	list, err := ListTokens()
	if err != nil || len(list) != 1 {
		t.Fatalf("ListTokens = %v, %v", list, err)
	}
	if list[0].Hash != "" {
		t.Fatal("ListTokens exposed the hash")
	}
	if err := DeleteToken("phone"); err != nil {
		t.Fatalf("DeleteToken: %v", err)
	}
	if _, ok := LookupToken(plain); ok {
		t.Fatal("a deleted token still authenticates")
	}
	if err := DeleteToken("phone"); err != nil {
		t.Fatalf("deleting an absent name must not fail: %v", err)
	}
}

func TestLookupTokenRejectsEmptyAndUnknown(t *testing.T) {
	tokensAt(t)
	if _, ok := LookupToken(""); ok {
		t.Fatal("an empty token was accepted")
	}
	if _, ok := LookupToken("ngt_deadbeef"); ok {
		t.Fatal("an unknown token was accepted")
	}
}

func TestPairLinkEncodesEveryField(t *testing.T) {
	link := PairLink("http://192.168.1.1:8090/", "ngt_abc", "Casa de Nacho")
	if !strings.HasPrefix(link, "netgrip://pair?") {
		t.Fatalf("link = %q", link)
	}
	for _, want := range []string{"u=http%3A%2F%2F192.168.1.1%3A8090", "t=ngt_abc", "n=Casa+de+Nacho"} {
		if !strings.Contains(link, want) {
			t.Fatalf("link %q does not carry %q", link, want)
		}
	}
	if strings.Contains(link, "e=") {
		t.Fatalf("link without an external URL carries e=: %q", link)
	}
}

func TestPairLinkKeepsTheExternalURL(t *testing.T) {
	link := PairLinkWith("http://192.168.1.1:8090", "https://mandor.cloudless.club/", "ngt_abc", "casa", "")
	if !strings.Contains(link, "e=https%3A%2F%2Fmandor.cloudless.club") {
		t.Fatalf("link %q does not carry the external URL", link)
	}
	if strings.Contains(link, "cloudless.club%2F") {
		t.Fatalf("link %q keeps the trailing slash", link)
	}
}

func TestPairLinkCarriesTheFingerprintOnlyOverHTTPS(t *testing.T) {
	if link := PairLinkWith("https://192.168.1.1", "", "ngt_abc", "casa", "AB:CD:01"); !strings.HasSuffix(link, "&f=abcd01") {
		t.Fatalf("link = %q", link)
	}
	for _, link := range []string{
		PairLinkWith("http://192.168.1.1:8090", "", "ngt_abc", "casa", "AB:CD:01"),
		PairLinkWith("https://192.168.1.1", "", "ngt_abc", "casa", ""),
	} {
		if strings.Contains(link, "&f=") {
			t.Fatalf("link %q carries a fingerprint", link)
		}
	}
}

// A pairing and a revocation arriving together both have to stick (#1598):
// each one rewrites the whole registry from what it read.
func TestConcurrentAddAndDeleteBothStick(t *testing.T) {
	path := tokensAt(t)
	const rounds = 100
	lost, revived, failed := 0, 0, 0
	for i := 0; i < rounds; i++ {
		oldName, newName := fmt.Sprintf("old-%d", i), fmt.Sprintf("new-%d", i)
		revoked, err := AddToken(oldName, RoleOwner)
		if err != nil {
			t.Fatalf("AddToken: %v", err)
		}
		var (
			wg             sync.WaitGroup
			created        string
			addErr, delErr error
		)
		start := make(chan struct{})
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			created, addErr = AddToken(newName, RoleViewer)
		}()
		go func() {
			defer wg.Done()
			<-start
			delErr = DeleteToken(oldName)
		}()
		close(start)
		wg.Wait()

		if addErr != nil || delErr != nil {
			failed++
		}
		if _, ok := LookupToken(created); addErr == nil && !ok {
			lost++
		}
		if _, ok := LookupToken(revoked); delErr == nil && ok {
			revived++
		}
		// Start every round from the same small registry.
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	if lost+revived+failed > 0 {
		t.Fatalf("%d rounds: %d created tokens lost, %d revoked tokens still valid, %d rounds with errors",
			rounds, lost, revived, failed)
	}
}

func TestTokenRegistryStaysPrivateAcrossRewrites(t *testing.T) {
	path := tokensAt(t)
	for _, name := range []string{"phone", "tablet"} {
		if _, err := AddToken(name, RoleViewer); err != nil {
			t.Fatalf("AddToken: %v", err)
		}
	}
	if err := DeleteToken("phone"); err != nil {
		t.Fatalf("DeleteToken: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Fatalf("mode = %o, want 600", mode)
	}
}

type gatedReader struct {
	inner            io.Reader
	entered, release chan struct{}
	once             bool
}

func (g *gatedReader) Read(p []byte) (int, error) {
	if !g.once {
		g.once = true
		close(g.entered)
		<-g.release
	}
	return g.inner.Read(p)
}

// A revocation that lands while a pairing is between its read and its write
// must not be undone by that write (#1598).
func TestRevokeDuringAPairingStaysRevoked(t *testing.T) {
	tokensAt(t)
	revoked, err := AddToken("old", RoleOwner)
	if err != nil {
		t.Fatalf("AddToken: %v", err)
	}
	gate := &gatedReader{inner: rand.Reader, entered: make(chan struct{}), release: make(chan struct{})}
	rand.Reader = gate
	t.Cleanup(func() { rand.Reader = gate.inner })

	addDone, delDone := make(chan error, 1), make(chan error, 1)
	var created string
	go func() {
		var err error
		created, err = AddToken("new", RoleViewer)
		addDone <- err
	}()
	<-gate.entered // the pairing has read the registry and not written it yet
	go func() { delDone <- DeleteToken("old") }()

	// Unserialized, the revocation finishes here and the pairing then writes
	// the old token back. Serialized, it waits for the pairing. The outcome
	// below does not depend on how long this takes.
	var delErr error
	finished := false
	select {
	case delErr = <-delDone:
		finished = true
	case <-time.After(100 * time.Millisecond):
	}
	close(gate.release)
	if err := <-addDone; err != nil {
		t.Fatalf("AddToken: %v", err)
	}
	if !finished {
		delErr = <-delDone
	}
	if delErr != nil {
		t.Fatalf("DeleteToken: %v", delErr)
	}
	if _, ok := LookupToken(revoked); ok {
		t.Fatal("the revoked token is valid again")
	}
	if _, ok := LookupToken(created); !ok {
		t.Fatal("the new token was lost")
	}
}
