package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gnacho/netgrip/internal/modules"
)

// usteerBench is this node with a usteer that starts, and one member.
type usteerBench struct {
	s       *Server
	imports string // what a revert puts back
	keep    func(w http.ResponseWriter)
	config  func()
	undone  int
}

func newUsteerBench(t *testing.T) *usteerBench {
	t.Helper()
	pendingTestbed(t)
	_, imports := fakeUCI(t)
	b := &usteerBench{s: &Server{applyGate: make(chan struct{}, 1)}, imports: imports}
	bin := t.TempDir()
	for name, body := range map[string]string{
		"ubus":   "echo '{\"ok\":1}'",
		"usteer": "exit 0",
	} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	modules.SetUsteerInitScriptForTest(t, filepath.Join(bin, "usteer"))

	mux := http.NewServeMux()
	mux.HandleFunc("/api/login", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	mux.HandleFunc("/api/usteer/profile", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"installed":true,"running":true}`))
	})
	mux.HandleFunc("/api/usteer/config", func(w http.ResponseWriter, _ *http.Request) {
		if b.config != nil {
			b.config()
		}
		_, _ = w.Write([]byte(`{"status":"applied","confirm":{"id":"c1"},"change":"ch1"}`))
	})
	mux.HandleFunc("/api/config/confirm", func(w http.ResponseWriter, _ *http.Request) {
		if b.keep != nil {
			b.keep(w)
			return
		}
		_, _ = w.Write([]byte(`{"status":"kept"}`))
	})
	mux.HandleFunc("/api/config/confirm/rollback", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"status":"reverted"}`))
	})
	mux.HandleFunc("/api/changes/undo", func(w http.ResponseWriter, _ *http.Request) {
		b.undone++
		_, _ = w.Write([]byte(`{"status":"applied","confirm":{"id":"c2"}}`))
	})
	member := httptest.NewServer(mux)
	t.Cleanup(member.Close)
	t.Cleanup(modules.SetFleetConfigPathForTest(filepath.Join(t.TempDir(), "fleet.json")))
	if err := modules.SaveFleetConfig(modules.FleetConfig{Nodes: []modules.FleetNode{
		{ID: "ap", Name: "AP", Address: strings.TrimPrefix(member.URL, "http://"), Password: "x"},
	}}); err != nil {
		t.Fatal(err)
	}
	return b
}

func (b *usteerBench) apply(nodes string) (int, modules.FleetUsteerApplyReport, string) {
	rec := httptest.NewRecorder()
	b.s.handleFleetUsteerApply(rec, httptest.NewRequest(http.MethodPost, "/api/fleet/usteer",
		strings.NewReader(fmt.Sprintf(`{"nodes":%s,"settings":{"aggressiveness":2}}`, nodes))))
	var report modules.FleetUsteerApplyReport
	_ = json.Unmarshal(rec.Body.Bytes(), &report)
	return rec.Code, report, rec.Body.String()
}

func (b *usteerBench) reverted() bool {
	_, err := os.Stat(filepath.Join(b.imports, "usteer"))
	return err == nil
}

func TestFleetUsteerHoldsAWindowOnThisNode(t *testing.T) {
	b := newUsteerBench(t)
	b.keep = func(w http.ResponseWriter) {
		if _, _, pending := b.s.confirmStatus(); !pending {
			t.Error("no window on this node while the member keeps its change")
		}
		if p, ok := readApplyPending(); !ok || len(p.Blobs) != 1 || len(p.Reloads) != 1 || p.Reloads[0] != "usteer" {
			t.Errorf("window on flash = %+v, %v, want usteer: it must outlive the process", p, ok)
		}
		if len(b.s.applyGate) != 1 {
			t.Error("another change could be applied meanwhile")
		}
		_, _ = w.Write([]byte(`{"status":"kept"}`))
	}
	code, report, body := b.apply(`["local","ap"]`)
	if code != http.StatusOK || !report.OK {
		t.Fatalf("apply = %d %s", code, body)
	}
	if _, _, pending := b.s.confirmStatus(); pending || b.reverted() {
		t.Errorf("pending = %v, reverted = %v after a full apply", pending, b.reverted())
	}
	if changes := modules.ListChanges().Changes; len(changes) != 1 {
		t.Errorf("journal = %+v, want the change so it can be undone", changes)
	}
	if len(b.s.applyGate) != 0 {
		t.Error("the gate was not released")
	}
}

