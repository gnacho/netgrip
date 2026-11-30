package modules

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// stubSpeedTestBounds shrinks the measurement so the runner tests take
// milliseconds instead of the four seconds a real run measures for.
func stubSpeedTestBounds(t *testing.T) {
	t.Helper()
	old := speedTestBounds
	speedTestBounds = speedTestBoundsT{
		downMinDur:   0,
		downMaxBytes: 64 << 10,
		upMinDur:     0,
		upMaxBytes:   64 << 10,
		downChunk:    16 << 10,
		upChunk:      16 << 10,
		pings:        2,
	}
	t.Cleanup(func() { speedTestBounds = old })
}

// stubSpeedTestState points the persisted record at a temp file and drops the
// cached copy, so each test starts from "never measured here".
func stubSpeedTestState(t *testing.T) string {
	t.Helper()
	oldPath, oldRecord := speedTestStatePath, speedTest.record
	speedTestStatePath = filepath.Join(t.TempDir(), "speedtest.json")
	speedTest.Lock()
	speedTest.record = nil
	speedTest.running, speedTest.phase, speedTest.started = false, "", 0
	speedTest.Unlock()
	t.Cleanup(func() {
		speedTestStatePath = oldPath
		speedTest.Lock()
		speedTest.record = oldRecord
		speedTest.running, speedTest.phase, speedTest.started = false, "", 0
		speedTest.Unlock()
	})
	return speedTestStatePath
}

// stubSpeedTestWan pins the uplink probe: the suite runs on a machine with no
// ubus, and the AP/switch branch is exactly what this module has to honour.
func stubSpeedTestWan(t *testing.T, wan bool) {
	t.Helper()
	old := speedTestHasWan
	speedTestHasWan = func() bool { return wan }
	t.Cleanup(func() { speedTestHasWan = old })
}

// fakeSpeedTestServer answers the three Cloudflare endpoints: a light ping, a
// download of exactly `bytes` and a drain for the upload.
func fakeSpeedTestServer(t *testing.T, bytes int, downStatus, upStatus int) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost:
			_, _ = w.Write([]byte("ok"))
			if upStatus != http.StatusOK {
				w.WriteHeader(upStatus)
			}
		case strings.HasPrefix(r.URL.RawQuery, "bytes=0"):
			_, _ = w.Write([]byte("pong"))
		default:
			if downStatus != http.StatusOK {
				w.WriteHeader(downStatus)
				return
			}
			_, _ = w.Write(make([]byte, bytes))
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// Un test completo devuelve SOLO lo que midió: cifras mayores que cero, la
// hora de la medida y el servidor, sin inventar nada cuando el endpoint no da
// tráfico.
func TestRunSpeedTestReportsMeasuredNumbers(t *testing.T) {
	stubSpeedTestBounds(t)
	srv := fakeSpeedTestServer(t, 32<<10, http.StatusOK, http.StatusOK)
	down, up, ping := srv.URL+"/__down", srv.URL+"/__up", srv.URL+"/__down?bytes=0"

	res, err := runSpeedTestEndpoints(context.Background(), SpeedTestProviderCloudflare, down, up, ping, nil)
	if err != nil {
		t.Fatalf("runSpeedTestEndpoints: %v", err)
	}
	if res.DownMbps <= 0 || res.UpMbps <= 0 {
		t.Fatalf("measured speeds must be positive, got down=%.2f up=%.2f", res.DownMbps, res.UpMbps)
	}
	if res.StartedAt == 0 || res.FinishedAt == 0 {
		t.Fatal("a measurement must carry when it ran")
	}
	if res.Server == "" || res.State != "done" {
		t.Fatalf("server=%q state=%q, want the provider host and done", res.Server, res.State)
	}
}

// Un provider que falla devuelve error y NINGUNA cifra: no se rellena con
// ceros que parezcan medidos.
func TestRunSpeedTestFailsWithoutNumbers(t *testing.T) {
	stubSpeedTestBounds(t)
	srv := fakeSpeedTestServer(t, 32<<10, http.StatusInternalServerError, http.StatusOK)
	down, up, ping := srv.URL+"/__down", srv.URL+"/__up", srv.URL+"/__down?bytes=0"

	res, err := runSpeedTestEndpoints(context.Background(), SpeedTestProviderCloudflare, down, up, ping, nil)
	if err == nil {
		t.Fatal("a failing provider must return an error")
	}
	if res.DownMbps != 0 || res.UpMbps != 0 || res.State != "" {
		t.Fatalf("a failed test must not carry numbers, got %+v", res)
	}
	if !strings.Contains(err.Error(), "download") {
		t.Fatalf("the error must name the phase that failed, got %q", err)
	}
}

