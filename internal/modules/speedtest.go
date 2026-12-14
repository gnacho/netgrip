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
	"sync/atomic"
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
	// History is the recent series for the chart, oldest first.
	History []SpeedTestResult `json:"history,omitempty"`
}

// speedTestRecord is what survives a restart: the last good measurement, the
// last attempt and the error of a failed one. Kept apart so an old number is
// never presented as something the router just measured.
type speedTestRecord struct {
	Last        *SpeedTestResult `json:"last,omitempty"`
	LastAttempt int64            `json:"last_attempt,omitempty"`
	LastError   string           `json:"last_error,omitempty"`
	LastErrorAt int64            `json:"last_error_at,omitempty"`
	// History is the recent good measurements, oldest first, capped so the
	// file cannot grow without bound. It is what the chart draws; Last is
	// kept for the quick readouts that only want the newest one.
	History []SpeedTestResult `json:"history,omitempty"`
}

// speedTestHistoryMax bounds the stored series. 30 points is a month of daily
// runs or a few days of frequent ones, enough for the chart and small enough
// to write on every run without a compaction story.
const speedTestHistoryMax = 30

// pushSpeedTestHistory appends a good run and trims the tail to the cap.
func pushSpeedTestHistory(rec *speedTestRecord, res SpeedTestResult) {
	rec.History = append(rec.History, res)
	if len(rec.History) > speedTestHistoryMax {
		rec.History = rec.History[len(rec.History)-speedTestHistoryMax:]
	}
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

// speedTestBounds bounds one measurement. Measured on an AX9000 (four cores,
// 1 Gbps line): a single stream stalls at 60-270 Mbps, four streams reach
// ~700, eight reach 822 and sixteen 900, while the CPU peaks at 65-80 % of a
// core and averages under 40 % overall. So download runs eight parallel
// streams of 4 MiB. Upload is CPU-bound on the router (encrypting one core):
// four streams gave the best result (200-425 Mbps), and more streams made it
// worse, so it keeps four.
//
// The window is measured after a ramp that is discarded: the first second and
// a half is TLS handshakes and TCP slow start, and averaging it in is exactly
// what made the old runner report a fraction of the line. The byte caps bound
// the data a run can spend, and the card says that number.
type speedTestBoundsT struct {
	ramp        time.Duration
	downWindow  time.Duration
	upWindow    time.Duration
	downStreams int
	upStreams   int
	downChunk   int64
	upChunk     int64
	maxDown     int64
	maxUp       int64
	pings       int
}

var speedTestBounds = speedTestBoundsT{
	ramp:        1500 * time.Millisecond,
	downWindow:  5 * time.Second,
	upWindow:    5 * time.Second,
	downStreams: 8,
	upStreams:   4,
	downChunk:   4 << 20,
	upChunk:     4 << 20,
	maxDown:     640 << 20,
	maxUp:       320 << 20,
	pings:       5,
}

// speedTestHTTPClient is the client of the runner (injectable for tests). The
// pool is sized for the parallel streams: the default two idle connections per
// host would close and reopen TCP+TLS inside the measurement window.
var speedTestHTTPClient = newSpeedTestClient(16)

// newSpeedTestClient builds the client with a connection pool sized for the
// parallel streams.
func newSpeedTestClient(streams int) *http.Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.MaxIdleConns = streams * 2
	tr.MaxIdleConnsPerHost = streams * 2
	return &http.Client{Timeout: 30 * time.Second, Transport: tr}
}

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
	client := speedTestHTTPClient
	best, err := measureSpeedTestPing(ctx, client, ping)
	if err != nil {
		return SpeedTestResult{}, fmt.Errorf("ping: %w", err)
	}
	if onPhase != nil {
		onPhase("download")
	}
	downMbps, err := measureSpeedTestDown(ctx, client, down)
	if err != nil {
		return SpeedTestResult{}, fmt.Errorf("download: %w", err)
	}
	if onPhase != nil {
		onPhase("upload")
	}
	upMbps, err := measureSpeedTestUp(ctx, client, up)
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