func TestFleetUsteerGoesBackWhenAMemberCannotKeep(t *testing.T) {
	b := newUsteerBench(t)
	b.keep = func(w http.ResponseWriter) { w.WriteHeader(http.StatusInternalServerError) }
	_, report, body := b.apply(`[]`)
	if report.OK || len(report.Results) != 2 || report.Results[0].OK {
		t.Fatalf("report = %s", body)
	}
	if _, _, pending := b.s.confirmStatus(); pending || !b.reverted() {
		t.Errorf("pending = %v, reverted = %v, want this node back", pending, b.reverted())
	}
	if changes := modules.ListChanges().Changes; len(changes) != 0 {
		t.Errorf("journal = %+v, want nothing: nothing was left applied", changes)
	}
}

// Somebody undoes the change here while the member keeps its own.
func TestFleetUsteerUndoneHereTakesTheMembersBack(t *testing.T) {
	b := newUsteerBench(t)
	b.keep = func(w http.ResponseWriter) {
		if id, _, ok := b.s.confirmStatus(); ok {
			b.s.revertConfirm(id)
		}
		_, _ = w.Write([]byte(`{"status":"kept"}`))
	}
	_, report, body := b.apply(`["local","ap"]`)
	if report.OK || report.Results[0].OK || report.Results[1].OK || b.undone != 1 {
		t.Fatalf("undone = %d, report = %s", b.undone, body)
	}
}

// Keeping it from another tab is the same answer the panel was about to give.
func TestFleetUsteerKeptFromAnotherTab(t *testing.T) {
	b := newUsteerBench(t)
	b.keep = func(w http.ResponseWriter) {
		if id, _, ok := b.s.confirmStatus(); ok {
			b.s.keepConfirm(id)
		}
		_, _ = w.Write([]byte(`{"status":"kept"}`))
	}
	if _, report, body := b.apply(`["local","ap"]`); !report.OK {
		t.Fatalf("report = %s", body)
	}
}

// Closing the window of this change would confirm the one already waiting.
func TestFleetUsteerWaitsForAPendingChange(t *testing.T) {
	b := newUsteerBench(t)
	b.config = func() { t.Error("a member was changed") }
	id, _ := b.s.armConfirmSnapshots(map[string]string{"network": "before\n"}, []string{"network"}, time.Minute)
	if code, _, body := b.apply(`[]`); code != http.StatusConflict {
		t.Fatalf("apply = %d %s, want 409", code, body)
	}
	if now, _, ok := b.s.confirmStatus(); !ok || now != id {
		t.Error("the pending change is no longer waiting")
	}
	if len(b.s.applyGate) != 0 {
		t.Error("the gate was not released")
	}
	// Only members: nothing of this node is involved.
	b.config = nil
	if code, report, body := b.apply(`["ap"]`); code != http.StatusOK || !report.OK {
		t.Fatalf("members only = %d %s", code, body)
	}
}

func TestFleetUsteerWaitsForTheApplyGate(t *testing.T) {
	b := newUsteerBench(t)
	old := applyGateWait
	applyGateWait = 20 * time.Millisecond
	t.Cleanup(func() { applyGateWait = old })
	b.s.applyGate <- struct{}{}
	if code, _, body := b.apply(`["local"]`); code != http.StatusConflict {
		t.Fatalf("apply = %d %s, want 409", code, body)
	}
	if code, _, body := b.apply(`["ap"]`); code != http.StatusOK {
		t.Fatalf("members only = %d %s", code, body)
	}
	if len(b.s.applyGate) != 1 {
		t.Error("released a gate that was not its own")
	}
}

func TestFleetChangeStatus(t *testing.T) {
	if got := fleetChangeStatus(fmt.Errorf("add: %w", modules.ErrFleetHandoverBusy)); got != http.StatusConflict {
		t.Errorf("during a handover = %d, want 409", got)
	}
	if got := fleetChangeStatus(os.ErrPermission); got != http.StatusInternalServerError {
		t.Errorf("a failed save = %d, want 500", got)
	}
}
