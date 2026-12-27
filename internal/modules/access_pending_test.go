package modules

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// pinPendingPath points the pending marker at a temp file for the test, so no
// test ever writes to /etc/netgrip.
func pinPendingPath(t *testing.T) {
	t.Helper()
	old := panelPendingPath
	panelPendingPath = filepath.Join(t.TempDir(), "panel-pending")
	t.Cleanup(func() { panelPendingPath = old })
}

// noWatchdog swaps the detached-watchdog launcher for a no-op, so arming a
// pending change never forks a shell that would sleep and touch the router.
func noWatchdog(t *testing.T) {
	t.Helper()
	old := armPanelWatchdog
	armPanelWatchdog = func(*PanelPending) {}
	t.Cleanup(func() { armPanelWatchdog = old })
}

// writePending writes a valid pending record with the given id.
func writePending(t *testing.T, id string) {
	t.Helper()
	p := &PanelPending{
		ID:          id,
		FromPort:    8090,
		FromHTTPS:   false,
		FromCert:    "/etc/netgrip/ssl/cert.pem",
		FromKey:     "/etc/netgrip/ssl/key.pem",
		ToPort:      443,
		ToHTTPS:     true,
		ToCert:      "/etc/uhttpd.crt",
		ToKey:       "/etc/uhttpd.key",
		ExpiresUnix: time.Now().Add(time.Minute).Unix(),
	}
	if err := writePanelPending(p); err != nil {
		t.Fatalf("write: %v", err)
	}
}

// The record must survive a write/read round trip: it is the bridge between
// the process that arms the window and the one that reads it after the
// restart.
func TestPanelPendingRoundTrip(t *testing.T) {
	pinPendingPath(t)
	p := &PanelPending{
		ID:          "abcd1234efab",
		FromPort:    8090,
		FromHTTPS:   false,
		FromCert:    "/etc/netgrip/ssl/cert.pem",
		FromKey:     "/etc/netgrip/ssl/key.pem",
		ToPort:      443,
		ToHTTPS:     true,
		ToCert:      "/etc/uhttpd.crt",
		ToKey:       "/etc/uhttpd.key",
		ExpiresUnix: time.Now().Add(time.Minute).Unix(),
	}
	if err := writePanelPending(p); err != nil {
		t.Fatalf("write: %v", err)
	}
	got, ok := readPanelPending()
	if !ok {
		t.Fatal("read back returned nothing pending")
	}
	if got.ID != p.ID || got.FromPort != p.FromPort || got.FromHTTPS != p.FromHTTPS ||
		got.FromCert != p.FromCert || got.FromKey != p.FromKey ||
		got.ToPort != p.ToPort || got.ToHTTPS != p.ToHTTPS ||
		got.ToCert != p.ToCert || got.ToKey != p.ToKey {
		t.Fatalf("round trip mismatch: got %+v, want %+v", got, p)
	}
}

// Keep and revert are keyed by id, so an old tab cannot confirm a newer
// change. A wrong id must fail; a keep with the right id clears the marker.
func TestPanelPendingIDValidation(t *testing.T) {
	pinPendingPath(t)
	writePending(t, "abcd1234efab")

	if err := KeepPanelChange("wrong"); err == nil {
		t.Error("KeepPanelChange with a wrong id must fail")
	}
	if err := RevertPanelChange("wrong"); err == nil {
		t.Error("RevertPanelChange with a wrong id must fail")
	}
	if err := KeepPanelChange("abcd1234efab"); err != nil {
		t.Fatalf("KeepPanelChange with the right id: %v", err)
	}
	if _, ok := readPanelPending(); ok {
		t.Error("marker must be gone after a keep")
	}
}

// The probe exposes the full pending state, so the ribbon can name the id and
// navigate back to the from address on revert.
func TestPanelPendingExposedInProbe(t *testing.T) {
	pinPendingPath(t)
	fakeUci(t, map[string]string{"netgrip.main.port": "443", "netgrip.main.https": "1"})
	writePending(t, "cafe12345678")

	probe := ProbeAccess()
	if probe.Panel.PendingID != "cafe12345678" {
		t.Errorf("PendingID = %q, want cafe12345678", probe.Panel.PendingID)
	}
	if probe.Panel.PendingFrom != 8090 {
		t.Errorf("PendingFrom = %d, want 8090", probe.Panel.PendingFrom)
	}
	if probe.Panel.PendingToPort != 443 {
		t.Errorf("PendingToPort = %d, want 443", probe.Panel.PendingToPort)
	}
	if !probe.Panel.PendingToHTTPS {
		t.Error("PendingToHTTPS must be true for a move to 443 over TLS")
	}
	if probe.Panel.PendingUntil == "" {
		t.Error("PendingUntil must be set")
	}
}

