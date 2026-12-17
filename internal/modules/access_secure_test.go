package modules

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The secure view has to describe the listener that is really answering, not
// the configuration: a panel configured for HTTPS but started without it was
// the state the field incident produced.
func TestFillSecure(t *testing.T) {
	plain := &AccessProbe{
		Panel: PanelAccess{HTTPPort: 8090},
		Web:   WebAccess{Installed: true, Enabled: true, HTTPPort: 80, HTTPListening: true},
	}
	fillSecure(plain)
	if plain.Secure.Enabled {
		t.Fatal("panel and LuCI on plain HTTP must not read as secure")
	}
	if plain.Secure.Recommended {
		t.Fatal("plain HTTP cannot be the recommended setup")
	}
	if len(plain.Secure.Plain) != 2 {
		t.Fatalf("want 2 plain accesses, got %d: %+v", len(plain.Secure.Plain), plain.Secure.Plain)
	}
	if plain.Secure.Plain[0] != (PlainAccess{Service: "panel", Port: 8090}) {
		t.Fatalf("panel plain access = %+v", plain.Secure.Plain[0])
	}
	if plain.Secure.Plain[1] != (PlainAccess{Service: "web", Port: 80}) {
		t.Fatalf("web plain access = %+v", plain.Secure.Plain[1])
	}

	secure := &AccessProbe{
		Panel: PanelAccess{HTTPPort: 443, HTTPSEnabled: true, ServingPort: 443, ServingHTTPS: true},
		Web:   WebAccess{Installed: true, Enabled: true, HTTPPort: 8080, HTTPListening: true, HTTPSPort: 4443, ForceHTTPS: true},
	}
	fillSecure(secure)
	if !secure.Secure.Enabled || len(secure.Secure.Plain) != 0 {
		t.Fatalf("everything ciphered must be enabled with no plain accesses: %+v", secure.Secure)
	}
	if !secure.Secure.Recommended {
		t.Fatalf("443 HTTPS plus LuCI 8080/4443 with redirect is the recommended setup: %+v", secure.Secure)
	}

	// The previous layout left LuCI HTTP on 80 while NetGrip's :80 redirect
	// could not bind: secure, but not the recommended setup (#1301).
	oldLayout := &AccessProbe{
		Panel: PanelAccess{HTTPPort: 443, HTTPSEnabled: true, ServingPort: 443, ServingHTTPS: true},
		Web:   WebAccess{Installed: true, Enabled: true, HTTPPort: 80, HTTPListening: true, HTTPSPort: 4443, ForceHTTPS: true},
	}
	fillSecure(oldLayout)
	if !oldLayout.Secure.Enabled {
		t.Fatalf("everything ciphered must still read as secure: %+v", oldLayout.Secure)
	}
	if oldLayout.Secure.Recommended {
		t.Fatal("LuCI holding HTTP 80 is not the recommended layout; 8080 is")
	}

	// Configured HTTPS but serving plain: the running listener wins.
	liar := &AccessProbe{
		Panel: PanelAccess{HTTPPort: 443, HTTPSEnabled: true, ServingPort: 8090, ServingHTTPS: false},
	}
	fillSecure(liar)
	if liar.Secure.Enabled || liar.Secure.Recommended || len(liar.Secure.Plain) != 1 || liar.Secure.Plain[0].Port != 8090 {
		t.Fatalf("plain listener was reported as secure: %+v", liar.Secure)
	}

	// LuCI installed but stopped promises nothing: it is not an access.
	stopped := &AccessProbe{
		Panel: PanelAccess{HTTPPort: 443, HTTPSEnabled: true, ServingPort: 443, ServingHTTPS: true},
		Web:   WebAccess{Installed: true, Enabled: false, HTTPPort: 80, HTTPListening: true},
	}
	fillSecure(stopped)
	if !stopped.Secure.Enabled || !stopped.Secure.Recommended {
		t.Fatalf("a stopped uhttpd must not stop the panel side from being recommended: %+v", stopped.Secure)
	}

	// The 80 is a display default. A uhttpd with no HTTP listener is not
	// serving a login there, and the warning must not invent one.
	onlyTLS := &AccessProbe{
		Panel: PanelAccess{HTTPPort: 443, HTTPSEnabled: true, ServingPort: 443, ServingHTTPS: true},
		Web:   WebAccess{Installed: true, Enabled: true, HTTPPort: 80, HTTPListening: false, HTTPSPort: 443},
	}
	fillSecure(onlyTLS)
	if !onlyTLS.Secure.Enabled {
		t.Fatalf("a missing HTTP listener was reported as plain access: %+v", onlyTLS.Secure)
	}
	if onlyTLS.Secure.Recommended {
		t.Fatal("LuCI on 443 is not the recommended 4443 layout")
	}
}

