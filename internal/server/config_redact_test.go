package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gnacho/netgrip/internal/auth"
	"github.com/gnacho/netgrip/internal/modules"
)

const (
	redactOldID = "20261220-120000"
	redactNewID = "20261221-120000"
)

// redactExports are two versions of the same configs. Every secret value
// starts with OLD or NEW, so a test can look for them anywhere in a reply.
// The unnamed option is caught by the shape of its value alone.
func redactExports(v, channel string) map[string]string {
	return map[string]string{
		"wireless": "package wireless\n\nconfig wifi-device 'radio0'\n\toption channel '" + channel + "'\n\n" +
			"config wifi-iface 'main'\n\toption ssid 'home'\n\toption key '" + v + "wifikey'\n" +
			"\toption sae_password '" + v + "sae'\n\toption auth_secret '" + v + "radius'\n" +
			"\tlist r0kh 'aa:bb:cc:dd:ee:ff,nas," + v + "r0kh'\n",
		"network": "package network\n\nconfig interface 'wan'\n\toption proto 'pppoe'\n\toption mtu '1" + channel + "'\n" +
			"\toption password '" + v + "ppp'\n\nconfig interface 'wg0'\n\toption private_key '" + v + "private'\n" +
			"\toption vendor_blob '" + v + "aB3dE5gH7jK9mN1pQ3sT5'\n\nconfig wireguard_wg0\n\toption preshared_key '" + v + "shared'\n",
	}
}

type redactRig struct {
	server        *Server
	viewer, owner string
}

func newRedactRig(t *testing.T) redactRig {
	t.Helper()
	s := newTokenServer(t)
	snaps := t.TempDir()
	t.Cleanup(modules.SetSnapshotDirForTest(snaps))
	modules.InvalidateKey("drift")
	t.Cleanup(func() { modules.InvalidateKey("drift") })

	before, after := redactExports("OLD", "36"), redactExports("NEW", "44")
	bin := t.TempDir()
	write := func(dir, name, text string, mode os.FileMode) {
		t.Helper()
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), mode); err != nil {
			t.Fatal(err)
		}
	}
	// The drift compares the newest copy with the router, so the copy that
	// exists for the drift is the old one; the diff adds the second.
	for cfg := range before {
		write(filepath.Join(snaps, redactOldID), cfg+".uci", before[cfg], 0o644)
		write(bin, cfg+".export", after[cfg], 0o644)
	}
	write(bin, "uci", "#!/bin/sh\n[ \"$1\" = export ] && [ -f "+bin+"/\"$2\".export ] && exec cat "+bin+"/\"$2\".export\nexit 1\n", 0o755)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	rig := redactRig{server: s}
	var err error
	if rig.viewer, err = auth.AddToken("phone-ro", auth.RoleViewer); err != nil {
		t.Fatal(err)
	}
	if rig.owner, err = auth.AddToken("phone-rw", auth.RoleOwner); err != nil {
		t.Fatal(err)
	}
	return rig
}

func (rig redactRig) get(t *testing.T, path, token string) string {
	t.Helper()
	rec := doAs(t, rig.server, http.MethodGet, path, "", token)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s = %d %s", path, rec.Code, rec.Body.String())
	}
	return rec.Body.String()
}

func wantNoSecrets(t *testing.T, body string) {
	t.Helper()
	for _, v := range []string{"OLD", "NEW"} {
		if i := strings.Index(body, v); i >= 0 {
			t.Errorf("the reply carries a secret value: ...%s", body[max(0, i-30):min(len(body), i+20)])
		}
	}
}

func wantAll(t *testing.T, body string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q in %s", want, body)
		}
	}
}

// callers are the two roles that can read these routes: both get the same.
func (rig redactRig) callers() map[string]string {
	return map[string]string{"viewer": rig.viewer, "owner": rig.owner}
}