// Un provider desconocido se rechaza antes de salir a la red.
func TestRunSpeedTestRejectsUnknownProvider(t *testing.T) {
	if _, err := runSpeedTestHTTP(context.Background(), "ookla", nil); err == nil {
		t.Fatal("an unknown provider must be refused")
	}
}

// El resultado sobrevive al reinicio y un fallo posterior NO lo pisa: las
// cifras viejas conservan su hora y el error se anuncia aparte.
func TestSpeedTestRecordSurvivesAndKeepsLastGoodResult(t *testing.T) {
	path := stubSpeedTestState(t)
	stubSpeedTestWan(t, true)
	good := SpeedTestResult{State: "done", DownMbps: 600, UpMbps: 610, FinishedAt: time.Now().Add(-2 * time.Hour).Unix()}
	saveRecordForTest(speedTestRecord{Last: &good, LastAttempt: good.FinishedAt}, path)

	probe := ProbeSpeedTest()
	if probe.State != "done" || probe.DownMbps != 600 || probe.UpMbps != 610 {
		t.Fatalf("probe = %+v, want the persisted measurement", probe.SpeedTestResult)
	}
	if probe.LastError != "" {
		t.Fatalf("no error expected, got %q", probe.LastError)
	}

	// A failed attempt later on: the number stays, the failure is told apart.
	saveRecordForTest(speedTestRecord{Last: &good, LastAttempt: time.Now().Unix(), LastError: "download: HTTP 503", LastErrorAt: time.Now().Unix()}, path)
	probe = ProbeSpeedTest()
	if probe.State != "error" || probe.LastError == "" || probe.Error == "" {
		t.Fatalf("a failed attempt must surface the error, got %+v", probe)
	}
	if probe.DownMbps != 600 || probe.FinishedAt != good.FinishedAt {
		t.Fatalf("the last good measurement must survive a failure, got %+v", probe.SpeedTestResult)
	}
}

// En AP (sin WAN) no hay nada que medir: el probe lo dice y el arranque
// manual se rechaza con ErrNoWAN.
func TestSpeedTestWithoutWan(t *testing.T) {
	stubSpeedTestState(t)
	stubSpeedTestWan(t, false)
	if probe := ProbeSpeedTest(); probe.Applicable || probe.NextRun != 0 {
		t.Fatalf("an AP has no WAN to measure, got %+v", probe)
	}
	if err := StartSpeedTestNow(); err != ErrNoWAN {
		t.Fatalf("StartSpeedTestNow = %v, want ErrNoWAN", err)
	}
}

// El programado solo vence cuando está activo y ha pasado el intervalo desde
// el último intento (fallido o no).
func TestSpeedTestDue(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	cases := []struct {
		name string
		cfg  SpeedTestConfig
		rec  speedTestRecord
		want bool
	}{
		{"disabled never runs", SpeedTestConfig{Enabled: false, IntervalH: 24}, speedTestRecord{}, false},
		{"first enable runs now", SpeedTestConfig{Enabled: true, IntervalH: 24}, speedTestRecord{}, true},
		{"inside the interval waits", SpeedTestConfig{Enabled: true, IntervalH: 24}, speedTestRecord{LastAttempt: now.Add(-23 * time.Hour).Unix()}, false},
		{"after the interval runs", SpeedTestConfig{Enabled: true, IntervalH: 24}, speedTestRecord{LastAttempt: now.Add(-25 * time.Hour).Unix()}, true},
		{"a failure counts as an attempt", SpeedTestConfig{Enabled: true, IntervalH: 6}, speedTestRecord{LastAttempt: now.Add(-time.Hour).Unix(), LastError: "download: HTTP 503"}, false},
	}
	for _, c := range cases {
		if got := speedTestDue(c.cfg, c.rec, now); got != c.want {
			t.Errorf("%s: speedTestDue = %v, want %v", c.name, got, c.want)
		}
	}
}

