package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// Per-device tokens (#947). The panel's own session cookie is tied to the
// router password, so a paired phone holding one is root and revoking it
// means changing the password for everybody. These tokens are independent of
// the password: named, hashed at rest, one role each, and deleted one at a
// time.
//
// Roles:
//
//	owner  everything the panel allows.
//	viewer read only: every non-GET request is refused in the middleware,
//	       except POST /api/fleet/pair for viewer tokens on peers (#1494).
type Role string

const (
	RoleOwner  Role = "owner"
	RoleViewer Role = "viewer"
)

// RoleValid reports whether r is a role this package issues.
func (r Role) RoleValid() bool {
	return r == RoleOwner || r == RoleViewer
}

// Token is one entry as stored. Hash is the hex sha256 of the token as the
// client sent it; the plaintext is shown once, when it is created.
type Token struct {
	Name    string `json:"name"`
	Role    Role   `json:"role"`
	Hash    string `json:"hash"`
	Created int64  `json:"created"`
}

// tokensPath is a variable so tests point it at a temp dir: the panel runs
// as root, the test suite does not.
var tokensPath = "/etc/netgrip.tokens"

// tokensMu serializes the load-modify-save cycles of the registry (#1598).
// Lookups do not take it: saveTokens renames, so they read a whole file. It
// is a leaf lock: nothing else is locked while it is held.
var tokensMu sync.Mutex

var tokenName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,39}$`)

// TokensPath is where the token registry lives. Empty means the default.
func TokensPath() string { return tokensPath }

// SetTokensPathForTest points the registry at path for the test's duration.
func SetTokensPathForTest(path string) func() {
	old := tokensPath
	tokensPath = path
	return func() { tokensPath = old }
}

func hashToken(plain string) string {
	sum := sha256.Sum256([]byte(plain))
	return hex.EncodeToString(sum[:])
}

// LoadTokens reads the registry. A missing file is an empty registry, not an
// error: every router starts without tokens.
func LoadTokens() ([]Token, error) {
	data, err := os.ReadFile(tokensPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		return nil, nil
	}
	var list []Token
	if err := json.Unmarshal(data, &list); err != nil {
		return nil, fmt.Errorf("parse %s: %w", tokensPath, err)
	}
	return list, nil
}

// saveTokens replaces the registry. The caller holds tokensMu, which also
// guards the fixed temp name.
func saveTokens(list []Token) error {
	sort.Slice(list, func(i, j int) bool { return list[i].Name < list[j].Name })
	data, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	tmp := tokensPath + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, tokensPath)
}

// AddToken creates a token for name and returns the plaintext, which is never
// stored. Names are unique so revocation by name is unambiguous.
func AddToken(name string, role Role) (string, error) {
	if !tokenName.MatchString(name) {
		return "", errors.New("name must be 1-40 letters, digits, dots, dashes or underscores")
	}
	if !role.RoleValid() {
		return "", errors.New("role must be owner or viewer")
	}
	tokensMu.Lock()
	defer tokensMu.Unlock()
	list, err := LoadTokens()
	if err != nil {
		return "", err
	}
	for _, t := range list {
		if t.Name == name {
			return "", fmt.Errorf("a token named %q already exists", name)
		}
	}
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	plain := "ngt_" + hex.EncodeToString(buf)
	list = append(list, Token{
		Name:    name,
		Role:    role,
		Hash:    hashToken(plain),
		Created: time.Now().Unix(),
	})
	if err := saveTokens(list); err != nil {
		return "", err
	}
	return plain, nil
}

// LookupToken resolves a plaintext token to its entry. The comparison is
// constant time and every entry is checked, so timing does not leak where in
// the registry the match was.
func LookupToken(plain string) (Token, bool) {
	if plain == "" {
		return Token{}, false
	}
	list, err := LoadTokens()
	if err != nil {
		return Token{}, false
	}
	want := hashToken(plain)
	var found Token
	ok := false
	for _, t := range list {
		if subtle.ConstantTimeCompare([]byte(t.Hash), []byte(want)) == 1 {
			found, ok = t, true
		}
	}
	return found, ok
}

// ListTokens returns the registry without hashes, for the CLI and the API.
func ListTokens() ([]Token, error) {
	list, err := LoadTokens()
	if err != nil {
		return nil, err
	}
	out := make([]Token, 0, len(list))
	for _, t := range list {
		t.Hash = ""
		out = append(out, t)
	}
	return out, nil
}

// DeleteToken removes the named token. Deleting an absent name is not an
// error: the result the caller cares about is "that token no longer works".
func DeleteToken(name string) error {
	tokensMu.Lock()
	defer tokensMu.Unlock()
	list, err := LoadTokens()
	if err != nil {
		return err
	}
	kept := list[:0]
	for _, t := range list {
		if t.Name != name {
			kept = append(kept, t)
		}
	}
	return saveTokens(kept)
}

// RedactToken shortens a token for logs: enough to tell two apart, not
// enough to use.
func RedactToken(plain string) string {
	if len(plain) <= 12 {
		return "***"
	}
	return plain[:8] + "..." + plain[len(plain)-4:]
}

// PairLink is what the phone scans or pastes. The token travels in the link,
// so the link is a secret: it must not be logged and it is shown once.
func PairLink(baseURL, token, name string) string {
	return PairLinkWith(baseURL, "", token, name, "")
}

// PairLinkWith adds two optional parameters, which older clients ignore: the
// address the phone should use when it is away from the LAN, and the SHA-256
// of the certificate the panel serves. With it the phone can tell this router
// from an impostor before it sends the token (#1491). The fingerprint is left
// out when both addresses are plain HTTP: there is no certificate to compare.
func PairLinkWith(baseURL, externalURL, token, name, fingerprint string) string {
	q := "u=" + url.QueryEscape(strings.TrimRight(baseURL, "/")) +
		"&t=" + url.QueryEscape(token) +
		"&n=" + url.QueryEscape(name)
	if external := strings.TrimRight(strings.TrimSpace(externalURL), "/"); external != "" {
		q += "&e=" + url.QueryEscape(external)
	}
	if fingerprint != "" && strings.Contains(strings.ToLower(baseURL+" "+externalURL), "https://") {
		q += "&f=" + strings.ToLower(strings.ReplaceAll(fingerprint, ":", ""))
	}
	return "netgrip://pair?" + q
}