func measureSpeedTestPing(ctx context.Context, client *http.Client, url string) (time.Duration, error) {
	var best time.Duration
	for i := 0; i < speedTestBounds.pings; i++ {
		start := time.Now()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return 0, err
		}
		resp, err := client.Do(req)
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

// speedTestSender moves the bytes of one request and reports them through the
// shared counter as they flow. Counting completions instead (the old runner)
// measured the link in 4 MiB steps: a slow start made one chunk span the whole
// window and the upload read 20 Mbps on a line doing 500.
type speedTestSender func(ctx context.Context, moved *atomic.Int64) error

func measureSpeedTestDown(ctx context.Context, client *http.Client, url string) (float64, error) {
	b := speedTestBounds
	u := url
	if !strings.Contains(u, "bytes=") {
		u = u + "?bytes=" + strconv.FormatInt(b.downChunk, 10)
	}
	fetch := func(ctx context.Context, moved *atomic.Int64) error {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return err
		}
		resp, err := client.Do(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		n, cerr := io.Copy(counterWriter{moved: moved}, resp.Body)
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("HTTP %d", resp.StatusCode)
		}
		if cerr != nil {
			return cerr
		}
		if n == 0 {
			return errors.New("the download endpoint returned 0 bytes")
		}
		return nil
	}
	return measureSpeedTestParallel(ctx, b.downStreams, b.maxDown, b.ramp, b.downWindow, fetch)
}

func measureSpeedTestUp(ctx context.Context, client *http.Client, url string) (float64, error) {
	b := speedTestBounds
	send := func(ctx context.Context, moved *atomic.Int64) error {
		body := io.LimitReader(counterReader{moved: moved}, b.upChunk)
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, body)
		if err != nil {
			return err
		}
		req.ContentLength = b.upChunk
		req.Header.Set("Content-Type", "application/octet-stream")
		resp, err := client.Do(req)
		if err != nil {
			return err
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("HTTP %d", resp.StatusCode)
		}
		return nil
	}
	return measureSpeedTestParallel(ctx, b.upStreams, b.maxUp, b.ramp, b.upWindow, send)
}

// counterWriter/counterReader feed the shared byte counter as data flows, so
// the measurement samples bytes moved, not requests finished.
type counterWriter struct{ moved *atomic.Int64 }

func (c counterWriter) Write(p []byte) (int, error) {
	c.moved.Add(int64(len(p)))
	return len(p), nil
}

type counterReader struct{ moved *atomic.Int64 }

func (c counterReader) Read(p []byte) (int, error) {
	c.moved.Add(int64(len(p)))
	return len(p), nil
}

