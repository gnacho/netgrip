package modules

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gnacho/netgrip/internal/executor"
)

const (
	cpOldUCI  = "config nodogsplash 'netgrip'\n\toption message 'old'\n"
	cpOldPage = "<p>old page</p>"
	cpOldCode = "old-code\n"
)

// fakePortal stands in for the router side of the captive portal: the
// committed UCI config, the service and the files. ops records what reached
// the executor, and failAt is the op that fails.
type fakePortal struct {
	uci       string
	running   bool
	enabled   bool // starts at boot
	installed bool
	ops       []executor.Op
	failAt    string
	stuck     bool // the init script answers but the service does not change
	off       bool // the saved section is disabled
	hasCode   bool // the saved section asks for the access code
	hasPage   bool // the saved section is flagged as a custom page
	alive     bool // a process is left after the stop
	broken    bool // the process runs without its firewall rules
	blocked   bool // iptables cannot handle the mangle table
}

func (f *fakePortal) run(op executor.Op) error {
	if err := executor.Validate(op); err != nil {
		return err
	}
	f.ops = append(f.ops, op)
	switch op.Kind {
	case "uci_set":
		if op.Args[0] == "nodogsplash.netgrip.enabled" {
			f.off = op.Args[1] == "0"
		}
	case "uci_commit":
		f.uci = "changed"
	case "initd":
		if f.stuck {
			f.stuck = false
			return nil
		}
		switch op.Args[1] {
		case "start", "restart":
			f.running = true
		case "stop":
			f.running = false
		case "enable":
			f.enabled = true
		case "disable":
			f.enabled = false
		}
	}
	return nil
}

// apply keeps the contract of executor.Apply: the whole batch is validated
// before the first op runs.
func (f *fakePortal) apply(ops, _ []executor.Op) error {
	for _, op := range ops {
		if err := executor.Validate(op); err != nil {
			return err
		}
	}
	for _, op := range ops {
		if f.failAt != "" && strings.Join(append([]string{op.Kind}, op.Args...), " ") == f.failAt {
			return errors.New("simulated failure")
		}
		if err := f.run(op); err != nil {
			return err
		}
	}
	return nil
}

func newFakePortal(t *testing.T, running bool) *fakePortal {
	t.Helper()
	f := &fakePortal{uci: cpOldUCI, running: running, enabled: running, installed: true}

	SetUciExecForTest(t, func(...string) ([]byte, error) { return nil, nil })
	t.Setenv("PATH", t.TempDir()) // no real uci or sh behind nodogsplashSections

	oldOps, oldRun := execOps, execRun
	oldProbe, oldSnapshot, oldRestore, oldRunning := cpProbe, cpSnapshot, cpRestore, cpRunning
	oldPoll, oldEnabled := cpHealthPoll, cpEnabled
	oldRoot, oldScript, oldCode := cpWebRoot, cpAuthScript, cpCodePath
	oldAlive, oldReady, oldBlocked, oldConf := cpAlive, cpReady, cpBlocked, cpConfPath
	t.Cleanup(func() {
		execOps, execRun = oldOps, oldRun
		cpProbe, cpSnapshot, cpRestore, cpRunning = oldProbe, oldSnapshot, oldRestore, oldRunning
		cpWebRoot, cpAuthScript, cpCodePath = oldRoot, oldScript, oldCode
		cpHealthPoll, cpEnabled = oldPoll, oldEnabled
		cpAlive, cpReady, cpBlocked, cpConfPath = oldAlive, oldReady, oldBlocked, oldConf
	})
	execOps, execRun = f.apply, f.run
	cpProbe = func() *CaptivePortalProbe {
		return &CaptivePortalProbe{
			Applicable: true, Installed: f.installed, Active: !f.off,
			Running: f.running, Interface: "br-guest",
			HasAccessCode: f.hasCode, CustomHTML: f.hasPage,
		}
	}
	cpSnapshot = func(string) (string, bool) { return f.uci, true }
	cpRestore = func(_, content string) error { f.uci = content; return nil }
	cpRunning = func() bool { return f.running }
	cpEnabled = func() bool { return f.enabled }
	cpHealthPoll = 0
	cpAlive = func() bool { return f.alive }
	cpReady = func(dev string) bool { return f.running && !f.broken && dev == "br-guest" }
	cpBlocked = func() bool { return f.blocked }

	dir := t.TempDir()
	cpConfPath = filepath.Join(dir, "nodogsplash")
	cpWebRoot = filepath.Join(dir, "htdocs")
	cpAuthScript = filepath.Join(dir, "nds_auth.sh")
	cpCodePath = filepath.Join(dir, "nds_code")
	if err := os.MkdirAll(cpWebRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cpWebRoot, "splash.html"), []byte(cpOldPage), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cpCodePath, []byte(cpOldCode), 0o600); err != nil {
		t.Fatal(err)
	}
	return f
}

