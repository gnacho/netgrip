package server

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gnacho/netgrip/internal/modules"
)

// fakeAccessUci answers the netgrip access options with fixed values, enough
// for the handler to decide whether a combination is safe before it touches
// any uci write or the executor.
func fakeAccessUci(t *testing.T, port, https string) {
	t.Helper()
	modules.SetUciExecForTest(t, func(args ...string) ([]byte, error) {
		if len(args) >= 2 && args[len(args)-2] == "get" {
			switch args[len(args)-1] {
			case "netgrip.main.port":
				return []byte(port + "\n"), nil
			case "netgrip.main.https":
				return []byte(https + "\n"), nil
			}
		}
		return nil, errors.New("Entry not found")
	})
}

// Port 443 is the TLS port: saving plaintext there is the exact state the
// field incident produced, so the handler refuses it instead of coercing.
func TestPanelPort443WithoutHTTPSRejected(t *testing.T) {
	fakeAccessUci(t, "8090", "0")
	s := New("http://127.0.0.1/ubus", "test", false, "", 8090)

	rec := httptest.NewRecorder()
	s.handleAccessSet(rec, httptest.NewRequest(http.MethodPost, "/api/access",
		strings.NewReader(`{"target":"panel","panel_port":443}`)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "443") {
		t.Errorf("error must mention 443: %s", rec.Body.String())
	}
}

// The secure switch is not a bare toggle on the wire: the request has to say
// which way it goes, or a malformed client would silently turn access off.
func TestSecureTargetRequiresValue(t *testing.T) {
	s := New("http://127.0.0.1/ubus", "test", false, "", 8090)

	rec := httptest.NewRecorder()
	s.handleAccessSet(rec, httptest.NewRequest(http.MethodPost, "/api/access",
		strings.NewReader(`{"target":"secure"}`)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "secure") {
		t.Errorf("error must mention secure: %s", rec.Body.String())
	}
}

// Turning HTTPS off while the panel stays on 443 is the same incident from the
// other direction, and must be refused with the port move spelled out.
func TestDisableHTTPSOn443Rejected(t *testing.T) {
	fakeAccessUci(t, "443", "1")
	s := New("http://127.0.0.1/ubus", "test", true, "", 443)

	rec := httptest.NewRecorder()
	s.handleHTTPSSet(rec, httptest.NewRequest(http.MethodPost, "/api/https",
		strings.NewReader(`{"enabled":false}`)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "443") {
		t.Errorf("error must mention 443: %s", rec.Body.String())
	}
}
