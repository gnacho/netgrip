package modules

// Test de velocidad de la línea (#637, #919).
//
// Se ejecuta EN EL ROUTER: mide la línea del operador, no el WiFi del móvil
// que abre el panel. El motor es el runner HTTP que ya usa NetPulse:
// endpoints fijos de Cloudflare (speed.cloudflare.com/__down y /__up),
// Go puro, sin binarios externos ni protocolos nuevos.
//
// El test es de un solo uso a la vez (dos saturarían el enlace y falsearían
// ambas cifras) y desde #919 se puede programar: la línea declarada (proveedor
// y velocidad contratada) y la periodicidad viven en UCI
// (netgrip.speedtest.*) y el resultado vive en /etc/netgrip/speedtest.json,
// el mismo patrón que el auto-update. El scheduler es una goroutine dentro
// del proceso: un paquete OpenWrt no tiene systemd al que delegarlo.
//
// Honestidad del dato: un fallo NUNCA deja un número. Las cifras y su hora
// viajan juntas en la última medición buena, y el error de un intento fallido
// se anuncia aparte con su propia fecha.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// SpeedTestProviderCloudflare is the only measurement provider for now: fixed
// endpoints, no configuration, no instance to trust. The key is persisted so
// a future provider does not have to migrate the config.
const SpeedTestProviderCloudflare = "cloudflare"

// SpeedTestIntervals are the periodicities the scheduler honours, in hours.
// Six hours is the floor because every run saturates the line and spends
// data, and the card says so next to the button.
var SpeedTestIntervals = []int{6, 12, 24, 168}

const (
	speedTestDefaultIntervalH = 24
	speedTestMaxSpeedMbps     = 100000
	// Cada fase del runner HTTP dura unos segundos; el contexto acota el test
	// entero para que un enlace roto no deje la tarjeta "en marcha" para
	// siempre.
	speedTestTimeout = 3 * time.Minute
	speedTestTick    = time.Minute
)

// speedTestStatePath is where the last measurement and the last failure live.
// A variable so tests never write under /etc.
var speedTestStatePath = "/etc/netgrip/speedtest.json"

// speedTestHasWan is the uplink probe, a variable for the same reason the ubus
// backend is: the suite runs on a machine with no WAN, and "AP has nothing to
// measure" is exactly the branch that must stay honest.
var speedTestHasWan = hasWan

// ErrSpeedTestRunning is returned when a measurement is already in flight: a
// second one would share the line and both numbers would be wrong.
var ErrSpeedTestRunning = errors.New("a speed test is already running")

// ErrNoWAN is returned in AP mode (and on a switch): there is no uplink to
// measure, so no test is launched and no number is invented.
var ErrNoWAN = errors.New("no WAN uplink to measure")

// SpeedTestConfig is the declared line and the schedule, as the panel edits
// it. DownMbps and UpMbps are the contracted speeds; 0 means not declared,
// never "zero speed".
type SpeedTestConfig struct {
	Enabled   bool    `json:"enabled"`
	IntervalH int     `json:"interval_hours"`
	Provider  string  `json:"provider"`
	ISP       string  `json:"isp"`
	DownMbps  float64 `json:"down_mbps"`
	UpMbps    float64 `json:"up_mbps"`
}

// SpeedTestResult is the public view of a measurement. State is idle (never
// measured here), running, done or error. The numbers always belong to the
// last successful run and carry its timestamp; an error run adds Error and
// leaves them alone instead of writing zeros that look measured.
type SpeedTestResult struct {
	State      string  `json:"state"`
	Phase      string  `json:"phase,omitempty"` // download | upload
	DownMbps   float64 `json:"down_mbps"`
	UpMbps     float64 `json:"up_mbps"`
	PingMs     float64 `json:"ping_ms,omitempty"`
	Server     string  `json:"server,omitempty"`
	Error      string  `json:"error,omitempty"`
	StartedAt  int64   `json:"started_at,omitempty"`
	FinishedAt int64   `json:"finished_at,omitempty"`
	Origin     string  `json:"origin,omitempty"` // manual | scheduled
}