func TestSnapshotDiffHidesSecrets(t *testing.T) {
	rig := newRedactRig(t)
	// The second copy is a real one, taken from the running configuration.
	snap, err := modules.CreateSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	for role, token := range rig.callers() {
		t.Run(role, func(t *testing.T) {
			body := rig.get(t, "/api/config/diff?from="+redactOldID+"&to="+snap.ID, token)
			wantNoSecrets(t, body)
			var out struct {
				Diffs []modules.ConfigDiff `json:"diffs"`
			}
			if err := json.Unmarshal([]byte(body), &out); err != nil {
				t.Fatal(err)
			}
			if len(out.Diffs) != 2 {
				t.Fatalf("diffs = %+v, want network and wireless", out.Diffs)
			}
			for _, d := range out.Diffs {
				if got := strings.Count(d.After, "'(hidden, changed)'"); got != 4 {
					t.Errorf("%s: %d values marked as changed, want 4:\n%s", d.Config, got, d.After)
				}
			}
			wantAll(t, body, "option channel '36'", "option channel '44'", "option ssid 'home'", "option mtu '144'")
		})
	}
}

// Comparing with the running configuration must not store a copy: the router
// keeps two, so one more would push out the oldest.
func TestSnapshotDiffAgainstCurrentKeepsTheCopies(t *testing.T) {
	rig := newRedactRig(t)
	for _, token := range rig.callers() {
		body := rig.get(t, "/api/config/diff?from="+redactOldID+"&to=current", token)
		wantNoSecrets(t, body)
		wantAll(t, body, "option channel '36'", "option channel '44'")
	}
	if snaps := modules.ListSnapshots(); len(snaps) != 1 || snaps[0].ID != redactOldID {
		t.Errorf("stored copies = %+v, want only %s", snaps, redactOldID)
	}
}

func TestSnapshotDiffRejectsAMissingCopy(t *testing.T) {
	rig := newRedactRig(t)
	rec := doAs(t, rig.server, http.MethodGet, "/api/config/diff?from="+redactNewID+"&to=current", "", rig.owner)
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "snapshot not found") {
		t.Errorf("diff of a missing copy = %d %s, want 404 snapshot not found", rec.Code, rec.Body.String())
	}
}

func TestDriftHidesSecrets(t *testing.T) {
	rig := newRedactRig(t)
	for role, token := range rig.callers() {
		t.Run(role, func(t *testing.T) {
			body := rig.get(t, "/api/drift", token)
			wantNoSecrets(t, body)
			wantAll(t, body, "option key '(hidden)'", "option key '(hidden, changed)'", "option private_key '(hidden, changed)'",
				"option vendor_blob '(hidden, changed)'", "option channel '36'", "option channel '44'")
		})
	}
}

func TestFleetDriftHidesSecrets(t *testing.T) {
	rig := newRedactRig(t)
	// A member on an earlier version answers with the values in clear.
	member := http.NewServeMux()
	member.HandleFunc("/api/login", func(w http.ResponseWriter, _ *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "netgrip_http_session", Value: "ok", Path: "/"})
		w.WriteHeader(http.StatusNoContent)
	})
	member.HandleFunc("/api/config/snapshot", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("{}"))
	})
	member.HandleFunc("/api/drift", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(modules.DriftProbe{HasBaseline: true, SnapshotID: redactOldID, Changes: 1,
			Configs: []modules.DriftConfig{{Config: "network", Lines: []modules.DriftLine{
				{Kind: "added", Text: "\toption password 'NEWmember'"},
				{Kind: "added", Text: "\toption metric '10'"},
			}}}})
	})
	srv := httptest.NewServer(member)
	t.Cleanup(srv.Close)
	t.Cleanup(modules.SetFleetConfigPathForTest(filepath.Join(t.TempDir(), "fleet.json")))
	if err := modules.SaveFleetConfig(modules.FleetConfig{Manager: true, Nodes: []modules.FleetNode{
		{ID: "ap1", Name: "AP 1", Address: srv.URL, Password: "good"},
	}}); err != nil {
		t.Fatal(err)
	}

	for role, token := range rig.callers() {
		t.Run(role, func(t *testing.T) {
			body := rig.get(t, "/api/fleet/drift", token)
			wantNoSecrets(t, body)
			wantAll(t, body, "option password '(hidden, changed)'", "option metric '10'", "option private_key '(hidden, changed)'", `"drifted":2`)
		})
	}

	// Taking a baseline answers with the member's drift as well.
	rec := doAs(t, rig.server, http.MethodPost, "/api/fleet/drift/baseline", `{"id":"ap1"}`, rig.owner)
	if rec.Code != http.StatusOK {
		t.Fatalf("baseline = %d %s", rec.Code, rec.Body.String())
	}
	wantNoSecrets(t, rec.Body.String())
	wantAll(t, rec.Body.String(), "option password '(hidden, changed)'")
}
