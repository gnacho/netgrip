package server

import (
	"encoding/json"
	"net/http/httptest"
	"testing"
)

// The card used to be told 8080 while the process served on 8090 (#912).
// The handler has to report the port this process listens on: UCI only says
// what the next start will use.
func TestAccessGetReportsTheRunningListener(t *testing.T) {
	s := New("http://127.0.0.1/ubus", "test", true, "/tmp/cert.pem", 8090)

	rec := httptest.NewRecorder()
	s.handleAccessGet(rec, httptest.NewRequest("GET", "/api/access", nil))
	if rec.Code != 200 {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	var probe struct {
		Panel struct {
			HTTPPort     int  `json:"http_port"`
			ServingPort  int  `json:"serving_port"`
			ServingHTTPS bool `json:"serving_https"`
		} `json:"panel"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &probe); err != nil {
		t.Fatalf("invalid json: %v", err)
	}
	if probe.Panel.ServingPort != 8090 {
		t.Errorf("serving_port = %d, want 8090: the listener this process owns", probe.Panel.ServingPort)
	}
	if !probe.Panel.ServingHTTPS {
		t.Error("serving_https must follow the -https the panel was built with")
	}
	// No netgrip section on the test machine, which is exactly the AX9000
	// case: the configured value falls back to the init script's 8090
	// instead of the old 8080.
	if probe.Panel.HTTPPort != 8090 {
		t.Errorf("http_port = %d, want 8090 (init script fallback)", probe.Panel.HTTPPort)
	}
}
