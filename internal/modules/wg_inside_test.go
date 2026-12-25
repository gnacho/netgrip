package modules

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSyncWGInside(t *testing.T) {
	orig := wgInsideFile
	wgInsideFile = filepath.Join(t.TempDir(), "90-test.nft")
	t.Cleanup(func() { wgInsideFile = orig })

	reloads := 0
	reload := func() error { reloads++; return nil }
	good := func() error { return nil }
	bad := func() error { return errors.New("syntax error") }
	step := func(name, want string, check func() error, wantErr bool, wantReloads int, wantFile string) {
		t.Helper()
		reloads = 0
		if err := syncNftFile(wgInsideFile, want, check, reload); (err != nil) != wantErr {
			t.Fatalf("%s: err = %v", name, err)
		}
		if reloads != wantReloads {
			t.Errorf("%s: %d reloads, want %d", name, reloads, wantReloads)
		}
		if got, _ := os.ReadFile(wgInsideFile); string(got) != wantFile {
			t.Errorf("%s: file = %q", name, got)
		}
	}
	a, b := wgInsideRules(51820), wgInsideRules(59999)
	step("no server", "", good, false, 0, "")
	step("rejected by fw4", a, bad, true, 0, "")
	step("server on", a, good, false, 1, a)
	step("nothing changed", a, good, false, 0, a)
	step("another port", b, good, false, 1, b)
	step("server off", "", good, false, 1, "")
}

func TestWGInsideRulesPort(t *testing.T) {
	if got := wgInsideRules(59999); !strings.Contains(got, "udp dport 59999 ") {
		t.Errorf("rules without the port:\n%s", got)
	}
}
