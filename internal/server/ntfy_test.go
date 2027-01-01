package server

import (
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gnacho/netgrip/internal/modules"
)

// An empty token keeps the stored one, but only for the server it was
// entered for.
func TestNtfyTokenIsNotCarriedToAnotherServer(t *testing.T) {
	for _, c := range []struct{ name, stored, server, token, want string }{
		{"same server", "https://ntfy.example.com", "https://ntfy.example.com/", "", "tk_stored"},
		{"server not sent", "https://ntfy.example.com", "", "", "tk_stored"},
		{"default server spelled out", "", "https://ntfy.sh", "", "tk_stored"},
		{"another server", "https://ntfy.example.com", "https://ntfy.example.net", "", ""},
		{"same host without TLS", "https://ntfy.example.com", "http://ntfy.example.com", "", ""},
		{"another server and its token", "https://ntfy.example.com", "https://ntfy.example.net", "tk_new", "tk_new"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Cleanup(modules.SetNtfyConfigPathForTest(filepath.Join(t.TempDir(), "ntfy.json")))
			if err := modules.SaveNtfyConfig(modules.NtfyConfig{Server: c.stored, Topic: "alerts", Token: "tk_stored"}); err != nil {
				t.Fatal(err)
			}
			body := `{"server":"` + c.server + `","token":"` + c.token + `"}`
			w := httptest.NewRecorder()
			(&Server{}).handleNtfySet(w, httptest.NewRequest("POST", "/api/ntfy", strings.NewReader(body)))
			if w.Code != 200 {
				t.Fatalf("status = %d %s", w.Code, w.Body.String())
			}
			if got := modules.LoadNtfyConfig().Token; got != c.want {
				t.Errorf("token = %q, want %q", got, c.want)
			}
		})
	}
}