// A revert must restore port, https flag AND https_cert/https_key together,
// so a failed certificate swap cannot leave the previous scheme pointing at
// the new pair.
func TestRevertPanelOpsRestoreAllFourFields(t *testing.T) {
	p := &PanelPending{
		FromPort:  8090,
		FromHTTPS: true,
		FromCert:  "/etc/netgrip/ssl/cert.pem",
		FromKey:   "/etc/netgrip/ssl/key.pem",
	}
	ops := revertPanelOps(p)

	setVal := map[string]string{}
	for _, op := range ops {
		switch op.Kind {
		case "uci_set":
			setVal[op.Args[0]] = op.Args[1]
		case "uci_delete":
			setVal[op.Args[0]] = ""
		}
	}
	want := map[string]string{
		"netgrip.main.port":       "8090",
		"netgrip.main.https":      "1",
		"netgrip.main.https_cert": "/etc/netgrip/ssl/cert.pem",
		"netgrip.main.https_key":  "/etc/netgrip/ssl/key.pem",
	}
	for key, val := range want {
		got, ok := setVal[key]
		if !ok {
			t.Errorf("revert missing %s", key)
			continue
		}
		if got != val {
			t.Errorf("revert %s = %q, want %q", key, got, val)
		}
	}
}

// A certificate-only change (same port, same scheme) still arms a pending
// window and captures both pairs, so a swap that cannot be served reverts to
// the previous one.
func TestArmPanelPendingCertificateOnly(t *testing.T) {
	pinPendingPath(t)
	noWatchdog(t)
	from := PanelState{Port: 8090, HTTPS: true, Cert: "/etc/netgrip/ssl/old.pem", Key: "/etc/netgrip/ssl/old.key"}
	to := PanelState{Port: 8090, HTTPS: true, Cert: "/etc/netgrip/ssl/new.pem", Key: "/etc/netgrip/ssl/new.key"}

	id, err := ArmPanelPending(from, to)
	if err != nil {
		t.Fatalf("ArmPanelPending: %v", err)
	}
	if id == "" {
		t.Fatal("empty pending id")
	}
	p, ok := readPanelPending()
	if !ok {
		t.Fatal("no pending state written")
	}
	if p.FromPort != 8090 || p.ToPort != 8090 {
		t.Errorf("certificate-only change must keep the port: from=%d to=%d", p.FromPort, p.ToPort)
	}
	if !p.FromHTTPS || !p.ToHTTPS {
		t.Errorf("certificate-only change must keep the scheme: from=%v to=%v", p.FromHTTPS, p.ToHTTPS)
	}
	if p.FromCert != from.Cert || p.ToCert != to.Cert {
		t.Errorf("cert paths must be captured: from=%q to=%q", p.FromCert, p.ToCert)
	}
	if p.FromKey != from.Key || p.ToKey != to.Key {
		t.Errorf("key paths must be captured: from=%q to=%q", p.FromKey, p.ToKey)
	}
}

// The detached watchdog restores the previous cert/key paths and only ever
// reverts the change whose id is still in the marker.
func TestPanelWatchdogScriptEmbedsRevertAndID(t *testing.T) {
	p := &PanelPending{
		ID:        "beef1234cafe",
		FromPort:  8090,
		FromHTTPS: false,
		FromCert:  "/etc/netgrip/ssl/cert.pem",
		FromKey:   "/etc/netgrip/ssl/key.pem",
		ToPort:    443,
		ToHTTPS:   true,
	}
	s := panelWatchdogScript(p)
	for _, want := range []string{
		"beef1234cafe",
		"/etc/netgrip/ssl/cert.pem",
		"/etc/netgrip/ssl/key.pem",
		`grep -q "\"id\":\"$id\""`,
	} {
		if !strings.Contains(s, want) {
			t.Errorf("watchdog script missing %q\n---\n%s", want, s)
		}
	}
}

// A panel access change uses the same 30 s window as config changes, and the
// watchdog checks the new listener quickly and then waits out that window.
func TestPanelConfirmWindowIsThirtySeconds(t *testing.T) {
	if panelConfirmTimeout != 30*time.Second {
		t.Fatalf("panelConfirmTimeout = %v, want 30s", panelConfirmTimeout)
	}
	p := &PanelPending{ID: "beef1234cafe", FromPort: 8090, ToPort: 443, ToHTTPS: true}
	s := panelWatchdogScript(p)
	if strings.Contains(s, "sleep 45") {
		t.Fatalf("watchdog still waits 45 s before probing:\n%s", s)
	}
	if !strings.Contains(s, "while [ $i -lt 30 ]") {
		t.Fatalf("watchdog does not follow the 30 s window:\n%s", s)
	}
}

// An expired record must stop counting as pending without being deleted: the
// page polls this path every few seconds, and a delete here would cancel the
// revert the watchdog is about to run at the deadline.
func TestPanelPendingExpiryKeepsFileForWatchdog(t *testing.T) {
	pinPendingPath(t)
	p := &PanelPending{
		ID:          "expired12345",
		FromPort:    8090,
		ToPort:      443,
		ToHTTPS:     true,
		ExpiresUnix: time.Now().Add(-time.Minute).Unix(),
	}
	if err := writePanelPending(p); err != nil {
		t.Fatalf("write: %v", err)
	}
	if _, ok := PendingPanelChange(); ok {
		t.Error("an expired record must not be reported as pending")
	}
	if _, err := os.Stat(panelPendingPath); err != nil {
		t.Error("an expired record must stay on disk for the watchdog")
	}
}

