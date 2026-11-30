package server

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gnacho/netgrip/internal/modules"
)

// stubSpeedTestHandlers prepares the module for a handler test: no WAN unless
// the case says so, a runner that answers instantly and never leaves the
// machine, and a state file under the test's temp dir.
func stubSpeedTestHandlers(t *testing.T, wan bool, res modules.SpeedTestResult) {
	t.Helper()
	modules.SetSpeedTestSeamsForTest(t,
		func() bool { return wan },
		func(context.Context, string, func(string)) (modules.SpeedTestResult, error) {
			return res, nil
		},
		filepath.Join(t.TempDir(), "speedtest.json"),
	)
	modules.SetUciExecForTest(t, func(args ...string) ([]byte, error) { return nil, http.ErrNotSupported })
}

// GET /api/speedtest responde el probe completo: medida, línea declarada,
// programación y si aquí se puede medir.
func TestSpeedTestGetHandler(t *testing.T) {
	stubSpeedTestHandlers(t, false, modules.SpeedTestResult{})
	s := New("http://127.0.0.1/ubus", "test", false, "", 8090)

	rec := authedRequest(t, s, "GET", "/api/speedtest", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/speedtest: %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var probe modules.SpeedTestProbe
	if err := json.Unmarshal(rec.Body.Bytes(), &probe); err != nil {
		t.Fatalf("response is not a speed test probe: %v", err)
	}
	if probe.State != "idle" {
		t.Errorf("state = %q, want idle on a device that never measured", probe.State)
	}
	if probe.Applicable {
		t.Error("a device without WAN must not offer a measurement")
	}
	if probe.Config.IntervalH != 24 || probe.Config.Provider != "cloudflare" {
		t.Errorf("defaults = %+v, want daily on cloudflare", probe.Config)
	}
	if probe.DataUsageMB <= 0 {
		t.Error("the card warns about data: the worst case must be computed, not guessed")
	}
}

// En AP el botón no manda nada a la red: 409 con la razón.
func TestSpeedTestPostWithoutWanIsConflict(t *testing.T) {
	stubSpeedTestHandlers(t, false, modules.SpeedTestResult{})
	s := New("http://127.0.0.1/ubus", "test", false, "", 8090)

	rec := authedRequest(t, s, "POST", "/api/speedtest", "")
	if rec.Code != http.StatusConflict {
		t.Fatalf("POST /api/speedtest without WAN: %d, want 409", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "WAN") {
		t.Fatalf("the 409 must say why: %s", rec.Body.String())
	}
}

// Con WAN el test arranca y el resultado acaba en el probe con su hora: lo que
// se mide es lo que se enseña.
func TestSpeedTestPostRunsAndReportsTheResult(t *testing.T) {
	measured := modules.SpeedTestResult{
		State: "done", DownMbps: 601.4, UpMbps: 598.9,
		StartedAt: time.Now().Unix(), FinishedAt: time.Now().Unix(), Server: "speed.cloudflare.com",
	}
	stubSpeedTestHandlers(t, true, measured)
	s := New("http://127.0.0.1/ubus", "test", false, "", 8090)

	if rec := authedRequest(t, s, "POST", "/api/speedtest", ""); rec.Code != http.StatusOK {
		t.Fatalf("POST /api/speedtest: %d, want 200: %s", rec.Code, rec.Body.String())
	}

	deadline := time.Now().Add(2 * time.Second)
	for {
		rec := authedRequest(t, s, "GET", "/api/speedtest", "")
		var probe modules.SpeedTestProbe
		if err := json.Unmarshal(rec.Body.Bytes(), &probe); err != nil {
			t.Fatalf("GET after running: %v", err)
		}
		if probe.State == "done" {
			if probe.DownMbps != measured.DownMbps || probe.UpMbps != measured.UpMbps {
				t.Fatalf("reported %.1f/%.1f, measured %.1f/%.1f", probe.DownMbps, probe.UpMbps, measured.DownMbps, measured.UpMbps)
			}
			if probe.FinishedAt == 0 {
				t.Error("the measurement must say when it ran")
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the test never finished, state=%q", probe.State)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// PUT /api/speedtest/config guarda la línea declarada y la periodicidad, y
// rechaza lo que no puede ser cierto.
func TestSpeedTestConfigHandler(t *testing.T) {
	stubSpeedTestHandlers(t, true, modules.SpeedTestResult{})
	values := map[string]string{}
	modules.SetUciExecForTest(t, func(args ...string) ([]byte, error) {
		switch {
		case len(args) == 2 && args[0] == "set":
			if k, v, ok := strings.Cut(args[1], "="); ok {
				values[k] = v
				return nil, nil
			}
		case len(args) == 2 && args[0] == "commit":
			return nil, nil
		case len(args) == 3 && args[0] == "-q" && args[1] == "get":
			if v, ok := values[args[2]]; ok {
				return []byte(v), nil
			}
		}
		return nil, http.ErrNotSupported
	})
	s := New("http://127.0.0.1/ubus", "test", false, "", 8090)

	body := `{"enabled":true,"interval_hours":12,"isp":"Movistar","down_mbps":600,"up_mbps":600}`
	rec := authedRequest(t, s, "PUT", "/api/speedtest/config", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT /api/speedtest/config: %d, want 200: %s", rec.Code, rec.Body.String())
	}
	var probe modules.SpeedTestProbe
	if err := json.Unmarshal(rec.Body.Bytes(), &probe); err != nil {
		t.Fatalf("PUT response: %v", err)
	}
	if probe.Config.ISP != "Movistar" || probe.Config.IntervalH != 12 || probe.Config.DownMbps != 600 {
		t.Fatalf("saved config = %+v", probe.Config)
	}

	bad := `{"interval_hours":12,"provider":"ookla"}`
	if rec := authedRequest(t, s, "PUT", "/api/speedtest/config", bad); rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown provider: %d, want 400", rec.Code)
	}
	bad = `{"interval_hours":12,"down_mbps":900000}`
	if rec := authedRequest(t, s, "PUT", "/api/speedtest/config", bad); rec.Code != http.StatusBadRequest {
		t.Fatalf("impossible speed: %d, want 400", rec.Code)
	}
}