// A secure router has no plain accesses. The slice must still travel as [],
// never as null: the card reads plain.length and a null took the whole access
// card down with "cannot read properties of null".
func TestEmptyPlainSerializesAsList(t *testing.T) {
	p := &AccessProbe{
		Panel: PanelAccess{HTTPPort: 443, HTTPSEnabled: true, ServingPort: 443, ServingHTTPS: true},
		Web:   WebAccess{Installed: true, Enabled: true, HTTPListening: false},
	}
	fillSecure(p)
	if p.Secure.Plain == nil {
		t.Fatal("Plain must be an empty slice, not nil")
	}
	b, err := json.Marshal(p.Secure)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(b), `"plain":[]`) {
		t.Fatalf("plain must serialize as [], got %s", b)
	}
}

func TestHardenedWebState(t *testing.T) {
	in := WebState{HTTPPort: 80, HTTPSPort: 443, ForceHTTPS: false, Cert: "/etc/uhttpd.crt", Key: "/etc/uhttpd.key"}
	out := HardenedWebState(in)
	if out.HTTPSPort != 4443 {
		t.Fatalf("HTTPS port = %d, want 4443", out.HTTPSPort)
	}
	if out.HTTPPort != 8080 {
		t.Fatalf("HTTP port = %d, want 8080 (port 80 belongs to the panel redirect)", out.HTTPPort)
	}
	if !out.ForceHTTPS {
		t.Fatal("the HTTP listener must redirect once secure access is on")
	}
	if out.Cert != in.Cert || out.Key != in.Key {
		t.Fatalf("hardening changed more than the listeners: %+v", out)
	}

	// A router that never served HTTP must not get a new listener opened.
	noHTTP := HardenedWebState(WebState{HTTPSPort: 443})
	if noHTTP.HTTPPort != 0 {
		t.Fatalf("HTTP port = %d, want 0 (no listener)", noHTTP.HTTPPort)
	}
}

func TestWebStateOpsCarriesThePair(t *testing.T) {
	ops := webStateOps(WebState{
		HTTPPort: 8080, HTTPSPort: 4443, ForceHTTPS: true,
		Cert: "/etc/netgrip/ssl/luci-cert.pem", Key: "/etc/netgrip/ssl/luci-key.pem",
	})
	found := map[string]string{}
	for _, op := range ops {
		if len(op.Args) >= 2 && (op.Kind == "uci_set" || op.Kind == "uci_delete") {
			found[op.Args[0]] = strings.Join(op.Args[1:], "=")
		}
	}
	if found["uhttpd.main.listen_https"] != "0.0.0.0:4443 [::]:4443" {
		t.Fatalf("listen_https op = %q", found["uhttpd.main.listen_https"])
	}
	if found["uhttpd.main.listen_http"] != "0.0.0.0:8080 [::]:8080" {
		t.Fatalf("listen_http op = %q", found["uhttpd.main.listen_http"])
	}
	if found["uhttpd.main.redirect_https"] != "1" {
		t.Fatalf("redirect op = %q", found["uhttpd.main.redirect_https"])
	}
	if found["uhttpd.main.cert"] != "/etc/netgrip/ssl/luci-cert.pem" {
		t.Fatalf("cert op = %q", found["uhttpd.main.cert"])
	}
	if _, ok := found["uhttpd.main.key"]; !ok {
		t.Fatal("key op missing")
	}
}

// A pending window that moved both doors must put both back. Restoring only
// the panel would leave LuCI on a port the previous scheme does not use.
func TestPanelWatchdogScriptRestoresWeb(t *testing.T) {
	from := WebState{
		HTTPPort: 80, HTTPSPort: 443, ForceHTTPS: false,
		Cert: "/etc/uhttpd.crt", Key: "/etc/uhttpd.key",
	}
	p := &PanelPending{
		ID: "abcd1234efab", FromPort: 8090, FromHTTPS: false,
		ToPort: 443, ToHTTPS: true,
		FromWeb: pendingFromWebState(from),
	}
	script := panelWatchdogScript(p)
	for _, want := range []string{
		"uci set uhttpd.main.listen_http='0.0.0.0:80 [::]:80'",
		"uci set uhttpd.main.listen_https='0.0.0.0:443 [::]:443'",
		"uci set uhttpd.main.redirect_https='0'",
		"uci set uhttpd.main.cert='/etc/uhttpd.crt'",
		"uci commit uhttpd",
		"/etc/init.d/uhttpd restart",
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("watchdog script is missing %q:\n%s", want, script)
		}
	}
}