// SpeedTestProbe is the API view: the measurement, the declared line, the
// schedule and whether a run makes sense on this device at all.
type SpeedTestProbe struct {
	SpeedTestResult
	Config      SpeedTestConfig `json:"config"`
	Running     bool            `json:"running"`
	Applicable  bool            `json:"applicable"`
	NextRun     int64           `json:"next_run,omitempty"` // unix seconds
	DataUsageMB int             `json:"data_usage_mb"`      // worst case of one run
	LastError   string          `json:"last_error,omitempty"`
	LastErrorAt int64           `json:"last_error_at,omitempty"`
}

// speedTestRecord is what survives a restart: the last good measurement, the
// last attempt and the error of a failed one. Kept apart so an old number is
// never presented as something the router just measured.
type speedTestRecord struct {
	Last        *SpeedTestResult `json:"last,omitempty"`
	LastAttempt int64            `json:"last_attempt,omitempty"`
	LastError   string           `json:"last_error,omitempty"`
	LastErrorAt int64            `json:"last_error_at,omitempty"`
}

func (c SpeedTestConfig) normalized() SpeedTestConfig {
	c.ISP = strings.TrimSpace(c.ISP)
	if len(c.ISP) > 64 {
		c.ISP = c.ISP[:64]
	}
	if c.Provider == "" {
		c.Provider = SpeedTestProviderCloudflare
	}
	if !validSpeedTestInterval(c.IntervalH) {
		c.IntervalH = speedTestDefaultIntervalH
	}
	if c.DownMbps < 0 {
		c.DownMbps = 0
	}
	if c.UpMbps < 0 {
		c.UpMbps = 0
	}
	return c
}

func validSpeedTestInterval(h int) bool {
	for _, v := range SpeedTestIntervals {
		if h == v {
			return true
		}
	}
	return false
}

func validSpeedTestProvider(p string) bool {
	return p == "" || p == SpeedTestProviderCloudflare
}

// ReadSpeedTestConfig loads the declared line and the schedule from UCI. The
// defaults are deliberate: the periodic test is off until the user turns it
// on (it spends data), daily when enabled, and Cloudflare as the provider.
func ReadSpeedTestConfig() SpeedTestConfig {
	c := SpeedTestConfig{IntervalH: speedTestDefaultIntervalH, Provider: SpeedTestProviderCloudflare}
	c.Enabled = uciGet("netgrip.speedtest.enabled") == "1"
	if n, err := strconv.Atoi(uciGet("netgrip.speedtest.interval")); err == nil {
		c.IntervalH = n
	}
	if v := uciGet("netgrip.speedtest.provider"); v != "" {
		c.Provider = v
	}
	c.ISP = uciGet("netgrip.speedtest.isp")
	if f, err := strconv.ParseFloat(uciGet("netgrip.speedtest.down_mbps"), 64); err == nil {
		c.DownMbps = f
	}
	if f, err := strconv.ParseFloat(uciGet("netgrip.speedtest.up_mbps"), 64); err == nil {
		c.UpMbps = f
	}
	return c.normalized()
}

// WriteSpeedTestConfig persists the declared line and the schedule. It
// refuses what would make the card lie later: an unknown provider, a speed
// that is not a plausible line, or an ISP name that is not a name.
func WriteSpeedTestConfig(c SpeedTestConfig) (SpeedTestConfig, error) {
	c = c.normalized()
	if !validSpeedTestProvider(c.Provider) {
		return c, fmt.Errorf("unsupported speed test provider %q", c.Provider)
	}
	if c.DownMbps > speedTestMaxSpeedMbps || c.UpMbps > speedTestMaxSpeedMbps {
		return c, fmt.Errorf("contracted speed must be at most %d Mbps", speedTestMaxSpeedMbps)
	}
	if strings.ContainsAny(c.ISP, "\r\n\t") {
		return c, errors.New("the provider name cannot contain tabs or line breaks")
	}
	sets := []string{
		"netgrip.speedtest=speedtest",
		"netgrip.speedtest.enabled=" + boolText(c.Enabled),
		"netgrip.speedtest.interval=" + strconv.Itoa(c.IntervalH),
		"netgrip.speedtest.provider=" + c.Provider,
		"netgrip.speedtest.isp=" + c.ISP,
		"netgrip.speedtest.down_mbps=" + strconv.FormatFloat(c.DownMbps, 'f', -1, 64),
		"netgrip.speedtest.up_mbps=" + strconv.FormatFloat(c.UpMbps, 'f', -1, 64),
	}
	for _, kv := range sets {
		if _, err := uciExec("set", kv); err != nil {
			return c, fmt.Errorf("uci set %s: %w", kv, err)
		}
	}
	if _, err := uciExec("commit", "netgrip"); err != nil {
		return c, fmt.Errorf("uci commit: %w", err)
	}
	return c, nil
}

