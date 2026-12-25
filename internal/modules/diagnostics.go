package modules

import (
	"context"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"os/exec"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gnacho/netgrip/internal/ubus"
)

// Diagnostics (issue #305): guided network tests - self-test, ping,
// traceroute, DNS lookup and TCP port test. Every external command runs via
// exec.Command with separate ARGS (never a shell) and strict input validation;
// each test is bounded by a timeout. Missing tools (traceroute/nslookup/dig on
// OpenWrt) are detected and reported honestly instead of installing packages.

type DiagnosticsTools struct {
	Ping       bool `json:"ping"`
	Traceroute bool `json:"traceroute"`
	Nslookup   bool `json:"nslookup"`
	Dig        bool `json:"dig"`
}

// SelfTestCheck is one line of the self-test, with the reason behind it.
// A red dot that does not say what was tried, or what came back, leaves the
// reader no better off than before running the test.
type SelfTestCheck struct {
	Key string `json:"key"` // wan | address_overlap | internet | gateway | dns | ntp | fleet_roaming | wifi_country
	OK  bool   `json:"ok"`
	// Info marks something that could not be proven but is not a fault.
	// The clearest case is a gateway that does not answer pings: it may be
	// down, or its provider may just block them.
	Info   bool   `json:"info,omitempty"`
	Detail string `json:"detail,omitempty"`
	// Reason is the stable code behind Detail, and Params its data. The panel
	// translates them; Detail is the English text for the CLI and the logs.
	Reason string            `json:"reason,omitempty"`
	Params map[string]string `json:"params,omitempty"`
	// Because is the key of the check that explains this failure. With the
	// link down nothing else can work, and that is one fault, not four.
	Because string `json:"because,omitempty"`
}

type SelfTestResult struct {
	Gateway bool `json:"gateway"`
	Wan     bool `json:"wan"`
	DNS     bool `json:"dns"`
	NTP     bool `json:"ntp"`
	AllOk   bool `json:"all_ok"`
	// Problem is the key of the check to look at first. Empty without faults.
	Problem string `json:"problem,omitempty"`
	// Checks carries the same results with their reasons, from cause to effect.
	Checks []SelfTestCheck  `json:"checks"`
	Tools  DiagnosticsTools `json:"tools"`
}

type PingSample struct {
	Seq    int     `json:"seq"`
	TimeMs float64 `json:"time_ms"`
	Error  bool    `json:"error"`
}

type PingResult struct {
	Host        string       `json:"host"`
	Count       int          `json:"count"`
	Sent        int          `json:"sent"`
	Received    int          `json:"received"`
	LossPct     float64      `json:"loss_pct"`
	MinMs       float64      `json:"min_ms"`
	AvgMs       float64      `json:"avg_ms"`
	MaxMs       float64      `json:"max_ms"`
	Samples     []PingSample `json:"samples"`
	MissingTool string       `json:"missing_tool,omitempty"`
}

type TraceHop struct {
	Hop    int       `json:"hop"`
	Host   string    `json:"host"`
	Rtts   []float64 `json:"rtts"`
	Raw    string    `json:"raw,omitempty"`
	Parsed bool      `json:"parsed"`
}

type TracerouteResult struct {
	Host        string     `json:"host"`
	Hops        []TraceHop `json:"hops"`
	MissingTool string     `json:"missing_tool,omitempty"`
}

type DNSAnswer struct {
	Name  string `json:"name"`
	Type  string `json:"type,omitempty"`
	Value string `json:"value"`
	TTL   int    `json:"ttl,omitempty"`
}

type DNSResult struct {
	Query       string      `json:"query"`
	Resolver    string      `json:"resolver,omitempty"`
	Answers     []DNSAnswer `json:"answers"`
	Raw         string      `json:"raw,omitempty"`
	Parsed      bool        `json:"parsed"`
	MissingTool string      `json:"missing_tool,omitempty"`
}