func TestPanelWatchdogScriptLeavesWebAloneWhenAbsent(t *testing.T) {
	p := &PanelPending{ID: "abcd1234efab", FromPort: 8090, ToPort: 443, ToHTTPS: true}
	script := panelWatchdogScript(p)
	if strings.Contains(script, "uhttpd") {
		t.Fatalf("a panel-only window must not touch uhttpd:\n%s", script)
	}
}

// #1261: the secure switch can be the first write to netgrip.main on a router
// that only ever ran the wizard. `uci set netgrip.main.port=443` fails with
// "Invalid argument" when the section does not exist, so RestorePanelState
// must declare it first, the same ensure applyNetgripConfig does.
func TestRestorePanelStateDeclaresMissingMainSection(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "calls.log")
	stub := "#!/bin/sh\necho \"$@\" >> " + log + "\ncase \"$1\" in -q) exit 1 ;; *) exit 0 ;; esac\n"
	if err := os.WriteFile(filepath.Join(dir, "uci"), []byte(stub), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)

	if err := RestorePanelState(PanelState{Port: 443, HTTPS: true}); err != nil {
		t.Fatalf("RestorePanelState: %v", err)
	}

	b, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	calls := strings.Split(strings.TrimSpace(string(b)), "\n")
	imp, set := -1, -1
	for i, c := range calls {
		switch {
		case strings.Contains(c, "-m import netgrip"):
			imp = i
		case strings.Contains(c, "set netgrip.main.port=443"):
			set = i
		}
	}
	if imp < 0 {
		t.Fatalf("the missing section was never declared; calls:\n%s", strings.Join(calls, "\n"))
	}
	if set < 0 {
		t.Fatalf("the port was never set; calls:\n%s", strings.Join(calls, "\n"))
	}
	if imp > set {
		t.Fatalf("the section must be declared before the port is set; calls:\n%s", strings.Join(calls, "\n"))
	}
}

func TestSecurePreviousRoundTrip(t *testing.T) {
	old := securePreviousPath
	securePreviousPath = filepath.Join(t.TempDir(), "secure-previous")
	t.Cleanup(func() { securePreviousPath = old })

	panel := PanelState{Port: 8090, HTTPS: false, Cert: "/etc/netgrip/ssl/cert.pem", Key: "/etc/netgrip/ssl/key.pem"}
	web := WebState{HTTPPort: 80, HTTPSPort: 443, ForceHTTPS: false, Cert: "/etc/uhttpd.crt", Key: "/etc/uhttpd.key"}
	if err := SaveSecurePrevious(panel, web, true); err != nil {
		t.Fatalf("save: %v", err)
	}
	if !SecurePreviousExists() {
		t.Fatal("saved state not found")
	}
	got, err := LoadSecurePrevious()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if got.Panel != panel || got.Web != web || !got.WebActive {
		t.Fatalf("round trip changed the state: %+v", got)
	}
	if err := ClearSecurePrevious(); err != nil {
		t.Fatalf("clear: %v", err)
	}
	if SecurePreviousExists() {
		t.Fatal("state still there after clear")
	}
}

// Confirming the switch-off means the saved previous state has been restored
// on purpose: keeping it would offer a restore to a state already in use.
func TestKeepSecureOffDropsPrevious(t *testing.T) {
	pinPendingPath(t)
	noWatchdog(t)
	old := securePreviousPath
	securePreviousPath = filepath.Join(t.TempDir(), "secure-previous")
	t.Cleanup(func() { securePreviousPath = old })

	if err := SaveSecurePrevious(PanelState{Port: 8090}, WebState{HTTPPort: 80}, false); err != nil {
		t.Fatalf("save: %v", err)
	}
	id, err := ArmPanelPendingWithWeb(
		PanelState{Port: 443, HTTPS: true},
		PanelState{Port: 8090},
		&WebState{HTTPSPort: 4443, ForceHTTPS: true},
		&WebState{HTTPSPort: 443},
		true,
	)
	if err != nil {
		t.Fatalf("arm: %v", err)
	}
	if err := KeepPanelChange(id); err != nil {
		t.Fatalf("keep: %v", err)
	}
	if SecurePreviousExists() {
		t.Fatal("confirming the switch-off must drop the saved previous state")
	}
}
