package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gnacho/netgrip/internal/modules"
)

// uciThatFailsFor puts a uci on PATH that exports everything except the named
// config, which it refuses the way a corrupt file does. Measured on OpenWrt
// 25.12.5: a config that is not there answers "uci: Entry not found", a
// corrupt one answers "uci: Parse error (insufficient arguments) at line N",
// and both exit 1 - which is why the old code could not tell them apart.
func uciThatFailsFor(t *testing.T, broken string) {
	t.Helper()
	bin := t.TempDir()
	script := "#!/bin/sh\n" +
		"if [ \"$1\" = export ] && [ \"$2\" = " + broken + " ]; then\n" +
		"  echo 'uci: Parse error (insufficient arguments) at line 2, byte 9' >&2\n" +
		"  exit 1\nfi\n" +
		"if [ \"$1\" = export ]; then echo \"package $2\"; fi\nexit 0\n"
	if err := os.WriteFile(filepath.Join(bin, "uci"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// configDirWith makes uciConfigDir a temp dir holding the named configs, so a
// test can have a config that exists on disk and one that does not.
func configDirWith(t *testing.T, present ...string) {
	t.Helper()
	dir := t.TempDir()
	for _, c := range present {
		if err := os.WriteFile(filepath.Join(dir, c), []byte("config x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	old := uciConfigDir
	uciConfigDir = dir
	t.Cleanup(func() { uciConfigDir = old })
}

// A config that is not on the device is not a failure: a switch has no
// wireless, and what is not there cannot be what the change rewrites.
func TestAnAbsentConfigIsSkippedNotRefused(t *testing.T) {
	configDirWith(t, "network")
	bin := t.TempDir()
	script := "#!/bin/sh\n" +
		"if [ \"$1\" = export ] && [ \"$2\" = wireless ]; then echo 'uci: Entry not found' >&2; exit 1; fi\n" +
		"if [ \"$1\" = export ]; then echo \"package $2\"; fi\nexit 0\n"
	if err := os.WriteFile(filepath.Join(bin, "uci"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	snapshots, err := snapshotConfigs("network", "wireless")
	if err != nil {
		t.Fatalf("an absent config aborted the apply: %v", err)
	}
	if _, ok := snapshots["network"]; !ok {
		t.Fatalf("the config that is there was not snapshotted: %v", snapshots)
	}
	if _, ok := snapshots["wireless"]; ok {
		t.Fatalf("a config that is not there was snapshotted: %v", snapshots)
	}
}

// TestAFailedExportRefusesTheApply is the bug: a config that exists but
// cannot be read used to be skipped exactly like a missing one, the apply
// went ahead, and the window was armed over a snapshot that did not contain
// the config being rewritten - so the auto-revert restored nothing (#1327).
func TestAFailedExportRefusesTheApply(t *testing.T) {
	configDirWith(t, "network", "wireless")
	uciThatFailsFor(t, "wireless")

	snapshots, err := snapshotConfigs("network", "wireless")
	if err == nil {
		t.Fatalf("a config that could not be read was accepted: %v", snapshots)
	}
	if !strings.Contains(err.Error(), "wireless") {
		t.Fatalf("the error does not name the config: %v", err)
	}
	if snapshots != nil {
		t.Fatalf("a half-taken snapshot was handed back: %v", snapshots)
	}
}

// And the handler has to refuse before anything is applied, not after.
func TestTheApplyIsRefusedBeforeItRuns(t *testing.T) {
	configDirWith(t, "firewall")
	uciThatFailsFor(t, "firewall")

	applied := false
	old := setRemoteAccessFn
	setRemoteAccessFn = func(*bool, *bool, *bool) (*modules.RemoteAccess, bool, error) {
		applied = true
		return &modules.RemoteAccess{}, false, nil
	}
	t.Cleanup(func() { setRemoteAccessFn = old })

	s := newTokenServer(t)
	rec := doAs(t, s, http.MethodPost, "/api/remoteaccess",
		`{"ping_wan":true,"remote_https":true,"remote_ssh":false}`, "")
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("the apply answered %d, want 500: %s", rec.Code, rec.Body.String())
	}
	if applied {
		t.Fatal("the change was applied even though it could not be undone")
	}
	if !strings.Contains(rec.Body.String(), "firewall") {
		t.Fatalf("the refusal does not say what could not be snapshotted: %s", rec.Body.String())
	}
}

// The second half of #1327: snapshots were taken inside `if req.Confirm`, so
// a change applied without a window left no journal entry and could not be
// undone from the history page either. confirm now only decides whether the
// auto-revert window is armed.
func TestAChangeWithoutAWindowIsStillUndoable(t *testing.T) {
	pendingTestbed(t)
	fakeUCI(t)
	s := &Server{}

	rec := httptest.NewRecorder()
	s.finishRiskyApply(rec, map[string]any{"ok": true}, false, nil, false,
		map[string]string{"firewall": "config rule\n"}, []string{"firewall"})

	journal := modules.ListChanges()
	if len(journal.Changes) != 1 {
		t.Fatalf("a change applied without a window left %d journal entries, want 1",
			len(journal.Changes))
	}
	if _, _, err := modules.PrepareUndo(journal.Changes[0].ID); err != nil {
		t.Fatalf("the entry cannot be undone: %v", err)
	}
	// No window: the point is that the undo is in the journal, not armed.
	if _, _, pending := s.confirmStatus(); pending {
		t.Fatal("a confirm window was armed for a change that did not ask for one")
	}
}

// A fleet coordinator keeps nodes armed until all applied and only then keeps
// them. If a later keep fails, it needs the change id of the nodes already
// kept to undo them (#1356); the apply response carries it.
func TestConfirmResponseCarriesTheChangeIDForFleetCompensation(t *testing.T) {
	pendingTestbed(t)
	fakeUCI(t)
	s := &Server{}

	rec := httptest.NewRecorder()
	s.finishRiskyApply(rec, map[string]any{"ok": true}, false, nil, true,
		map[string]string{"firewall": "config rule\n"}, []string{"firewall"})

	var body struct {
		Change  string `json:"change"`
		Confirm *struct {
			ID string `json:"id"`
		} `json:"confirm"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode response: %v (%s)", err, rec.Body.String())
	}
	journal := modules.ListChanges()
	if len(journal.Changes) != 1 || body.Change == "" || body.Change != journal.Changes[0].ID {
		t.Fatalf("change = %q, journal = %+v; want the recorded change id", body.Change, journal.Changes)
	}
	if body.Confirm == nil || body.Confirm.ID == "" {
		t.Fatalf("response without confirm id: %s", rec.Body.String())
	}
	s.keepConfirm(body.Confirm.ID)
}