type TCPResult struct {
	Host  string `json:"host"`
	Port  int    `json:"port"`
	Open  bool   `json:"open"`
	Error string `json:"error,omitempty"`
}

// DiagnosticsParams is the validated request payload for RunDiagnostics.
type DiagnosticsParams struct {
	Host     string `json:"host"`
	Count    int    `json:"count"`
	Query    string `json:"query"`
	Resolver string `json:"resolver"`
	Port     int    `json:"port"`
}

const (
	diagnosticsPingTimeout        = 15 * time.Second
	diagnosticsTraceTimeout       = 30 * time.Second
	diagnosticsDNSTimeout         = 15 * time.Second
	diagnosticsTCPTimeout         = 5 * time.Second
	diagnosticsSelfTestDNSTimeout = 5 * time.Second
)

// ── Validation ─────────────────────────────────────────────────────────────

var reDiagHostname = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?(\.[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?)*$`)

// validHost accepts a hostname, IPv4 or IPv6 literal, and rejects anything
// that could be interpreted as a flag or carry shell metacharacters.
func validHost(s string) bool {
	if s == "" || len(s) > 253 {
		return false
	}
	if strings.ContainsAny(s, " \t;`\\\"'()&|<>$") {
		return false
	}
	if net.ParseIP(s) != nil {
		return true
	}
	return reDiagHostname.MatchString(s)
}

func validTCPPort(p int) bool { return p >= 1 && p <= 65535 }

func validCount(c int) bool { return c >= 1 && c <= 10 }