// La configuración declarada se escribe en las claves UCI que el panel lee, y
// lo que no es una línea plausible se rechaza antes de tocar nada.
func TestWriteSpeedTestConfig(t *testing.T) {
	var sets []string
	SetUciExecForTest(t, func(args ...string) ([]byte, error) {
		sets = append(sets, strings.Join(args, " "))
		return nil, nil
	})

	cfg, err := WriteSpeedTestConfig(SpeedTestConfig{
		Enabled: true, IntervalH: 12, ISP: "  Movistar  ", DownMbps: 600, UpMbps: 600,
	})
	if err != nil {
		t.Fatalf("WriteSpeedTestConfig: %v", err)
	}
	if cfg.ISP != "Movistar" || cfg.Provider != SpeedTestProviderCloudflare {
		t.Fatalf("config not normalised: %+v", cfg)
	}
	joined := strings.Join(sets, "\n")
	for _, want := range []string{
		"set netgrip.speedtest.enabled=1",
		"set netgrip.speedtest.interval=12",
		"set netgrip.speedtest.isp=Movistar",
		"set netgrip.speedtest.down_mbps=600",
		"set netgrip.speedtest.up_mbps=600",
		"commit netgrip",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing uci call %q in:\n%s", want, joined)
		}
	}

	if _, err := WriteSpeedTestConfig(SpeedTestConfig{IntervalH: 12, Provider: "ookla"}); err == nil {
		t.Fatal("an unknown provider must be refused")
	}
	if _, err := WriteSpeedTestConfig(SpeedTestConfig{IntervalH: 12, DownMbps: 500000}); err == nil {
		t.Fatal("an impossible contracted speed must be refused")
	}
	if _, err := WriteSpeedTestConfig(SpeedTestConfig{IntervalH: 3}); err != nil {
		t.Fatalf("an interval outside the list falls back to the default, got %v", err)
	}
	if _, err := WriteSpeedTestConfig(SpeedTestConfig{IntervalH: 12, ISP: "a\nb"}); err == nil {
		t.Fatal("a provider name with a line break must be refused")
	}
}

// La lectura pinta los valores de UCI tal cual (con defaults seguros cuando
// la sección todavía no existe).
func TestReadSpeedTestConfig(t *testing.T) {
	values := map[string]string{
		"netgrip.speedtest.enabled":   "1",
		"netgrip.speedtest.interval":  "6",
		"netgrip.speedtest.provider":  "cloudflare",
		"netgrip.speedtest.isp":       "Vodafone",
		"netgrip.speedtest.down_mbps": "1000",
		"netgrip.speedtest.up_mbps":   "1000",
	}
	SetUciExecForTest(t, func(args ...string) ([]byte, error) {
		if len(args) == 3 && args[0] == "-q" && args[1] == "get" {
			if v, ok := values[args[2]]; ok {
				return []byte(v + "\n"), nil
			}
			return nil, os.ErrNotExist
		}
		return nil, os.ErrNotExist
	})
	cfg := ReadSpeedTestConfig()
	if !cfg.Enabled || cfg.IntervalH != 6 || cfg.ISP != "Vodafone" || cfg.DownMbps != 1000 || cfg.UpMbps != 1000 {
		t.Fatalf("config = %+v, want what UCI holds", cfg)
	}

	SetUciExecForTest(t, func(args ...string) ([]byte, error) { return nil, os.ErrNotExist })
	cfg = ReadSpeedTestConfig()
	if cfg.Enabled || cfg.IntervalH != speedTestDefaultIntervalH || cfg.Provider != SpeedTestProviderCloudflare || cfg.DownMbps != 0 {
		t.Fatalf("defaults = %+v, want disabled, daily, cloudflare and no declared speed", cfg)
	}
}

// NextRun se calcula desde el último intento y el intervalo, y desaparece
// cuando la programación está apagada.
func TestSpeedTestNextRun(t *testing.T) {
	stubSpeedTestState(t)
	stubSpeedTestWan(t, true)
	values := map[string]string{"netgrip.speedtest.enabled": "1", "netgrip.speedtest.interval": "24"}
	SetUciExecForTest(t, func(args ...string) ([]byte, error) {
		if len(args) == 3 && args[2] != "" {
			if v, ok := values[args[2]]; ok {
				return []byte(v), nil
			}
		}
		return nil, os.ErrNotExist
	})
	last := time.Now().Add(-time.Hour).Unix()
	saveRecordForTest(speedTestRecord{LastAttempt: last}, speedTestStatePath)
	probe := ProbeSpeedTest()
	if probe.NextRun != time.Unix(last, 0).Add(24*time.Hour).Unix() {
		t.Fatalf("next_run = %d, want last attempt + 24h", probe.NextRun)
	}

	values["netgrip.speedtest.enabled"] = "0"
	if probe := ProbeSpeedTest(); probe.NextRun != 0 {
		t.Fatalf("a disabled schedule has no next run, got %d", probe.NextRun)
	}
}

func saveRecordForTest(rec speedTestRecord, path string) {
	b, _ := json.Marshal(rec)
	_ = os.WriteFile(path, b, 0600)
	speedTest.Lock()
	speedTest.record = nil
	speedTest.Unlock()
}