func boolText(v bool) string {
	if v {
		return "1"
	}
	return "0"
}

/* ── estado persistido ──────────────────────────────────────────────────── */

var speedTest = struct {
	sync.Mutex
	running bool
	phase   string
	started int64
	record  *speedTestRecord
}{}

// speedTestRecordOf returns a copy of the persisted bookkeeping, loading it
// from disk on first use (missing file = never measured here, not an error).
func speedTestRecordOf() speedTestRecord {
	speedTest.Lock()
	defer speedTest.Unlock()
	return *speedTestRecordPtrLocked()
}

// speedTestRecordPtrLocked is the record itself for callers that hold the
// lock and are about to change it (a copy would lose their writes).
func speedTestRecordPtrLocked() *speedTestRecord {
	if speedTest.record == nil {
		rec := speedTestRecord{}
		if b, err := os.ReadFile(speedTestStatePath); err == nil {
			_ = json.Unmarshal(b, &rec)
		}
		speedTest.record = &rec
	}
	return speedTest.record
}

// saveSpeedTestRecordLocked writes the record. The caller holds speedTest.
func saveSpeedTestRecordLocked() {
	if speedTest.record == nil {
		return
	}
	b, err := json.MarshalIndent(*speedTest.record, "", "  ")
	if err != nil {
		return
	}
	tmp := speedTestStatePath + ".tmp"
	if err := os.MkdirAll(filepath.Dir(speedTestStatePath), 0755); err != nil {
		log.Printf("netgrip: speedtest state: %v", err)
		return
	}
	if err := os.WriteFile(tmp, b, 0600); err != nil {
		log.Printf("netgrip: speedtest state: %v", err)
		return
	}
	if err := os.Rename(tmp, speedTestStatePath); err != nil {
		log.Printf("netgrip: speedtest state: %v", err)
	}
}

/* ── runner HTTP ────────────────────────────────────────────────────────── */

// speedTestBounds bounds one measurement. A variable so tests can measure for
// a few milliseconds against an httptest server instead of waiting the real
// four seconds, without changing what production does.
type speedTestBoundsT struct {
	downMinDur   time.Duration
	downMaxBytes int64
	upMinDur     time.Duration
	upMaxBytes   int64
	downChunk    int64
	upChunk      int64
	pings        int
}

var speedTestBounds = speedTestBoundsT{
	downMinDur:   4 * time.Second,
	downMaxBytes: 128 << 20,
	upMinDur:     3 * time.Second,
	upMaxBytes:   64 << 20,
	downChunk:    8 << 20,
	upChunk:      4 << 20,
	pings:        5,
}

// speedTestHTTPClient is the client of the runner (injectable for tests).
var speedTestHTTPClient = &http.Client{Timeout: 60 * time.Second}

// SpeedTestRunnerFunc measures one run. runSpeedTestHTTP is production; tests
// swap it so a handler test never leaves the machine.
type SpeedTestRunnerFunc func(ctx context.Context, provider string, onPhase func(string)) (SpeedTestResult, error)

var speedTestRunner SpeedTestRunnerFunc = runSpeedTestHTTP