func toolAvailable(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

// ── Parsers (pure; unit-testable with fixtures) ────────────────────────────

var (
	rePingTime = regexp.MustCompile(`time=([0-9.]+)\s*ms`)
	rePingSent = regexp.MustCompile(`(\d+)\s+packets transmitted`)
	rePingRecv = regexp.MustCompile(`(\d+)\s+(?:packets\s+)?received`)
	rePingLoss = regexp.MustCompile(`([0-9.]+)%\s+packet loss`)
)

// parsePing extracts per-reply latencies and the summary counters from ping
// output. busybox and iputils share both the `time=X ms` reply lines and the
// "N packets transmitted, M received, L% packet loss" summary, so one parser
// covers both. min/avg/max are computed from the samples to avoid diverging
// summary-line formats.
func parsePing(out string) (sent, received int, lossPct float64, samples []PingSample) {
	for _, m := range rePingTime.FindAllStringSubmatch(out, -1) {
		v, _ := strconv.ParseFloat(m[1], 64)
		samples = append(samples, PingSample{Seq: len(samples), TimeMs: v})
	}
	if m := rePingSent.FindStringSubmatch(out); m != nil {
		sent, _ = strconv.Atoi(m[1])
	}
	if m := rePingRecv.FindStringSubmatch(out); m != nil {
		received, _ = strconv.Atoi(m[1])
	}
	if m := rePingLoss.FindStringSubmatch(out); m != nil {
		// A real ping prints 0-100. Anything else is not a percentage, so
		// leave the loss at zero instead of publishing a number the UI would
		// draw as a full bar (#1050).
		if v, err := strconv.ParseFloat(m[1], 64); err == nil && v >= 0 && v <= 100 {
			lossPct = v
		}
	}
	if received == 0 && len(samples) > 0 {
		received = len(samples)
	}
	if sent == 0 && len(samples) > 0 {
		sent = len(samples)
	}
	return
}

func pingStats(samples []PingSample) (min, avg, max float64) {
	if len(samples) == 0 {
		return 0, 0, 0
	}
	min = samples[0].TimeMs
	max = samples[0].TimeMs
	var sum float64
	for _, s := range samples {
		if s.TimeMs < min {
			min = s.TimeMs
		}
		if s.TimeMs > max {
			max = s.TimeMs
		}
		sum += s.TimeMs
	}
	avg = sum / float64(len(samples))
	return
}

var (
	reTraceLine  = regexp.MustCompile(`^\s*(\d+)\s+(.*)$`)
	reTraceMs    = regexp.MustCompile(`([0-9.]+)\s+ms`)
	reTraceParen = regexp.MustCompile(`\(([^)]+)\)`)
)

// parseTraceroute parses hop lines from both busybox (`1  192.168.1.1  rtt rtt`)
// and iputils (`1  _gateway (192.168.1.1)  rtt rtt`). Unparseable hops keep
// their raw line with Parsed=false so the UI can show them honestly.
func parseTraceroute(out string) []TraceHop {
	var hops []TraceHop
	for _, line := range strings.Split(out, "\n") {
		m := reTraceLine.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		hop, _ := strconv.Atoi(m[1])
		rest := m[2]
		var rtts []float64
		for _, r := range reTraceMs.FindAllStringSubmatch(rest, -1) {
			if v, err := strconv.ParseFloat(r[1], 64); err == nil {
				rtts = append(rtts, v)
			}
		}
		host := hopHost(rest)
		hops = append(hops, TraceHop{
			Hop:    hop,
			Host:   host,
			Rtts:   rtts,
			Raw:    strings.TrimSpace(line),
			Parsed: len(rtts) > 0,
		})
	}
	return hops
}

// hopHost prefers the parenthesized IP (iputils), then the first IP literal,
// then the first non-star token. Returns "*" for a fully unanswered hop.
func hopHost(rest string) string {
	if m := reTraceParen.FindStringSubmatch(rest); m != nil {
		return m[1]
	}
	for _, f := range strings.Fields(rest) {
		if net.ParseIP(f) != nil {
			return f
		}
	}
	for _, f := range strings.Fields(rest) {
		if f != "*" && !strings.HasSuffix(f, "ms") {
			return f
		}
	}
	return "*"
}

var (
	reNsName = regexp.MustCompile(`^Name:\s*(.+)$`)
	reNsAddr = regexp.MustCompile(`^Address(?:\s+\d+)?:\s*(\S+)`)
)

// parseNslookup extracts answer addresses from busybox or bind nslookup output.
// Only lines after a "Name:" line count as answers (the leading "Server:" /
// "Address:" pair is the resolver's own address, not an answer). busybox prints
// no TTL or record type, so those stay empty.
func parseNslookup(out string) []DNSAnswer {
	var answers []DNSAnswer
	name := ""
	for _, line := range strings.Split(out, "\n") {
		if m := reNsName.FindStringSubmatch(line); m != nil {
			name = strings.TrimSpace(m[1])
			continue
		}
		if m := reNsAddr.FindStringSubmatch(line); m != nil && name != "" {
			//  and friends are not in Go's \S, so the regex can capture a
			// token that Fields then splits away: check before indexing (#1050).
			f := strings.Fields(m[1])
			if len(f) == 0 {
				continue
			}
			answers = append(answers, DNSAnswer{Name: name, Value: f[0]})
		}
	}
	return answers
}

// parseDig parses `dig +noall +answer` lines (name ttl class type data).
func parseDig(out string) []DNSAnswer {
	var answers []DNSAnswer
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, ";") {
			continue
		}
		f := strings.Fields(line)
		if len(f) < 5 || f[2] != "IN" {
			continue
		}
		ttl, _ := strconv.Atoi(f[1])
		answers = append(answers, DNSAnswer{
			Name:  strings.TrimSuffix(f[0], "."),
			Type:  f[3],
			Value: strings.Join(f[4:], " "),
			TTL:   ttl,
		})
	}
	return answers
}

// ── Runners ────────────────────────────────────────────────────────────────