// assertUntouched checks that config, files and service are what they were
// before the save.
func (f *fakePortal) assertUntouched(t *testing.T, running bool) {
	t.Helper()
	if f.uci != cpOldUCI {
		t.Errorf("UCI config = %q, want the previous one", f.uci)
	}
	for path, want := range map[string]string{
		filepath.Join(cpWebRoot, "splash.html"): cpOldPage,
		cpCodePath:                              cpOldCode,
	} {
		if got, err := os.ReadFile(path); err != nil || string(got) != want {
			t.Errorf("%s was not put back: %d bytes (%v), want %q", filepath.Base(path), len(got), err, want)
		}
	}
	if f.running != running {
		t.Errorf("service running = %v, want %v", f.running, running)
	}
	if f.enabled != running {
		t.Errorf("starts at boot = %v, want %v", f.enabled, running)
	}
}

// The message is a textarea, so a line break is an obvious thing to type, and
// the executor refuses it in a UCI value. The refusal used to come after the
// page was written, and its rollback stopped a portal that was running.
func TestSetCaptivePortalRejectsBeforeTouchingAnything(t *testing.T) {
	for name, message := range map[string]string{
		"line break": "Hello\nEnjoy the network",
		"semicolon":  "Hello; enjoy the network",
	} {
		for _, installed := range []bool{true, false} {
			f := newFakePortal(t, true)
			f.installed = installed
			_, rolledBack, err := SetCaptivePortal(CaptivePortalConfig{Enabled: true, Message: message, AccessCode: "new-code"})
			if err == nil {
				t.Fatalf("%s: expected an error", name)
			}
			if rolledBack {
				t.Errorf("%s: reported a rollback, but nothing should have been applied", name)
			}
			if len(f.ops) != 0 {
				t.Errorf("%s (installed=%v): ops ran: %v", name, installed, f.ops)
			}
			f.assertUntouched(t, true)
		}
	}
}

func TestCaptivePortalRollbackLeavesThePortalAsItWas(t *testing.T) {
	enable := CaptivePortalConfig{Enabled: true, Message: "new", AccessCode: "new-code"}
	cases := []struct {
		name    string
		cfg     CaptivePortalConfig
		running bool
		failAt  string
	}{
		{"enable fails on a running portal", enable, true, "initd nodogsplash start"},
		{"enable fails on a stopped portal", enable, false, "initd nodogsplash start"},
		{"disable fails on a running portal", CaptivePortalConfig{}, true, "initd nodogsplash disable"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakePortal(t, tc.running)
			f.failAt = tc.failAt
			_, rolledBack, err := SetCaptivePortal(tc.cfg)
			if err == nil || !rolledBack {
				t.Fatalf("rolledBack = %v, err = %v, want a rolled back failure", rolledBack, err)
			}
			f.assertUntouched(t, tc.running)
		})
	}
}

// When the health check fails after turning the portal off, the portal that
// comes back still has to accept the code.
func TestCaptivePortalHealthcheckFailureOnDisable(t *testing.T) {
	f := newFakePortal(t, true)
	f.stuck = true
	SetUciExecForTest(t, func(...string) ([]byte, error) { return []byte("nodogsplash"), nil })
	_, rolledBack, err := SetCaptivePortal(CaptivePortalConfig{})
	if err == nil || !rolledBack {
		t.Fatalf("rolledBack = %v, err = %v, want a rolled back failure", rolledBack, err)
	}
	f.assertUntouched(t, true)
	if last := f.ops[len(f.ops)-1]; last.Kind != "initd" || last.Args[1] != "restart" {
		t.Errorf("last op = %v, want a restart onto the restored config", last)
	}
}