// speedTestEndpoints returns the public endpoints of the Cloudflare test the
// browser uses at speed.cloudflare.com. Fixed on purpose: nothing to
// configure and nothing to trust beyond Cloudflare itself.
func speedTestEndpoints() (down, up, ping string) {
	return "https://speed.cloudflare.com/__down",
		"https://speed.cloudflare.com/__up",
		"https://speed.cloudflare.com/__down?bytes=0"
}

// runSpeedTestHTTP measures ping, download and upload against the provider's
// endpoints. onPhase reports the phase the runner is in (the card shows it).
// Any failure returns an error and no numbers: a result either has a real
// measurement behind it or does not exist.
func runSpeedTestHTTP(ctx context.Context, provider string, onPhase func(string)) (SpeedTestResult, error) {
	if provider == "" {
		provider = SpeedTestProviderCloudflare
	}
	if provider != SpeedTestProviderCloudflare {
		return SpeedTestResult{}, fmt.Errorf("unsupported speed test provider %q", provider)
	}
	down, up, ping := speedTestEndpoints()
	return runSpeedTestEndpoints(ctx, provider, down, up, ping, onPhase)
}

func runSpeedTestEndpoints(ctx context.Context, provider, down, up, ping string, onPhase func(string)) (SpeedTestResult, error) {
	started := time.Now()
	best, err := measureSpeedTestPing(ctx, ping)
	if err != nil {
		return SpeedTestResult{}, fmt.Errorf("ping: %w", err)
	}
	if onPhase != nil {
		onPhase("download")
	}
	downMbps, err := measureSpeedTestDown(ctx, down)
	if err != nil {
		return SpeedTestResult{}, fmt.Errorf("download: %w", err)
	}
	if onPhase != nil {
		onPhase("upload")
	}
	upMbps, err := measureSpeedTestUp(ctx, up)
	if err != nil {
		return SpeedTestResult{}, fmt.Errorf("upload: %w", err)
	}
	if downMbps <= 0 || upMbps <= 0 {
		return SpeedTestResult{}, fmt.Errorf("the provider returned no measurable traffic (%.2f down, %.2f up Mbps)", downMbps, upMbps)
	}
	pingMs := float64(best.Microseconds()) / 1000.0
	return SpeedTestResult{
		State:      "done",
		DownMbps:   roundSpeedTestMbps(downMbps),
		UpMbps:     roundSpeedTestMbps(upMbps),
		PingMs:     pingMs,
		Server:     "speed.cloudflare.com",
		StartedAt:  started.Unix(),
		FinishedAt: time.Now().Unix(),
	}, nil
}

func roundSpeedTestMbps(v float64) float64 {
	return float64(int64(v*10+0.5)) / 10
}

func measureSpeedTestPing(ctx context.Context, url string) (time.Duration, error) {
	var best time.Duration
	for i := 0; i < speedTestBounds.pings; i++ {
		start := time.Now()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return 0, err
		}
		resp, err := speedTestHTTPClient.Do(req)
		if err != nil {
			return 0, err
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1024))
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return 0, fmt.Errorf("HTTP %d", resp.StatusCode)
		}
		if d := time.Since(start); best == 0 || d < best {
			best = d
		}
	}
	return best, nil
}

func measureSpeedTestDown(ctx context.Context, url string) (float64, error) {
	var total int64
	start := time.Now()
	for total < speedTestBounds.downMaxBytes {
		u := url
		if !strings.Contains(u, "bytes=") {
			u = u + "?bytes=" + strconv.FormatInt(speedTestBounds.downChunk, 10)
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return 0, err
		}
		resp, err := speedTestHTTPClient.Do(req)
		if err != nil {
			return 0, err
		}
		n, cerr := io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		if cerr != nil {
			return 0, cerr
		}
		if resp.StatusCode != http.StatusOK {
			return 0, fmt.Errorf("HTTP %d", resp.StatusCode)
		}
		if n == 0 {
			return 0, errors.New("the download endpoint returned 0 bytes")
		}
		total += n
		if time.Since(start) >= speedTestBounds.downMinDur {
			break
		}
	}
	return speedTestMbps(total, time.Since(start)), nil
}

