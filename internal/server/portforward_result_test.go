package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gnacho/netgrip/internal/modules"
)

// A rejected duplicate forward is a 409 with a problem code the web can
// translate, not a 500 with only an English sentence (#1675).
func TestAFwdConflictAnswers409WithItsProblem(t *testing.T) {
	w := httptest.NewRecorder()
	writeFwdResult(w, nil, false, &modules.FwdConflictError{
		Problem: modules.FwdConflictDuplicate,
		Msg:     "a rule for external port 8080 already exists",
	})
	if w.Code != http.StatusConflict {
		t.Fatalf("status = %d %s, want 409", w.Code, w.Body)
	}
	var out map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out["problem"] != modules.FwdConflictDuplicate {
		t.Errorf("problem = %q, want %q", out["problem"], modules.FwdConflictDuplicate)
	}
	if out["error"] == "" {
		t.Error("the answer carries no error text")
	}
}

// Anything else keeps the module result envelope and the 500 it had.
func TestOtherFwdFailuresKeepTheModuleEnvelope(t *testing.T) {
	w := httptest.NewRecorder()
	writeFwdResult(w, map[string]string{"x": "y"}, false, errors.New("firewall not enabled"))
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", w.Code)
	}
	var out struct {
		Status string `json:"status"`
		Error  string `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Status != "failed" || out.Error != "firewall not enabled" {
		t.Fatalf("answer = %+v", out)
	}
}