// measureSpeedTestParallel runs `streams` workers until the window closes or
// the byte budget is spent. The rate is the bytes that crossed the wire between
// the end of the ramp and the end of the window: warm-up (TLS, TCP slow start)
// is spent but never dilutes the number, and a single broken request neither
// aborts the run nor zeroes the average, because the other streams keep feeding
// the counter.
func measureSpeedTestParallel(parent context.Context, streams int, maxBytes int64, ramp, window time.Duration, send speedTestSender) (float64, error) {
	if streams <= 0 {
		streams = 1
	}
	ctx, cancel := context.WithCancel(parent)
	defer cancel()

	var moved, failCount atomic.Int64
	var capHit atomic.Bool
	var wg sync.WaitGroup
	for i := 0; i < streams; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				if capHit.Load() || ctx.Err() != nil {
					return
				}
				if err := send(ctx, &moved); err != nil {
					if ctx.Err() != nil {
						return
					}
					// A broken request is not a broken line, but a run where
					// nothing ever worked is a failed test, not a slow one.
					if failCount.Add(1) >= int64(streams*3) && moved.Load() == 0 {
						return
					}
					continue
				}
				if moved.Load() >= maxBytes && capHit.CompareAndSwap(false, true) {
					return
				}
			}
		}()
	}

	start := time.Now()
	measureFrom := start.Add(ramp)
	windowEnd := measureFrom.Add(window)
	for time.Now().Before(measureFrom) && !capHit.Load() {
		time.Sleep(10 * time.Millisecond)
	}
	baseline := moved.Load()
	if capHit.Load() {
		return 0, errors.New("the line outran the byte budget before the ramp ended")
	}
	stopped := windowEnd
	for time.Now().Before(windowEnd) && !capHit.Load() {
		time.Sleep(10 * time.Millisecond)
	}
	if capHit.Load() {
		stopped = time.Now()
	}
	end := moved.Load()
	cancel()
	wg.Wait()

	if moved.Load() == 0 {
		return 0, fmt.Errorf("%d requests failed and none got through", failCount.Load())
	}
	elapsed := stopped.Sub(measureFrom)
	if elapsed < window/2 && !capHit.Load() {
		return 0, fmt.Errorf("the measurement lasted only %s", elapsed.Round(time.Millisecond))
	}
	if bytes := end - baseline; bytes > 0 {
		return speedTestMbps(bytes, elapsed), nil
	}
	return 0, errors.New("the measurement moved no bytes")
}

func speedTestMbps(n int64, d time.Duration) float64 {
	if d <= 0 {
		return 0
	}
	return float64(n) * 8 / d.Seconds() / 1e6
}

// speedTestDataUsageMB is the worst case of one run: both byte budgets, one
// in-flight chunk per stream (the budget is checked when a request ends, so it
// can overshoot by that much) and an allowance for TCP/TLS headers. Measured on
// rt1, a 903/875 run moved 654 MiB down and 340 MiB up, so the card says about
// a gigabyte, not a guess.
func speedTestDataUsageMB() int {
	payload := speedTestBounds.maxDown + speedTestBounds.maxUp +
		int64(speedTestBounds.downStreams)*speedTestBounds.downChunk +
		int64(speedTestBounds.upStreams)*speedTestBounds.upChunk
	return int(float64(payload/(1<<20)) * 1.03)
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
		DataUsageMB: speedTestDataUsageMB(),
	}

	speedTest.Lock()
	running, phase, started := speedTest.running, speedTest.phase, speedTest.started
	rec := *speedTestRecordPtrLocked()
	speedTest.Unlock()

	out.Running = running
	out.LastError = rec.LastError
	out.LastErrorAt = rec.LastErrorAt
	out.History = rec.History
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

// speedTestRetryDelay is how long to wait before the single retry of a ping
// failure. A variable so tests do not wait.
var speedTestRetryDelay = 10 * time.Second

// isTransientPingFailure says whether an error came from the ping phase, the
// only one cheap enough to repeat without moving bulk traffic.
func isTransientPingFailure(err error) bool {
	return err != nil && strings.HasPrefix(err.Error(), "ping: ")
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
	run := func() (SpeedTestResult, error) {
		return speedTestRunner(ctx, cfg.Provider, func(phase string) {
			speedTest.Lock()
			speedTest.phase = phase
			speedTest.Unlock()
		})
	}
	res, err := run()
	// A failure in the ping phase is five tiny requests: cheap enough to try
	// once more before recording a failure that would hide a healthy line.
	// A download/upload failure already moved real traffic, so it is not
	// retried blindly.
	if err != nil && isTransientPingFailure(err) {
		log.Printf("netgrip: speed test (%s) ping failed, retrying once: %v", origin, err)
		select {
		case <-time.After(speedTestRetryDelay):
		case <-ctx.Done():
		}
		res, err = run()
	}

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
	pushSpeedTestHistory(rec, res)
	rec.LastError = ""
	rec.LastErrorAt = 0
	saveSpeedTestRecordLocked()
	log.Printf("netgrip: speed test (%s): %.1f down / %.1f up Mbps", origin, res.DownMbps, res.UpMbps)
}