func measureSpeedTestUp(ctx context.Context, url string) (float64, error) {
	chunk := make([]byte, speedTestBounds.upChunk)
	var total int64
	start := time.Now()
	for total < speedTestBounds.upMaxBytes {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(chunk))
		if err != nil {
			return 0, err
		}
		req.ContentLength = int64(len(chunk))
		req.Header.Set("Content-Type", "application/octet-stream")
		resp, err := speedTestHTTPClient.Do(req)
		if err != nil {
			return 0, err
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return 0, fmt.Errorf("HTTP %d", resp.StatusCode)
		}
		total += int64(len(chunk))
		if time.Since(start) >= speedTestBounds.upMinDur {
			break
		}
	}
	return speedTestMbps(total, time.Since(start)), nil
}

func speedTestMbps(n int64, d time.Duration) float64 {
	if d <= 0 {
		return 0
	}
	return float64(n) * 8 / d.Seconds() / 1e6
}

/* ── ejecución ──────────────────────────────────────────────────────────── */

// SetSpeedTestSeamsForTest replaces the uplink probe, the runner and the state
// file for the duration of a test and restores them on cleanup. It lives here
// (not in a _test.go) because the server package's handler tests need it too,
// like auth.SecretPathForTest and ubus.SetBackendForTest.
func SetSpeedTestSeamsForTest(t testT, wan func() bool, runner SpeedTestRunnerFunc, statePath string) {
	t.Helper()
	oldWan, oldRunner, oldPath := speedTestHasWan, speedTestRunner, speedTestStatePath
	if wan != nil {
		speedTestHasWan = wan
	}
	if runner != nil {
		speedTestRunner = runner
	}
	if statePath != "" {
		speedTestStatePath = statePath
	}
	speedTest.Lock()
	oldRecord := speedTest.record
	speedTest.record = nil
	speedTest.running, speedTest.phase, speedTest.started = false, "", 0
	speedTest.Unlock()
	t.Cleanup(func() {
		speedTestHasWan, speedTestRunner, speedTestStatePath = oldWan, oldRunner, oldPath
		speedTest.Lock()
		speedTest.record = oldRecord
		speedTest.running, speedTest.phase, speedTest.started = false, "", 0
		speedTest.Unlock()
	})
}

// SpeedTestStatus returns the current view of the measurement (compatibility
// name for the API layer).
func SpeedTestStatus() SpeedTestResult { return ProbeSpeedTest().SpeedTestResult }

// ProbeSpeedTest composes the whole picture: measurement, declared line,
// schedule, whether a run is possible here and when the next one is due.
func ProbeSpeedTest() SpeedTestProbe {
	cfg := ReadSpeedTestConfig()
	out := SpeedTestProbe{
		Config:      cfg,
		Applicable:  speedTestHasWan(),
		DataUsageMB: int((speedTestBounds.downMaxBytes + speedTestBounds.upMaxBytes) / (1 << 20)),
	}

	speedTest.Lock()
	running, phase, started := speedTest.running, speedTest.phase, speedTest.started
	rec := *speedTestRecordPtrLocked()
	speedTest.Unlock()

	out.Running = running
	out.LastError = rec.LastError
	out.LastErrorAt = rec.LastErrorAt
	switch {
	case running:
		out.State = "running"
		out.Phase = phase
		out.StartedAt = started
	case rec.Last != nil:
		out.SpeedTestResult = *rec.Last
		// The last attempt failed after the last good measurement: the number
		// is still the good one (with its own hour) and the failure is told
		// apart, never dressed as a fresh result.
		if rec.LastErrorAt >= rec.Last.FinishedAt && rec.LastErrorAt > 0 {
			out.State = "error"
			out.Error = rec.LastError
			out.Phase = ""
		}
	default:
		out.State = "idle"
		if rec.LastErrorAt > 0 {
			out.State = "error"
			out.Error = rec.LastError
		}
	}

	if cfg.Enabled && out.Applicable {
		base := time.Now()
		if rec.LastAttempt > 0 {
			base = time.Unix(rec.LastAttempt, 0).Add(time.Duration(cfg.IntervalH) * time.Hour)
		}
		if base.Before(time.Now()) {
			base = time.Now().Add(speedTestTick)
		}
		out.NextRun = base.Unix()
	}
	return out
}

