package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"github.com/gnacho/netgrip/internal/auth"
	"github.com/gnacho/netgrip/internal/executor"
	"github.com/gnacho/netgrip/internal/modules"
	"github.com/gnacho/netgrip/internal/ubus"
)

// displayNameRig fakes the board, the uci option and the write, so the
// handlers run end to end without a router. stored is what uci holds.
type displayNameRig struct {
	stored string
	writes int
}

func newDisplayNameRig(t *testing.T, stored string) *displayNameRig {
	t.Helper()
	rig := &displayNameRig{stored: stored}
	ubus.SetBackendForTest(t, &fakeBoardBackend{board: json.RawMessage(`{"hostname":"AX9000","model":"Xiaomi AX9000"}`)})
	modules.SetUciExecForTest(t, func(args ...string) ([]byte, error) {
		if len(args) >= 2 && args[len(args)-2] == "get" && args[len(args)-1] == "netgrip.main.display_name" && rig.stored != "" {
			return []byte(rig.stored + "\n"), nil
		}
		return nil, errors.New("Entry not found")
	})
	modules.SetDisplayNameWriteForTest(t, func(ops []executor.Op) error {
		rig.writes++
		switch ops[0].Kind {
		case "uci_set":
			rig.stored = ops[0].Args[1]
		case "uci_delete":
			rig.stored = ""
		}
		return nil
	})
	return rig
}

func decodeDisplayName(t *testing.T, body []byte) modules.DisplayNameState {
	t.Helper()
	var out modules.DisplayNameState
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("not a display name payload: %v: %s", err, body)
	}
	return out
}

func TestBoardCarriesCustomDisplayName(t *testing.T) {
	newDisplayNameRig(t, "Salón")
	s := newTokenServer(t)

	rec := doAs(t, s, http.MethodGet, "/api/board", "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/board = %d", rec.Code)
	}
	var board struct {
		Hostname string `json:"hostname"`
		Model    string `json:"model"`
		modules.DisplayNameState
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &board); err != nil {
		t.Fatal(err)
	}
	if board.DisplayName != "Salón" || !board.Custom || board.Hostname != "AX9000" || board.Model != "Xiaomi AX9000" {
		t.Fatalf("board = %+v, want the stored label next to the untouched hostname and model", board)
	}
}

func TestDisplayNameSetAndReset(t *testing.T) {
	rig := newDisplayNameRig(t, "")
	s := newTokenServer(t)

	rec := doAs(t, s, http.MethodPost, "/api/system/display-name", `{"display_name":"  Desván AP "}`, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("set = %d: %s", rec.Code, rec.Body.String())
	}
	if got := decodeDisplayName(t, rec.Body.Bytes()); got.DisplayName != "Desván AP" || !got.Custom {
		t.Fatalf("set answered %+v", got)
	}
	if rig.stored != "Desván AP" {
		t.Fatalf("stored %q, want the trimmed label", rig.stored)
	}

	rec = doAs(t, s, http.MethodPost, "/api/system/display-name", `{"display_name":""}`, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("reset = %d: %s", rec.Code, rec.Body.String())
	}
	if got := decodeDisplayName(t, rec.Body.Bytes()); got.DisplayName != "AX9000" || got.Custom {
		t.Fatalf("reset answered %+v, want the hostname back", got)
	}
	if rig.stored != "" {
		t.Fatalf("reset left %q stored", rig.stored)
	}
}

func TestDisplayNameRefusesInvalid(t *testing.T) {
	rig := newDisplayNameRig(t, "")
	s := newTokenServer(t)

	for _, body := range []string{
		`{"display_name":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}`, // 49
		`{"display_name":"two\nlines"}`,
		`not json`,
	} {
		rec := doAs(t, s, http.MethodPost, "/api/system/display-name", body, "")
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d, want 400", body, rec.Code)
		}
	}
	if rig.writes != 0 {
		t.Fatalf("%d writes for refused names", rig.writes)
	}
}

// A viewer token reads the label but cannot change it; an owner device token
// can (the phone writes through one).
func TestDisplayNameOwnerOnly(t *testing.T) {
	rig := newDisplayNameRig(t, "")
	s := newTokenServer(t)

	viewer, err := auth.AddToken("phone-ro", auth.RoleViewer)
	if err != nil {
		t.Fatal(err)
	}
	rec := doAs(t, s, http.MethodGet, "/api/board", "", viewer)
	if rec.Code != http.StatusOK {
		t.Fatalf("viewer GET /api/board = %d", rec.Code)
	}
	rec = doAs(t, s, http.MethodPost, "/api/system/display-name", `{"display_name":"Salón"}`, viewer)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("viewer POST = %d, want 403", rec.Code)
	}
	if rig.writes != 0 {
		t.Fatal("a viewer token wrote the display name")
	}

	owner, err := auth.AddToken("phone-rw", auth.RoleOwner)
	if err != nil {
		t.Fatal(err)
	}
	rec = doAs(t, s, http.MethodPost, "/api/system/display-name", `{"display_name":"Salón"}`, owner)
	if rec.Code != http.StatusOK || rig.stored != "Salón" {
		t.Fatalf("owner token POST = %d, stored %q", rec.Code, rig.stored)
	}

	rec = doAs(t, s, http.MethodPost, "/api/system/display-name", `{"display_name":"Salón"}`, "nope")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous POST = %d, want 401", rec.Code)
	}
}