// A page that did not exist before the save must not outlive its rollback.
func TestCaptivePortalRollbackRemovesNewFiles(t *testing.T) {
	f := newFakePortal(t, false)
	f.failAt = "initd nodogsplash start"
	page := filepath.Join(cpWebRoot, "splash.html")
	for _, path := range []string{page, cpCodePath} {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := SetCaptivePortal(CaptivePortalConfig{Enabled: true, Message: "new", AccessCode: "new-code"}); err == nil {
		t.Fatal("expected an error")
	}
	for _, path := range []string{page, cpCodePath} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("%s is still there after the rollback (%v)", filepath.Base(path), err)
		}
	}
}

// The files are written one after the other: failing on the last one must not
// leave the new page in front of a portal that kept its old config.
func TestCaptivePortalFileFailureRestoresThePage(t *testing.T) {
	f := newFakePortal(t, true)
	cpAuthScript = t.TempDir() // a directory: writing the script fails
	_, _, err := SetCaptivePortal(CaptivePortalConfig{Enabled: true, Message: "new", AccessCode: "new-code"})
	if err == nil {
		t.Fatal("expected an error")
	}
	if len(f.ops) != 0 {
		t.Errorf("ops ran: %v", f.ops)
	}
	f.assertUntouched(t, true)
}

// On a first install the package's postinst starts the service by itself.
// The portal was not running before the save, so a save that then fails must
// not leave it running on the config the package ships.
func TestCaptivePortalFailedFirstInstallLeavesTheServiceStopped(t *testing.T) {
	f := newFakePortal(t, false)
	f.installed = false
	inner := execRun
	execRun = func(op executor.Op) error {
		if op.Kind == "pkg_add" {
			f.installed, f.running, f.enabled = true, true, true
		}
		return inner(op)
	}
	f.failAt = "initd nodogsplash start"

	if _, _, err := SetCaptivePortal(CaptivePortalConfig{Enabled: true, Message: "new"}); err == nil {
		t.Fatal("the save was expected to fail")
	}
	if f.running {
		t.Errorf("the service is running on the package's config after a failed first install: %v", f.ops)
	}
	// The package's config puts the portal in front of br-lan.
	if f.enabled {
		t.Errorf("the next boot starts it on the package's config: %v", f.ops)
	}
}

// The files are written between the install and the first op, so this failure
// has nothing of its own to undo, only what the package started.
func TestCaptivePortalFileFailureAfterTheInstallStopsTheService(t *testing.T) {
	f := newFakePortal(t, false)
	f.installed = false
	inner := execRun
	execRun = func(op executor.Op) error {
		if op.Kind == "pkg_add" {
			f.installed, f.running, f.enabled = true, true, true
		}
		return inner(op)
	}
	cpAuthScript = t.TempDir() // a directory: writing the script fails
	_, rolledBack, err := SetCaptivePortal(CaptivePortalConfig{Enabled: true, Message: "new", AccessCode: "new-code"})
	if err == nil || !rolledBack {
		t.Fatalf("rolledBack = %v, err = %v, want a rolled back failure", rolledBack, err)
	}
	f.assertUntouched(t, false)
}

// A rollback that did not work must not be reported as one that did.
func TestCaptivePortalReportsAnIncompleteRollback(t *testing.T) {
	f := newFakePortal(t, true)
	f.failAt = "initd nodogsplash start"
	cpRestore = func(string, string) error { return errors.New("flash is full") }
	_, _, err := SetCaptivePortal(CaptivePortalConfig{Enabled: true, Message: "new"})
	if err == nil || !strings.Contains(err.Error(), "rollback incomplete: flash is full") {
		t.Errorf("err = %v, want the failed restore in it", err)
	}
	if !f.running {
		t.Error("the service was left stopped because the config could not go back")
	}
}