// StartSpeedTestNow launches a measurement in the background. It returns
// ErrSpeedTestRunning when one is already in flight and ErrNoWAN when the
// device has no uplink, so the handler answers 409 with the real reason.
func StartSpeedTestNow() error {
	if !speedTestHasWan() {
		return ErrNoWAN
	}
	speedTest.Lock()
	if speedTest.running {
		speedTest.Unlock()
		return ErrSpeedTestRunning
	}
	speedTest.running = true
	speedTest.phase = "download"
	speedTest.started = time.Now().Unix()
	speedTest.Unlock()
	go runSpeedTest("manual")
	return nil
}

// StartSpeedTestScheduler runs the periodic loop. An in-process goroutine,
// like the rest of the panel: an OpenWrt package has no systemd unit to hand
// it to, and a cron entry would live outside the config the card shows.
func StartSpeedTestScheduler() {
	log.Printf("netgrip: speed test scheduler started")
	go func() {
		for {
			speedTestTickOnce()
			time.Sleep(speedTestTick)
		}
	}()
}

func speedTestTickOnce() {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("netgrip: speed test scheduler recovered: %v", r)
		}
	}()
	cfg := ReadSpeedTestConfig()
	if !cfg.Enabled || !speedTestHasWan() {
		return
	}
	if !speedTestDue(cfg, speedTestRecordOf(), time.Now()) {
		return
	}
	speedTest.Lock()
	if speedTest.running {
		speedTest.Unlock()
		return
	}
	speedTest.running = true
	speedTest.phase = "download"
	speedTest.started = time.Now().Unix()
	speedTest.Unlock()
	runSpeedTest("scheduled")
}

// speedTestDue decides whether the periodic run should start: enabled and the
// interval elapsed since the last ATTEMPT, so a line that fails every time is
// retried at its interval instead of on every tick.
func speedTestDue(cfg SpeedTestConfig, rec speedTestRecord, now time.Time) bool {
	if !cfg.Enabled {
		return false
	}
	if rec.LastAttempt == 0 {
		return true
	}
	return now.Sub(time.Unix(rec.LastAttempt, 0)) >= time.Duration(cfg.IntervalH)*time.Hour
}

// runSpeedTest runs one measurement assuming the running slot is taken, and
// releases it on the way out, whatever happens.
func runSpeedTest(origin string) {
	defer func() {
		speedTest.Lock()
		defer speedTest.Unlock()
		if r := recover(); r != nil {
			log.Printf("netgrip: speed test recovered: %v", r)
			rec := speedTestRecordPtrLocked()
			rec.LastAttempt = time.Now().Unix()
			rec.LastError = fmt.Sprintf("panic: %v", r)
			rec.LastErrorAt = time.Now().Unix()
		}
		saveSpeedTestRecordLocked()
		speedTest.running, speedTest.phase = false, ""
	}()

	cfg := ReadSpeedTestConfig()
	ctx, cancel := context.WithTimeout(context.Background(), speedTestTimeout)
	defer cancel()
	res, err := speedTestRunner(ctx, cfg.Provider, func(phase string) {
		speedTest.Lock()
		speedTest.phase = phase
		speedTest.Unlock()
	})

	speedTest.Lock()
	defer speedTest.Unlock()
	rec := speedTestRecordPtrLocked()
	rec.LastAttempt = time.Now().Unix()
	if err != nil {
		rec.LastError = err.Error()
		rec.LastErrorAt = time.Now().Unix()
		log.Printf("netgrip: speed test (%s) failed: %v", origin, err)
		return
	}
	res.Origin = origin
	rec.Last = &res
	rec.LastError = ""
	rec.LastErrorAt = 0
	saveSpeedTestRecordLocked()
	log.Printf("netgrip: speed test (%s): %.1f down / %.1f up Mbps", origin, res.DownMbps, res.UpMbps)
}
