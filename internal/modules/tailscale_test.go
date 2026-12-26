package modules

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckTSServer(t *testing.T) {
	for in, want := range map[string]string{"": "", " https://HS.example.com/ ": "https://hs.example.com", "https://hs.example.com:8443": "https://hs.example.com:8443"} {
		if got, err := checkTSServer(in, "hskey-auth-abc"); err != nil || got != want {
			t.Errorf("%q = %q, %v", in, got, err)
		}
	}
	for _, in := range []string{"http://hs.example.com", "hs.example.com", "https://hs.example.com/admin", "https://a:b@hs.example.com", "https://"} {
		if _, err := checkTSServer(in, ""); err == nil {
			t.Errorf("%q accepted", in)
		}
	}
	if _, err := checkTSServer("", "two words"); err == nil {
		t.Error("a key with a space was accepted")
	}
}

// Output of tailscale 1.106.4 against Headscale 0.29.9.
func TestTSAuthURLBelongsToTheServer(t *testing.T) {
	out := "\nTo authenticate, visit:\n\n\thttps://hs.example.com/register/hskey-authreq-0_Eq\n\ntimeout waiting for Tailscale service"
	if got := tsAuthURL(out, "https://hs.example.com"); got != "https://hs.example.com/register/hskey-authreq-0_Eq" {
		t.Errorf("url = %q", got)
	}
	if got := tsAuthURL(out, ""); got != "" {
		t.Errorf("a link to somewhere else: %q", got)
	}
}

// fakeTailscale records its calls. It is logged in to hs.example.com, and
// rejects every key.
func fakeTailscale(t *testing.T, state string) string {
	t.Helper()
	dir := t.TempDir()
	calls := filepath.Join(dir, "calls")
	script := `#!/bin/sh
echo "$*" >> ` + calls + `
case "$1 $2" in
"status --json") echo '{"BackendState":"` + state + `"}' ;;
"debug prefs") echo '{"ControlURL":"https://hs.example.com"}' ;;
"switch --list") printf 'ID    Tailnet  Account\nb0d2  hs.example.com  me*\nffff  other  you\n' ;;
login*) for a; do case "$a" in --auth-key=file:*) cat "${a#--auth-key=file:}" >> ` + calls + `; echo >> ` + calls + ` ;; esac; done
	echo 'backend error: invalid key'; exit 1 ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "tailscale"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":/bin:/usr/bin")
	return calls
}

func TestTSProbeSaysWhichServer(t *testing.T) {
	fakeTailscale(t, "Running")
	if p := ProbeTailscale(); p.LoginServer != "https://hs.example.com" {
		t.Errorf("probe = %+v", p)
	}
}

func TestTSCurrentProfile(t *testing.T) {
	fakeTailscale(t, "Running")
	if got := tsCurrentProfile(); got != "b0d2" {
		t.Errorf("profile = %q", got)
	}
}

func TestTSLoginURLWithOwnServerDoesNotUseUp(t *testing.T) {
	calls := fakeTailscale(t, "NeedsLogin")
	ProbeTailscale()
	got, _ := os.ReadFile(calls)
	if s := string(got); strings.Contains(s, "up ") || !strings.Contains(s, "login --timeout=5s --login-server=https://hs.example.com --accept-dns=false") {
		t.Errorf("calls:\n%s", s)
	}
}

func TestTSLoginAgainKeepsTheSettings(t *testing.T) {
	now := tsPrefs{ControlURL: "https://hs.example.com", RunSSH: true, AdvertiseRoutes: []string{"192.168.1.0/24", "10.0.0.0/8"}}
	if s := strings.Join(tsLoginArgs("https://hs.example.com", "5s", now), " "); !strings.Contains(s, "--advertise-routes=192.168.1.0/24,10.0.0.0/8") || !strings.Contains(s, "--ssh") {
		t.Errorf("same server: %s", s)
	}
	if s := strings.Join(tsLoginArgs("https://other.example.com", "5s", now), " "); strings.Contains(s, "advertise") || strings.Contains(s, "--ssh") {
		t.Errorf("another server: %s", s)
	}
}
