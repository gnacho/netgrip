package server

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// The read-only endpoints added for the hardware and certificate pages are
// wired by hand in server.go. A test that only exercises the modules would not
// notice a route that was never registered or a response shape the page
// cannot read, so these go through the mux with a session cookie.

func TestNewReadRoutesAnswer(t *testing.T) {
	s := New("http://127.0.0.1/ubus", "test", false, "", 8090)

	cases := []struct {
		target string
		// fields are the top-level keys the page reads.
		fields []string
	}{
		{"/api/thermal", []string{"zones", "chips", "cooling"}},
		{"/api/fan", []string{"available", "mode", "curve"}},
		{"/api/tls", []string{"active", "panel", "acme_available"}},
		{"/api/acme", []string{"installed", "certificates"}},
		{"/api/wan/usb", []string{"interfaces"}},
		{"/api/repeater", []string{"installed", "uplinks"}},
		{"/api/capabilities", []string{"binaries", "files", "features"}},
	}
	for _, c := range cases {
		rec := authedRequest(t, s, http.MethodGet, c.target, "")
		if rec.Code != http.StatusOK {
			t.Errorf("%s: status %d, body %s", c.target, rec.Code, rec.Body.String())
			continue
		}
		var body map[string]json.RawMessage
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Errorf("%s: not a JSON object: %v", c.target, err)
			continue
		}
		for _, field := range c.fields {
			if _, ok := body[field]; !ok {
				t.Errorf("%s: response has no %q: %s", c.target, field, rec.Body.String())
			}
		}
	}
}

// The risk assessment (#1158) informs the confirmation dialog, so the route
// has to answer with the shape the dialog reads.
func TestLANAssessAnswers(t *testing.T) {
	s := New("http://127.0.0.1/ubus", "test", false, "", 8090)
	body := `{"prev_ip":"192.168.1.1","prev_mask":"24","next_ip":"192.168.1.10","next_mask":"24","next_dhcp":true,"start":100,"end":200}`
	rec := authedRequest(t, s, http.MethodPost, "/api/lan/assess", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d, body %s", rec.Code, rec.Body.String())
	}
	var got struct {
		Warnings []string `json:"warnings"`
		Both     bool     `json:"both_reachable"`
		NewURL   string   `json:"new_url"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("not JSON: %v", err)
	}
	if len(got.Warnings) == 0 || !got.Both || got.NewURL == "" {
		t.Fatalf("unexpected assessment: %s", rec.Body.String())
	}
}

func TestFanSetRejectsAnUnknownMode(t *testing.T) {
	s := New("http://127.0.0.1/ubus", "test", false, "", 8090)
	rec := authedRequest(t, s, http.MethodPost, "/api/fan", `{"mode":"turbo","curve":{"low":55,"high":70,"low_pwm":64,"mid_pwm":160,"high_pwm":255,"crit":85}}`)
	// A failed change is a 500 whose body carries the reason; the client
	// turns that into the message the page shows.
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status %d, body %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Status string `json:"status"`
		Error  string `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Status != "failed" || body.Error == "" {
		t.Fatalf("response = %+v, want a failure with a reason", body)
	}
}

func TestThermalArraysAreNeverNull(t *testing.T) {
	s := New("http://127.0.0.1/ubus", "test", false, "", 8090)
	rec := authedRequest(t, s, http.MethodGet, "/api/thermal", "")
	var body struct {
		Zones   []json.RawMessage `json:"zones"`
		Chips   []json.RawMessage `json:"chips"`
		Cooling []json.RawMessage `json:"cooling"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	// A page that maps over a null crashes; empty is what it expects.
	raw := rec.Body.String()
	for _, field := range []string{`"zones":null`, `"chips":null`, `"cooling":null`} {
		if strings.Contains(raw, field) {
			t.Fatalf("null array in %s", raw)
		}
	}
}

// The WiFi impact assessment (#1226) runs before Save, so the route must
// answer with the shape the dialog reads and must not depend on the body to
// decide who is asking: the client address comes from the connection.
func TestWifiAssessAnswers(t *testing.T) {
	s := New("http://127.0.0.1/ubus", "test", false, "", 8090)
	body := `{"sections":["default_radio0"],"next_ssid":"CasaNueva","client_ip":"10.9.9.9"}`
	rec := authedRequest(t, s, http.MethodPost, "/api/wifi/assess", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d, body %s", rec.Code, rec.Body.String())
	}
	// There is no router behind this test, so the honest answer is "could not
	// place this browser on WiFi", never a claim: on_wifi false, no reasons,
	// and reasons must be an array the UI can map over, not null.
	var got struct {
		OnWifi  bool     `json:"on_wifi"`
		Cuts    bool     `json:"cuts_link"`
		Reasons []string `json:"reasons"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("not JSON: %v", err)
	}
	if got.OnWifi || got.Cuts {
		t.Errorf("no router in the test, expected no claim, got %s", rec.Body.String())
	}
	if got.Reasons == nil {
		t.Errorf("reasons must be an array, got null: %s", rec.Body.String())
	}
}

// The change journal (#1223) is what the history card reads, and undo is the
// dangerous half: it must refuse an id it does not know instead of applying
// nothing and reporting success.
func TestChangesListAndUndoShape(t *testing.T) {
	s := New("http://127.0.0.1/ubus", "test", false, "", 8090)

	rec := authedRequest(t, s, http.MethodGet, "/api/changes", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("list status %d, body %s", rec.Code, rec.Body.String())
	}
	var journal struct {
		Changes []struct {
			ID string `json:"id"`
		} `json:"changes"`
		Capped bool `json:"capped"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &journal); err != nil {
		t.Fatalf("not JSON: %v", err)
	}
	if journal.Changes == nil {
		t.Errorf("changes must be an array, got null: %s", rec.Body.String())
	}

	rec = authedRequest(t, s, http.MethodPost, "/api/changes/undo", `{"id":"does-not-exist"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("undo of an unknown id = %d, want 400: %s", rec.Code, rec.Body.String())
	}

	rec = authedRequest(t, s, http.MethodPost, "/api/changes/undo", `{}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("undo without id = %d, want 400: %s", rec.Code, rec.Body.String())
	}
}