func runPing(host string, count int) (*PingResult, error) {
	ctx, cancel := context.WithTimeout(context.Background(), diagnosticsPingTimeout)
	defer cancel()
	out, _ := exec.CommandContext(ctx, "ping", "-c", strconv.Itoa(count), "-W", "1", host).CombinedOutput()
	sent, received, loss, samples := parsePing(string(out))
	if sent == 0 && received == 0 && len(samples) == 0 {
		return nil, fmt.Errorf("ping: %s", strings.TrimSpace(string(out)))
	}
	min, avg, max := pingStats(samples)
	round2 := func(v float64) float64 { return math.Round(v*100) / 100 }
	return &PingResult{
		Host:     host,
		Count:    count,
		Sent:     sent,
		Received: received,
		LossPct:  loss,
		MinMs:    round2(min),
		AvgMs:    round2(avg),
		MaxMs:    round2(max),
		Samples:  samples,
	}, nil
}

func runTraceroute(host string) (*TracerouteResult, error) {
	if !toolAvailable("traceroute") {
		return &TracerouteResult{Host: host, MissingTool: "traceroute"}, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), diagnosticsTraceTimeout)
	defer cancel()
	out, _ := exec.CommandContext(ctx, "traceroute", "-n", "-q", "1", "-w", "1", host).CombinedOutput()
	hops := parseTraceroute(string(out))
	if len(hops) == 0 {
		return nil, fmt.Errorf("traceroute: no output (%s)", strings.TrimSpace(string(out)))
	}
	return &TracerouteResult{Host: host, Hops: hops}, nil
}

func runDNS(query, resolver string) (*DNSResult, error) {
	ctx, cancel := context.WithTimeout(context.Background(), diagnosticsDNSTimeout)
	defer cancel()

	var out []byte
	used := ""
	switch {
	case toolAvailable("nslookup"):
		used = "nslookup"
		args := []string{query}
		if resolver != "" {
			args = append(args, resolver)
		}
		out, _ = exec.CommandContext(ctx, "nslookup", args...).CombinedOutput()
	case toolAvailable("dig"):
		used = "dig"
		args := []string{"+noall", "+answer"}
		if resolver != "" {
			args = append(args, "@"+resolver)
		}
		args = append(args, query)
		out, _ = exec.CommandContext(ctx, "dig", args...).CombinedOutput()
	default:
		return &DNSResult{Query: query, Resolver: resolver, MissingTool: "nslookup"}, nil
	}

	var answers []DNSAnswer
	if used == "dig" {
		answers = parseDig(string(out))
	} else {
		answers = parseNslookup(string(out))
	}
	return &DNSResult{
		Query:    query,
		Resolver: resolver,
		Answers:  answers,
		Raw:      strings.TrimSpace(string(out)),
		Parsed:   len(answers) > 0,
	}, nil
}

func runTCP(host string, port int) (*TCPResult, error) {
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	conn, err := net.DialTimeout("tcp", addr, diagnosticsTCPTimeout)
	if err != nil {
		return &TCPResult{Host: host, Port: port, Open: false, Error: err.Error()}, nil
	}
	_ = conn.Close()
	return &TCPResult{Host: host, Port: port, Open: true}, nil
}

// ── Self-test ──────────────────────────────────────────────────────────────

func pingOnce(host string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, "ping", "-c", "1", "-W", "1", host).Run() == nil
}

func dnsResolves(host string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), diagnosticsSelfTestDNSTimeout)
	defer cancel()
	_, err := net.DefaultResolver.LookupHost(ctx, host)
	return err == nil
}

// ntpRunning approximates "NTP synced" by checking whether a time-sync daemon
// is running. This is a running check, not a proof the clock is synced.
func ntpRunning() bool {
	for _, svc := range []string{"sysntpd", "ntpd", "chrony", "chronyd"} {
		if _, err := deadlineCombined(deadlineProbe, "/etc/init.d/"+svc, "running"); err == nil {
			return true
		}
	}
	return false
}

// driftLabel is the English name of a drift key, used in the selftest detail.
// The panel translates the key itself; this is the one-line reason a person
// reads in the bell.
func driftLabel(key string) string {
	switch key {
	case "aggressiveness":
		return "aggressiveness"
	case "band_steering_min_snr":
		return "5 GHz signal"
	case "roam_scan_snr":
		return "roaming threshold"
	case "signal_diff_threshold":
		return "difference to move"
	case "ssid_list":
		return "networks"
	default:
		return key
	}
}

