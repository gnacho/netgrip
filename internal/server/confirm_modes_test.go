package server

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gnacho/netgrip/internal/modules"
)

// The mode change moves the WAN in or out of br-lan; the synchronous
// healthcheck cannot tell "answering on an address you cannot reach" (#819),
// so the change now arms the same confirm window as LAN and WiFi.
func TestModeChangeArmsTheConfirmWindow(t *testing.T) {
	s := newTokenServer(t)
	old := setModeFn
	setModeFn = func(target string) (*modules.ModeProbe, bool, error) {
		return &modules.ModeProbe{Mode: target}, false, nil
	}
	t.Cleanup(func() { setModeFn = old })

	rec := doAs(t, s, http.MethodPost, "/api/mode", `{"target":"ap","confirm":true}`, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("mode = %d: %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Status  string `json:"status"`
		Confirm *struct {
			ID string `json:"id"`
		} `json:"confirm"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if out.Status != "applied" || out.Confirm == nil || out.Confirm.ID == "" {
		t.Fatalf("mode answer = %s, want applied with a confirm id", rec.Body.String())
	}

	status := doAs(t, s, http.MethodGet, "/api/config/confirm", "", "")
	var pending struct {
		Pending bool   `json:"pending"`
		ID      string `json:"id"`
	}
	if err := json.Unmarshal(status.Body.Bytes(), &pending); err != nil {
		t.Fatalf("decode status: %v", err)
	}
	if !pending.Pending || pending.ID != out.Confirm.ID {
		t.Fatalf("pending = %+v, want the mode window", pending)
	}
}

func TestModeChangeStillNeedsTheExplicitConfirmation(t *testing.T) {
	s := newTokenServer(t)
	called := false
	old := setModeFn
	setModeFn = func(string) (*modules.ModeProbe, bool, error) {
		called = true
		return &modules.ModeProbe{}, false, nil
	}
	t.Cleanup(func() { setModeFn = old })

	rec := doAs(t, s, http.MethodPost, "/api/mode", `{"target":"ap"}`, "")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("mode without confirm = %d, want 400", rec.Code)
	}
	if called {
		t.Fatal("the module was called without the explicit confirmation")
	}
}

// Turning remote access on changes the firewall in a way that can close the
// path the operator is using: same window.
func TestRemoteAccessArmsTheConfirmWindow(t *testing.T) {
	s := newTokenServer(t)
	old := setRemoteAccessFn
	setRemoteAccessFn = func(*bool, *bool, *bool) (*modules.RemoteAccess, bool, error) {
		return &modules.RemoteAccess{}, false, nil
	}
	t.Cleanup(func() { setRemoteAccessFn = old })

	rec := doAs(t, s, http.MethodPost, "/api/remoteaccess",
		`{"ping_wan":true,"remote_https":true,"remote_ssh":false}`, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("remote access = %d: %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Confirm *struct {
			ID string `json:"id"`
		} `json:"confirm"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if out.Confirm == nil || out.Confirm.ID == "" {
		t.Fatalf("remote access answer has no confirm id: %s", rec.Body.String())
	}
}
