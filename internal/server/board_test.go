package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"testing"

	"github.com/gnacho/netgrip/internal/modules"
	"github.com/gnacho/netgrip/internal/ubus"
)

// fakeBoardBackend serves board reads without a device: the host running
// the suite has no ubus, so a green test here proves handleBoard goes
// through the Backend seam and never forks `ubus call system board`.
type fakeBoardBackend struct {
	calls    int
	board    json.RawMessage
	boardErr error
}

func (f *fakeBoardBackend) SystemInfo() (*ubus.SystemInfo, error) { return nil, nil }

func (f *fakeBoardBackend) WanStatus() (*ubus.WanStatus, error) { return nil, nil }

func (f *fakeBoardBackend) WirelessStatus() ([]ubus.WirelessRadio, error) { return nil, nil }

func (f *fakeBoardBackend) SystemBoard() (json.RawMessage, error) {
	f.calls++
	return f.board, f.boardErr
}

// GET /api/board behind requireAuth used to need a router: the handler
// forked the ubus CLI directly. With the backend swapped for a fake the
// handler answers 200 with the raw payload on the auth path, no device.
// The payload passes through with the display name added (#1496), so the
// test round-trips an arbitrary board-shaped body and checks every field
// ubus sent is still there.
func TestBoardHandlerWithFakeBackend(t *testing.T) {
	board := json.RawMessage(`{"board_name":"TestRouter 3000","hostname":"tr3000","model_name":"TR3000","release":{"distribution":"OpenWrt","version":"24.10.0"}}`)
	fake := &fakeBoardBackend{board: board}
	ubus.SetBackendForTest(t, fake)
	modules.SetUciExecForTest(t, func(...string) ([]byte, error) { return nil, errors.New("Entry not found") })
	s := New("http://127.0.0.1/ubus", "test", false, "", 0)

	rec := authedRequest(t, s, "GET", "/api/board", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/board: %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if fake.calls != 1 {
		t.Errorf("backend calls = %d, want 1", fake.calls)
	}
	var want, got map[string]any
	_ = json.Unmarshal(board, &want)
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("payload is not JSON: %v", err)
	}
	for k, v := range want {
		if !reflect.DeepEqual(got[k], v) {
			t.Errorf("%s = %v, want %v passed through", k, got[k], v)
		}
	}
	if got["display_name"] != "tr3000" || got["display_name_custom"] != false {
		t.Errorf("display name = %v custom=%v, want the hostname", got["display_name"], got["display_name_custom"])
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", ct)
	}
}

// A failing device read surfaces as 502, the same contract the handler had
// when it forked ubus directly.
func TestBoardHandlerBackendError(t *testing.T) {
	fake := &fakeBoardBackend{boardErr: errors.New("no ubus here")}
	ubus.SetBackendForTest(t, fake)
	s := New("http://127.0.0.1/ubus", "test", false, "", 0)

	rec := authedRequest(t, s, "GET", "/api/board", "")
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("GET /api/board: %d, want 502", rec.Code)
	}
}