// fleetRoamingCheck turns the cached fleet preflight into one selftest row.
// The row is not emitted when there is no second node: with nothing to steer
// between there is nothing to check, and an empty "roaming" line would only
// teach people to ignore the list.
//
// A node that is down or has usteer stopped is an error. A node that simply
// differs in its numbers is info: roaming may still work, it is just not the
// same setup, so it warns without turning the bell red.
func fleetRoamingCheck() (SelfTestCheck, bool) {
	report := UsteerFleetPreflightCached()
	if report == nil {
		return SelfTestCheck{}, false
	}
	others := 0
	drifts := []string{}
	driftNodes := []string{}
	for _, n := range report.Nodes {
		if n.Local || isSwitchNode(n) {
			continue
		}
		others++
		name := n.Name
		if name == "" {
			name = n.Address
		}
		if len(n.Drift) > 0 {
			driftNodes = append(driftNodes, name)
			labels := make([]string, 0, len(n.Drift))
			for _, k := range n.Drift {
				labels = append(labels, driftLabel(k))
			}
			drifts = append(drifts, name+" differs in "+strings.Join(labels, ", "))
		}
	}
	if others == 0 {
		return SelfTestCheck{}, false
	}

	problems := []string{}
	for _, is := range report.Issues {
		if is.Severity == "error" {
			problems = append(problems, is.Detail)
		}
	}
	switch {
	case len(problems) > 0:
		detail := strings.Join(problems, "; ")
		return SelfTestCheck{Key: "fleet_roaming", OK: false, Detail: detail,
			Reason: "fleet_error", Params: map[string]string{"detail": detail}}, true
	case len(drifts) > 0:
		return SelfTestCheck{Key: "fleet_roaming", OK: false, Info: true, Detail: strings.Join(drifts, "; "),
			Reason: "fleet_drift", Params: map[string]string{"nodes": strings.Join(driftNodes, ", ")}}, true
	}
	return SelfTestCheck{Key: "fleet_roaming", OK: true, Detail: "every node matches this router", Reason: "fleet_ok"}, true
}

// wifiCountryRadio is the radio data the Wi-Fi country check needs.
type wifiCountryRadio struct {
	Radio   string
	Band    string
	Channel string
	Country string
}