// pinBoot points the boot-id and uptime readers at temporary files.
func pinBoot(t *testing.T, id string) {
	t.Helper()
	dir := t.TempDir()
	boot := filepath.Join(dir, "boot_id")
	if err := os.WriteFile(boot, []byte(id+"\n"), 0o600); err != nil {
		t.Fatalf("boot id: %v", err)
	}
	up := filepath.Join(dir, "uptime")
	if err := os.WriteFile(up, []byte("500000.00 0.00\n"), 0o600); err != nil {
		t.Fatalf("uptime: %v", err)
	}
	oldBoot, oldUp := bootIDPath, uptimePath
	bootIDPath, uptimePath = boot, up
	t.Cleanup(func() { bootIDPath, uptimePath = oldBoot, oldUp })
}

// The restart that applies the change is not a reboot: same boot id, the
// window stays. A real reboot clears it as an explicit confirmation.
func TestResolvePanelPendingOnBootUsesBootID(t *testing.T) {
	pinPendingPath(t)
	pinBoot(t, "boot-a")
	writePending(t, "bootboot1234")
	p, _ := readPanelPendingRaw()
	p.BootID = "boot-a"
	if err := writePanelPending(p); err != nil {
		t.Fatalf("write: %v", err)
	}
	if ResolvePanelPendingOnBoot() {
		t.Error("a service restart (same boot id) must keep the pending window")
	}
	if _, err := os.Stat(panelPendingPath); err != nil {
		t.Error("marker must survive a service restart")
	}

	pinBoot(t, "boot-b")
	if !ResolvePanelPendingOnBoot() {
		t.Error("a different boot id must clear the marker as confirmed by reboot")
	}
	if _, err := os.Stat(panelPendingPath); !os.IsNotExist(err) {
		t.Error("marker must be gone after a reboot confirmation")
	}
}

// setUptime rewrites the uptime file pinBoot installed.
func setUptime(t *testing.T, value string) {
	t.Helper()
	if err := os.WriteFile(uptimePath, []byte(value+" 0.00\n"), 0o600); err != nil {
		t.Fatalf("uptime: %v", err)
	}
}

// NTP can set the clock with the window open. The process that armed it is
// gone by then, so the time left comes from the uptime in the marker.
func TestPanelPendingSurvivesAClockStep(t *testing.T) {
	for _, tc := range []struct {
		name   string
		step   int64 // what the wall clock moved, in seconds
		uptime string
		edit   func(marker map[string]any)
		until  bool
		left   any
	}{
		{"set an hour ahead", 3600, "500010.00", nil, true, 20.0},
		{"set an hour back", -3600, "500010.00", nil, true, 20.0},
		{"the last fraction is not 0", 0, "500029.50", nil, true, 1.0},
		{"over, with the clock set back", -3600, "500031.00", nil, false, nil},
		{"marker of an earlier version", 0, "500010.00",
			func(m map[string]any) { delete(m, "expires_uptime") }, true, nil},
		{"marker of another boot", 0, "10.00",
			func(m map[string]any) { m["boot_id"] = "boot-z" }, true, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pinPendingPath(t)
			noWatchdog(t)
			pinBoot(t, "boot-a")
			fakeUci(t, map[string]string{"netgrip.main.port": "443"})
			if _, err := ArmPanelPending(PanelState{Port: 8090}, PanelState{Port: 443}); err != nil {
				t.Fatal(err)
			}
			// Moving the deadline back is the same as moving the clock ahead.
			raw, err := os.ReadFile(panelPendingPath)
			if err != nil {
				t.Fatal(err)
			}
			var marker map[string]any
			if err := json.Unmarshal(raw, &marker); err != nil {
				t.Fatal(err)
			}
			marker["expires_unix"] = int64(marker["expires_unix"].(float64)) - tc.step
			if tc.edit != nil {
				tc.edit(marker)
			}
			if raw, err = json.Marshal(marker); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(panelPendingPath, raw, 0o600); err != nil {
				t.Fatal(err)
			}
			setUptime(t, tc.uptime)

			if raw, err = json.Marshal(ProbeAccess().Panel); err != nil {
				t.Fatal(err)
			}
			var panel map[string]any
			if err := json.Unmarshal(raw, &panel); err != nil {
				t.Fatal(err)
			}
			if _, pending := panel["pending_until"]; pending != tc.until {
				t.Errorf("pending = %v, want %v", pending, tc.until)
			}
			if panel["pending_remaining"] != tc.left {
				t.Errorf("pending_remaining = %v, want %v", panel["pending_remaining"], tc.left)
			}
		})
	}
}