// The section the package ships exists only after the install, so the ops
// have to be planned again once it is there, or that section stays enabled.
func TestCaptivePortalFirstInstallDisablesThePackageSection(t *testing.T) {
	f := newFakePortal(t, false)
	f.installed = false
	bin := os.Getenv("PATH")
	inner := execRun
	execRun = func(op executor.Op) error {
		if op.Kind == "pkg_add" {
			f.installed = true
			script := "#!/bin/sh\necho 'nodogsplash.@nodogsplash[0]'\n"
			if err := os.WriteFile(filepath.Join(bin, "sh"), []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		return inner(op)
	}

	if _, _, err := SetCaptivePortal(CaptivePortalConfig{Enabled: true, Message: "new"}); err != nil {
		t.Fatalf("SetCaptivePortal: %v", err)
	}
	for _, op := range f.ops {
		if op.Kind == "uci_set" && len(op.Args) == 2 &&
			op.Args[0] == "nodogsplash.@nodogsplash[0].enabled" && op.Args[1] == "0" {
			return
		}
	}
	t.Errorf("the section the package ships was not disabled: %v", f.ops)
}

// hasSet reports whether the batch sets key to value.
func (f *fakePortal) hasSet(key, value string) bool {
	for _, op := range f.ops {
		if op.Kind == "uci_set" && len(op.Args) == 2 && op.Args[0] == key && op.Args[1] == value {
			return true
		}
	}
	return false
}

func readPortalFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// formWithoutSecrets is what the panel sends when only the title was edited:
// the code and the page are write-only, so their fields go out empty.
func formWithoutSecrets(t *testing.T) CaptivePortalConfig {
	t.Helper()
	var cfg CaptivePortalConfig
	body := `{"enabled":true,"title":"New title","message":"","access_code":"","session_minutes":0,"custom_html":""}`
	if err := json.Unmarshal([]byte(body), &cfg); err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestCaptivePortalSaveKeepsTheAccessCode(t *testing.T) {
	f := newFakePortal(t, true)
	f.hasCode = true
	if _, _, err := SetCaptivePortal(formWithoutSecrets(t)); err != nil {
		t.Fatalf("SetCaptivePortal: %v", err)
	}
	if !f.hasSet("nodogsplash.netgrip.binauth", cpAuthScript) {
		t.Errorf("the saved section no longer asks for the access code: %v", f.ops)
	}
	if got := readPortalFile(t, cpCodePath); got != cpOldCode {
		t.Errorf("code file = %q, want %q", got, cpOldCode)
	}
	if page := readPortalFile(t, filepath.Join(cpWebRoot, "splash.html")); !strings.Contains(page, `name="password"`) {
		t.Error("the generated page lost its access code field")
	}
}

func TestCaptivePortalSaveKeepsTheCustomPage(t *testing.T) {
	f := newFakePortal(t, true)
	f.hasPage = true
	if _, _, err := SetCaptivePortal(formWithoutSecrets(t)); err != nil {
		t.Fatalf("SetCaptivePortal: %v", err)
	}
	if !f.hasSet("nodogsplash.netgrip.custom_html", "1") {
		t.Errorf("the saved section is no longer flagged as a custom page: %v", f.ops)
	}
	if got := readPortalFile(t, filepath.Join(cpWebRoot, "splash.html")); got != cpOldPage {
		t.Errorf("splash.html is no longer the custom page: %d bytes, want %q", len(got), cpOldPage)
	}
}

// Files alone keep nothing: a section saved without a code or with the
// generated page stays that way, whatever an earlier save left on disk.
func TestCaptivePortalSaveKeepsOnlyWhatTheSectionUses(t *testing.T) {
	f := newFakePortal(t, true)
	if _, _, err := SetCaptivePortal(formWithoutSecrets(t)); err != nil {
		t.Fatalf("SetCaptivePortal: %v", err)
	}
	if f.hasSet("nodogsplash.netgrip.binauth", cpAuthScript) || f.hasSet("nodogsplash.netgrip.custom_html", "1") {
		t.Errorf("a leftover file turned into a code or a custom page: %v", f.ops)
	}
	page := readPortalFile(t, filepath.Join(cpWebRoot, "splash.html"))
	if page == cpOldPage || strings.Contains(page, `name="password"`) {
		t.Errorf("splash.html is not the generated page without a code: %q", page)
	}
}

// Turning the portal off used to remove the code file and leave the section
// behind (before #1745): turning it on again has no code to keep, and must not
// ask guests for one.
func TestCaptivePortalSaveWithoutAStoredCodeAsksForNone(t *testing.T) {
	f := newFakePortal(t, false)
	f.off, f.hasCode = true, true
	if err := os.Remove(cpCodePath); err != nil {
		t.Fatal(err)
	}
	if _, _, err := SetCaptivePortal(formWithoutSecrets(t)); err != nil {
		t.Fatalf("SetCaptivePortal: %v", err)
	}
	if f.hasSet("nodogsplash.netgrip.binauth", cpAuthScript) {
		t.Errorf("the portal asks for a code that is not stored: %v", f.ops)
	}
	if page := readPortalFile(t, filepath.Join(cpWebRoot, "splash.html")); strings.Contains(page, `name="password"`) {
		t.Error("the generated page asks for a code that is not stored")
	}
}

// Off and on again, with what the switch of the panel sends (#1745).
func TestCaptivePortalOffAndOnKeepsTheAccessCode(t *testing.T) {
	f := newFakePortal(t, true)
	f.hasCode = true
	SetUciExecForTest(t, func(...string) ([]byte, error) { return []byte("nodogsplash"), nil })
	if _, _, err := SetCaptivePortal(CaptivePortalConfig{}); err != nil {
		t.Fatalf("turning it off: %v", err)
	}
	if !f.off || f.running {
		t.Fatalf("the portal is still on: off %v, running %v", f.off, f.running)
	}
	f.ops = nil
	if _, _, err := SetCaptivePortal(formWithoutSecrets(t)); err != nil {
		t.Fatalf("turning it on: %v", err)
	}
	if !f.hasSet("nodogsplash.netgrip.binauth", cpAuthScript) {
		t.Errorf("the portal came back without asking for the code: %v", f.ops)
	}
	if got := readPortalFile(t, cpCodePath); got != cpOldCode {
		t.Errorf("code file = %q, want %q", got, cpOldCode)
	}
	if page := readPortalFile(t, filepath.Join(cpWebRoot, "splash.html")); !strings.Contains(page, `name="password"`) {
		t.Error("the page came back without the access code field")
	}
}

func TestCaptivePortalOffCanAlsoRemoveTheAccessCode(t *testing.T) {
	f := newFakePortal(t, true)
	f.hasCode = true
	SetUciExecForTest(t, func(...string) ([]byte, error) { return []byte("nodogsplash"), nil })
	if _, _, err := SetCaptivePortal(CaptivePortalConfig{ClearAccessCode: true}); err != nil {
		t.Fatalf("SetCaptivePortal: %v", err)
	}
	if _, err := os.Stat(cpCodePath); !os.IsNotExist(err) {
		t.Errorf("the code file is still there (%v)", err)
	}
}

// A portal that is on and has lost its code file lets nobody in. Saving the
// title must not turn it into one that lets everybody in.
func TestCaptivePortalSaveRefusesToDropACodeItCannotRead(t *testing.T) {
	f := newFakePortal(t, true)
	f.hasCode = true
	if err := os.Remove(cpCodePath); err != nil {
		t.Fatal(err)
	}
	_, rolledBack, err := SetCaptivePortal(formWithoutSecrets(t))
	if err == nil || rolledBack || !strings.Contains(err.Error(), "access code") {
		t.Fatalf("SetCaptivePortal = rolledBack %v, err %v, want a refusal", rolledBack, err)
	}
	if len(f.ops) != 0 {
		t.Errorf("a refused save ran operations: %v", f.ops)
	}
	if got := readPortalFile(t, filepath.Join(cpWebRoot, "splash.html")); got != cpOldPage {
		t.Errorf("a refused save rewrote splash.html: %d bytes", len(got))
	}

	cfg := formWithoutSecrets(t)
	cfg.ClearAccessCode = true
	if _, _, err := SetCaptivePortal(cfg); err != nil {
		t.Errorf("removing the code explicitly: %v", err)
	}
}

func TestCaptivePortalSaveReplacesTheCodeAndThePage(t *testing.T) {
	f := newFakePortal(t, true)
	f.hasCode, f.hasPage = true, true
	cfg := formWithoutSecrets(t)
	cfg.AccessCode, cfg.CustomHTML = "new-code", "<p>new page</p>"
	if _, _, err := SetCaptivePortal(cfg); err != nil {
		t.Fatalf("SetCaptivePortal: %v", err)
	}
	if got := readPortalFile(t, cpCodePath); got != "new-code\n" {
		t.Errorf("code file = %q, want the new code", got)
	}
	if got := readPortalFile(t, filepath.Join(cpWebRoot, "splash.html")); got != "<p>new page</p>" {
		t.Errorf("splash.html = %q, want the new page", got)
	}
}

func TestCaptivePortalClearRemovesTheAccessCode(t *testing.T) {
	f := newFakePortal(t, true)
	f.hasCode = true
	cfg := formWithoutSecrets(t)
	cfg.ClearAccessCode = true
	if _, _, err := SetCaptivePortal(cfg); err != nil {
		t.Fatalf("SetCaptivePortal: %v", err)
	}
	if f.hasSet("nodogsplash.netgrip.binauth", cpAuthScript) {
		t.Errorf("the saved section still asks for the access code: %v", f.ops)
	}
	if _, err := os.Stat(cpCodePath); !os.IsNotExist(err) {
		t.Errorf("the code file is still there (%v)", err)
	}
	if page := readPortalFile(t, filepath.Join(cpWebRoot, "splash.html")); strings.Contains(page, `name="password"`) {
		t.Error("the generated page still has an access code field")
	}
}

func TestCaptivePortalClearRemovesTheCustomPage(t *testing.T) {
	f := newFakePortal(t, true)
	f.hasCode, f.hasPage = true, true
	cfg := formWithoutSecrets(t)
	cfg.ClearCustomHTML = true
	if _, _, err := SetCaptivePortal(cfg); err != nil {
		t.Fatalf("SetCaptivePortal: %v", err)
	}
	if f.hasSet("nodogsplash.netgrip.custom_html", "1") {
		t.Errorf("the saved section is still flagged as a custom page: %v", f.ops)
	}
	page := readPortalFile(t, filepath.Join(cpWebRoot, "splash.html"))
	if page == cpOldPage || !strings.Contains(page, "<title>New title</title>") {
		t.Errorf("splash.html is not the generated page: %d bytes", len(page))
	}
	// Removing the page is not removing the code.
	if !f.hasSet("nodogsplash.netgrip.binauth", cpAuthScript) || !strings.Contains(page, `name="password"`) {
		t.Errorf("removing the page dropped the access code: %v", f.ops)
	}
}

// apk can put the package in, start it, and still answer with an error.
func TestCaptivePortalFailedInstallStopsWhatItStarted(t *testing.T) {
	f := newFakePortal(t, false)
	f.installed = false
	old := cpInitScript
	cpInitScript = filepath.Join(t.TempDir(), "nodogsplash")
	t.Cleanup(func() { cpInitScript = old })
	inner := execRun
	execRun = func(op executor.Op) error {
		if op.Kind == "pkg_add" {
			f.running, f.enabled = true, true
			if err := os.WriteFile(cpInitScript, nil, 0o755); err != nil {
				t.Fatal(err)
			}
			return errors.New("apk: 1 error")
		}
		return inner(op)
	}
	if _, _, err := SetCaptivePortal(CaptivePortalConfig{Enabled: true, Message: "new"}); err == nil {
		t.Fatal("the save was expected to fail")
	}
	f.assertUntouched(t, false)
}

// nodogsplash can run without its firewall rules, retrying until it gives up.
// Guests get in without the page or the code meanwhile, so it is a failure.
func TestCaptivePortalWithoutFirewallRulesIsAFailure(t *testing.T) {
	f := newFakePortal(t, true)
	f.broken = true
	_, rolledBack, err := SetCaptivePortal(CaptivePortalConfig{Enabled: true, Message: "new", AccessCode: "new-code"})
	if err == nil || !rolledBack {
		t.Fatalf("rolledBack = %v, err = %v, want a rolled back failure", rolledBack, err)
	}
	f.assertUntouched(t, true)
}

// A process that is still leaving passed for the one that had to replace it.
func TestCaptivePortalWaitsForTheOldProcess(t *testing.T) {
	f := newFakePortal(t, true)
	looks := 0
	cpAlive = func() bool {
		looks++
		if f.running {
			t.Error("started before the old process was gone")
		}
		return looks < 4
	}
	if _, _, err := SetCaptivePortal(CaptivePortalConfig{Enabled: true, Message: "new"}); err != nil {
		t.Fatal(err)
	}
	if looks != 4 || !f.running {
		t.Errorf("looks = %d, running = %v", looks, f.running)
	}

	f = newFakePortal(t, true)
	f.alive = true
	if _, rolledBack, err := SetCaptivePortal(CaptivePortalConfig{Enabled: true, Message: "new"}); err == nil || !rolledBack {
		t.Errorf("rolledBack = %v, err = %v with a process that never leaves", rolledBack, err)
	}
	f.assertUntouched(t, true)
}

// Stopping a portal that could not start again would open the guest network.
func TestCaptivePortalBlockedLeavesTheRunningOneAlone(t *testing.T) {
	f := newFakePortal(t, true)
	f.blocked = true
	_, rolledBack, err := SetCaptivePortal(CaptivePortalConfig{Enabled: true, Message: "new"})
	if err == nil || rolledBack || !strings.Contains(err.Error(), "nothing was changed") {
		t.Fatalf("rolledBack = %v, err = %v", rolledBack, err)
	}
	if len(f.ops) != 0 {
		t.Errorf("ops ran: %v", f.ops)
	}
	f.assertUntouched(t, true)

	// It can still be turned off.
	if _, _, err := SetCaptivePortal(CaptivePortalConfig{}); err != nil {
		t.Errorf("turning it off: %v", err)
	}
}

// The package starts its service while it installs (#1803).
func TestCaptivePortalInstallFindsNothingToStart(t *testing.T) {
	for name, fails := range map[string]bool{"installed": false, "install fails": true} {
		t.Run(name, func(t *testing.T) {
			f := newFakePortal(t, false)
			f.installed = false
			old := cpInitScript
			cpInitScript = filepath.Join(t.TempDir(), "nodogsplash")
			t.Cleanup(func() { cpInitScript = old })
			inner, seen := execRun, ""
			execRun = func(op executor.Op) error {
				if op.Kind == "pkg_add" {
					seen = readPortalFile(t, cpConfPath)
					if fails {
						return errors.New("no such package")
					}
					f.installed = true
					if err := os.WriteFile(cpConfPath+".apk-new", nil, 0o644); err != nil {
						t.Fatal(err)
					}
				}
				return inner(op)
			}
			_, _, err := SetCaptivePortal(CaptivePortalConfig{Enabled: true, Message: "new"})
			if (err != nil) != fails {
				t.Fatalf("err = %v", err)
			}
			if !strings.Contains(seen, "option enabled '0'") {
				t.Errorf("config during the install = %q", seen)
			}
			if _, err := os.Stat(cpConfPath + ".apk-new"); err == nil {
				t.Error("the package's config was left next to ours")
			}
			if _, err := os.Stat(cpConfPath); fails && err == nil {
				t.Error("the failed install left a config file behind")
			}
		})
	}
}

func TestNdsManages(t *testing.T) {
	const up = "NoDogSplash Status\n====\nUptime: 29s\nManaged interface: br-guest\nManaged IP range: 0.0.0.0/0\n"
	for _, tc := range []struct {
		status, dev string
		want        bool
	}{
		{up, "br-guest", true},
		{up, "br-lan", false},
		{up, "", false},
		{"ndsctl: nodogsplash probably not started (Error: No such file or directory)\n", "br-guest", false},
		{"", "", false},
	} {
		if got := ndsManages(tc.status, tc.dev); got != tc.want {
			t.Errorf("ndsManages(%q, %q) = %v", tc.status, tc.dev, got)
		}
	}
}