// wifiCountryRadios reads the wifi-device sections from UCI, sorted by name.
func wifiCountryRadios() []wifiCountryRadio {
	show, err := uciExec("show", "wireless")
	if err != nil {
		return nil
	}
	secs := parseUCIShow(string(show), "wireless")
	inUse := map[string]bool{}
	for _, s := range secs {
		if s.Type != "wifi-iface" || s.Option("disabled") == "1" {
			continue
		}
		if dev := s.Option("device"); dev != "" {
			inUse[dev] = true
		}
	}
	out := []wifiCountryRadio{}
	for name, s := range secs {
		if s.Type != "wifi-device" || s.Option("disabled") == "1" || !inUse[name] {
			continue
		}
		out = append(out, wifiCountryRadio{
			Radio:   name,
			Band:    s.Option("band"),
			Channel: s.Option("channel"),
			Country: strings.TrimSpace(s.Option("country")),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Radio < out[j].Radio })
	return out
}

// wifiCountryRestrictedChannel reports whether a 5 GHz channel is one the
// world regulatory domain refuses (above 48: 52-177), so the radio cannot
// start until a country is set.
func wifiCountryRestrictedChannel(band, channel string) (int, bool) {
	if band != "5g" {
		return 0, false
	}
	ch, err := strconv.Atoi(channel)
	if err != nil || ch <= 48 {
		return 0, false
	}
	return ch, true
}

// wifiCountryCheckFor turns the radios into one selftest row. A missing
// country on a 5 GHz radio whose channel will not start without it is a
// failure; a missing country anywhere else is a warning (info). No radios
// means no row.
func wifiCountryCheckFor(radios []wifiCountryRadio) (SelfTestCheck, bool) {
	if len(radios) == 0 {
		return SelfTestCheck{}, false
	}
	var critical, blocked, missing, set []string
	for _, r := range radios {
		if r.Country == "" {
			if ch, restricted := wifiCountryRestrictedChannel(r.Band, r.Channel); restricted {
				critical = append(critical, fmt.Sprintf("%s uses 5 GHz channel %d with no country set: the radio cannot start", r.Radio, ch))
				blocked = append(blocked, fmt.Sprintf("%s (%d)", r.Radio, ch))
			} else {
				missing = append(missing, r.Radio)
			}
			continue
		}
		set = append(set, r.Radio+"="+r.Country)
	}
	switch {
	case len(critical) > 0:
		return SelfTestCheck{Key: "wifi_country", OK: false, Detail: strings.Join(critical, "; "),
			Reason: "country_blocked", Params: map[string]string{"radios": strings.Join(blocked, ", ")}}, true
	case len(missing) > 0:
		return SelfTestCheck{Key: "wifi_country", OK: false, Info: true, Detail: "no Wi-Fi country set on " + strings.Join(missing, ", ") + ": 5 GHz channels above 48 will not start",
			Reason: "country_missing", Params: map[string]string{"radios": strings.Join(missing, ", ")}}, true
	}
	return SelfTestCheck{Key: "wifi_country", OK: true, Detail: "country set: " + strings.Join(set, ", "),
		Reason: "country_set", Params: map[string]string{"radios": strings.Join(set, ", ")}}, true
}

// internetTargets are public servers reached by address, so a cached name
// cannot pass for a working connection. One answer is enough: some networks
// block one of them.
var internetTargets = []string{"1.1.1.1", "9.9.9.9", "8.8.8.8", "2606:4700:4700::1111"}

// probeInternet tries every target at once and returns the first that answers.
func probeInternet(targets []string, answers func(string) bool) (string, time.Duration, bool) {
	start := time.Now()
	found := make(chan string, len(targets))
	for _, target := range targets {
		go func() {
			if answers(target) {
				found <- target
			} else {
				found <- ""
			}
		}()
	}
	for range targets {
		if addr := <-found; addr != "" {
			return addr, time.Since(start), true
		}
	}
	return "", 0, false
}

// targetAnswers opens a TCP connection, and pings if that fails.
func targetAnswers(addr string) bool {
	conn, err := net.DialTimeout("tcp", net.JoinHostPort(addr, "443"), 3*time.Second)
	if err != nil {
		return pingOnce(addr)
	}
	_ = conn.Close()
	return true
}

// portalProbes are plain HTTP addresses with a known answer. A login page (a
// hotel, an airport) accepts connections to any address, so opening one proves
// nothing there: only the content does.
var portalProbes = []portalProbe{
	{"http://cp.cloudflare.com/generate_204", http.StatusNoContent, ""},
	{"http://detectportal.firefox.com/success.txt", http.StatusOK, "success"},
}

type portalProbe struct {
	url    string
	status int
	body   string
}

type portalAnswer int

const (
	portalUnknown  portalAnswer = iota // no answer: it proves nothing
	portalExpected                     // the real server answered
	portalOther                        // somebody else answered in its place
)

// portalClient does not follow redirects, since the redirect is the evidence,
// and ignores any proxy in the environment.
var portalClient = &http.Client{
	Timeout:       5 * time.Second,
	Transport:     &http.Transport{DisableKeepAlives: true},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func askPortalProbe(p portalProbe) portalAnswer {
	resp, err := portalClient.Get(p.url)
	if err != nil {
		return portalUnknown
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 512))
	if err != nil {
		return portalUnknown
	}
	if resp.StatusCode == p.status && strings.TrimSpace(string(body)) == p.body {
		return portalExpected
	}
	// A fault of the server itself is not a login page.
	if resp.StatusCode >= 500 && resp.StatusCode != http.StatusNetworkAuthenticationRequired {
		return portalUnknown
	}
	return portalOther
}

// behindPortal is true when somebody else answers for the known servers. One
// right answer rules it out: a DNS filter may block one of the names.
func behindPortal(probes []portalProbe, ask func(portalProbe) portalAnswer) bool {
	answers := make(chan portalAnswer, len(probes))
	for _, p := range probes {
		go func() { answers <- ask(p) }()
	}
	other := false
	for range probes {
		switch <-answers {
		case portalExpected:
			return false
		case portalOther:
			other = true
		}
	}
	return other
}

func internetCheckFor(addr string, took time.Duration, ok, portal bool) SelfTestCheck {
	if portal {
		return SelfTestCheck{Key: "internet", Reason: "internet_portal", Detail: "this network asks for a login first"}
	}
	if !ok {
		return SelfTestCheck{Key: "internet", Reason: "internet_fail", Detail: "no public server answers"}
	}
	ms := strconv.FormatInt(max(took.Milliseconds(), 1), 10)
	return SelfTestCheck{Key: "internet", OK: true, Reason: "internet_ok",
		Detail: addr + " answers in " + ms + " ms", Params: map[string]string{"addr": addr, "ms": ms}}
}

// gatewayCheckFor helps to locate an outage, so there is no row while the
// Internet works: many providers drop pings aimed at their end of the link,
// and a silent gateway on a working line says nothing. For the same reason
// silence is never reported as a fault of its own.
func gatewayCheckFor(addr string, replies, internet bool) (SelfTestCheck, bool) {
	if internet {
		return SelfTestCheck{}, false
	}
	c := SelfTestCheck{Key: "gateway", OK: replies, Info: !replies}
	if addr == "" {
		c.OK, c.Info = false, true
		c.Reason, c.Detail = "gateway_none", "there is no gateway"
		return c, true
	}
	c.Params = map[string]string{"addr": addr}
	if replies {
		c.Reason, c.Detail = "gateway_replies", addr+" replies: the fault is further away"
	} else {
		c.Reason, c.Detail = "gateway_silent", addr+" does not answer pings (some providers block them)"
	}
	return c, true
}

// RunSelfTest reports Internet access, WAN up, DNS resolution and NTP in
// one green/red summary, plus tool availability. On AP mode the WAN/gateway
// checks report their honest state (no WAN interface).
func RunSelfTest() *SelfTestResult {
	res := &SelfTestResult{
		Tools: DiagnosticsTools{
			Ping:       toolAvailable("ping"),
			Traceroute: toolAvailable("traceroute"),
			Nslookup:   toolAvailable("nslookup"),
			Dig:        toolAvailable("dig"),
		},
	}
	wanDetail, wanReason, gwAddr := "no interface leads to the Internet", "wan_none", ""
	if wan, err := ubus.GetWanStatus(); err == nil {
		res.Wan = wan.Present && wan.Up
		switch {
		case !wan.Present:
		case wan.Up:
			wanDetail, wanReason = "link up", "wan_up"
		default:
			wanDetail, wanReason = "the Internet link is down: check the cable and the box of the provider", "wan_down"
		}
		gwAddr = wan.Gateway
		if gwAddr != "" {
			res.Gateway = pingOnce(gwAddr)
		}
	}
	res.DNS = dnsResolves("openwrt.org")
	res.NTP = ntpRunning()

	dnsDetail, dnsReason := "openwrt.org resolved", "dns_ok"
	if !res.DNS {
		dnsDetail, dnsReason = "could not resolve openwrt.org", "dns_fail"
	}
	ntpDetail, ntpReason := "a time daemon is running", "ntp_ok"
	if !res.NTP {
		ntpDetail, ntpReason = "no time daemon is running", "ntp_fail"
	}

	portal := make(chan bool, 1)
	go func() { portal <- behindPortal(portalProbes, askPortalProbe) }()
	addr, took, reached := probeInternet(internetTargets, targetAnswers)
	internet := internetCheckFor(addr, took, reached, <-portal)
	res.Checks = []SelfTestCheck{{Key: "wan", OK: res.Wan, Detail: wanDetail, Reason: wanReason}}
	if network, addrs, found := ubus.UplinkOverlap(); found {
		res.Checks = append(res.Checks, overlapCheckFor(network, addrs, internet.OK))
	}
	res.Checks = append(res.Checks, internet)
	if gateway, ok := gatewayCheckFor(gwAddr, res.Gateway, internet.OK); ok {
		res.Checks = append(res.Checks, gateway)
	}
	res.Checks = append(res.Checks, []SelfTestCheck{
		{Key: "dns", OK: res.DNS, Detail: dnsDetail, Reason: dnsReason},
		{Key: "ntp", OK: res.NTP, Detail: ntpDetail, Reason: ntpReason},
	}...)
	if roaming, ok := fleetRoamingCheck(); ok {
		res.Checks = append(res.Checks, roaming)
	}
	if country, ok := wifiCountryCheckFor(wifiCountryRadios()); ok {
		res.Checks = append(res.Checks, country)
	}
	res.Problem = nameProblem(res.Checks)
	res.AllOk = res.Problem == ""
	return res
}

// overlapCheckFor only exists when there is something to say. While the
// Internet works it is a warning.
func overlapCheckFor(network, addrs string, internet bool) SelfTestCheck {
	return SelfTestCheck{Key: "address_overlap", Info: internet, Reason: "address_overlap",
		Detail: "the Internet link and the " + network + " network use the same addresses (" + addrs + "): change those of " + network,
		Params: map[string]string{"network": network, "range": addrs}}
}

// problemEffects lists, for each check that can explain others, the ones that
// fail because of it.
var problemEffects = map[string][]string{
	"wan":             {"internet", "gateway", "dns"},
	"address_overlap": {"internet", "gateway", "dns"},
	"internet":        {"gateway", "dns"},
}

// nameProblem returns the first fault of a list that goes from cause to
// effect, and marks the failures it explains.
func nameProblem(checks []SelfTestCheck) string {
	for _, cause := range checks {
		if cause.OK || cause.Info {
			continue
		}
		for i := range checks {
			if !checks[i].OK && slices.Contains(problemEffects[cause.Key], checks[i].Key) {
				checks[i].Because = cause.Key
			}
		}
		return cause.Key
	}
	return ""
}

// ── Dispatch ───────────────────────────────────────────────────────────────

// RunDiagnostics validates params and runs the requested test.
func RunDiagnostics(test string, p DiagnosticsParams) (any, error) {
	switch test {
	case "ping":
		if !validHost(p.Host) {
			return nil, fmt.Errorf("invalid host")
		}
		if p.Count == 0 {
			p.Count = 4
		}
		if !validCount(p.Count) {
			return nil, fmt.Errorf("count must be between 1 and 10")
		}
		return runPing(p.Host, p.Count)
	case "traceroute":
		if !validHost(p.Host) {
			return nil, fmt.Errorf("invalid host")
		}
		return runTraceroute(p.Host)
	case "dns":
		if !validHost(p.Query) {
			return nil, fmt.Errorf("invalid query")
		}
		if p.Resolver != "" && !validHost(p.Resolver) {
			return nil, fmt.Errorf("invalid resolver")
		}
		return runDNS(p.Query, p.Resolver)
	case "tcp":
		if !validHost(p.Host) {
			return nil, fmt.Errorf("invalid host")
		}
		if !validTCPPort(p.Port) {
			return nil, fmt.Errorf("port must be between 1 and 65535")
		}
		return runTCP(p.Host, p.Port)
	default:
		return nil, fmt.Errorf("unknown test: %s", test)
	}
}
