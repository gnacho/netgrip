package modules

import (
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const busyboxPing = `PING 8.8.8.8 (8.8.8.8): 56 data bytes
64 bytes from 8.8.8.8: seq=0 ttl=117 time=20.123 ms
64 bytes from 8.8.8.8: seq=1 ttl=117 time=21.456 ms
64 bytes from 8.8.8.8: seq=2 ttl=117 time=19.876 ms
64 bytes from 8.8.8.8: seq=3 ttl=117 time=20.900 ms

--- 8.8.8.8 ping statistics ---
4 packets transmitted, 4 packets received, 0% packet loss
round-trip min/avg/max = 19.876/20.588/21.456 ms
`

const iputilsPing = `PING 8.8.8.8 (8.8.8.8) 56(84) bytes of data.
64 bytes from 8.8.8.8: icmp_seq=1 ttl=117 time=20.1 ms
64 bytes from 8.8.8.8: icmp_seq=2 ttl=117 time=21.5 ms
64 bytes from 8.8.8.8: icmp_seq=3 ttl=117 time=19.9 ms
64 bytes from 8.8.8.8: icmp_seq=4 ttl=117 time=20.9 ms

--- 8.8.8.8 ping statistics ---
4 packets transmitted, 4 received, 0% packet loss, time 3004ms
rtt min/avg/max/mdev = 19.876/20.588/21.456/0.650 ms
`

func TestParsePingBusybox(t *testing.T) {
	sent, received, loss, samples := parsePing(busyboxPing)
	if sent != 4 || received != 4 {
		t.Fatalf("sent/received = %d/%d, want 4/4", sent, received)
	}
	if loss != 0 {
		t.Fatalf("loss = %v, want 0", loss)
	}
	if len(samples) != 4 {
		t.Fatalf("samples = %d, want 4", len(samples))
	}
	min, avg, max := pingStats(samples)
	if math.Abs(min-19.876) > 0.001 || math.Abs(avg-20.58875) > 0.001 || math.Abs(max-21.456) > 0.001 {
		t.Fatalf("min/avg/max = %v/%v/%v", min, avg, max)
	}
}

func TestParsePingIputils(t *testing.T) {
	sent, received, loss, samples := parsePing(iputilsPing)
	if sent != 4 || received != 4 || loss != 0 {
		t.Fatalf("sent/received/loss = %d/%d/%v", sent, received, loss)
	}
	if len(samples) != 4 {
		t.Fatalf("samples = %d, want 4", len(samples))
	}
}

func TestParsePingLoss(t *testing.T) {
	out := `PING 10.0.0.9 (10.0.0.9): 56 data bytes

--- 10.0.0.9 ping statistics ---
4 packets transmitted, 0 packets received, 100% packet loss
`
	sent, received, loss, samples := parsePing(out)
	if sent != 4 || received != 0 || loss != 100 {
		t.Fatalf("sent/received/loss = %d/%d/%v", sent, received, loss)
	}
	if len(samples) != 0 {
		t.Fatalf("samples = %d, want 0", len(samples))
	}
}

const busyboxTrace = `traceroute to 8.8.8.8 (8.8.8.8), 30 hops max, 38 byte packets
 1  192.168.1.1  0.482 ms  0.440 ms  0.431 ms
 2  10.0.0.1  1.234 ms  1.100 ms  1.300 ms
 3  8.8.8.8  20.123 ms  21.000 ms  19.900 ms
`

const iputilsTrace = `traceroute to 8.8.8.8 (8.8.8.8), 30 hops max, 60 byte packets
 1  _gateway (192.168.1.1)  0.500 ms  0.510 ms  0.480 ms
 2  * * *
 3  8.8.8.8 (8.8.8.8)  20.100 ms  20.200 ms  20.300 ms
`

func TestParseTracerouteBusybox(t *testing.T) {
	hops := parseTraceroute(busyboxTrace)
	if len(hops) != 3 {
		t.Fatalf("hops = %d, want 3", len(hops))
	}
	if hops[0].Host != "192.168.1.1" || !hops[0].Parsed || len(hops[0].Rtts) != 3 {
		t.Fatalf("hop 0 = %+v", hops[0])
	}
}

func TestParseTracerouteIputils(t *testing.T) {
	hops := parseTraceroute(iputilsTrace)
	if len(hops) != 3 {
		t.Fatalf("hops = %d, want 3", len(hops))
	}
	// iputils parenthesized IP wins over the hostname label.
	if hops[0].Host != "192.168.1.1" {
		t.Fatalf("hop 0 host = %q, want 192.168.1.1", hops[0].Host)
	}
	// Fully unanswered hop: no rtts, not parsed, host "*".
	if hops[1].Parsed || hops[1].Host != "*" || len(hops[1].Rtts) != 0 {
		t.Fatalf("hop 1 = %+v", hops[1])
	}
}

const busyboxNslookup = `Server:    127.0.0.1
Address 1: 127.0.0.1 localhost

Name:      example.com
Address 1: 93.184.216.34
`

const bindNslookup = `Server:		127.0.0.53
Address:	127.0.0.53#53

Non-authoritative answer:
Name:	example.com
Address: 93.184.216.34
Name:	example.com
Address: 2606:2800:220:1:248:1893:25c8:1946
`

func TestParseNslookupBusybox(t *testing.T) {
	answers := parseNslookup(busyboxNslookup)
	if len(answers) != 1 {
		t.Fatalf("answers = %+v, want 1", answers)
	}
	if answers[0].Value != "93.184.216.34" {
		t.Fatalf("answer value = %q", answers[0].Value)
	}
}

func TestParseNslookupBind(t *testing.T) {
	answers := parseNslookup(bindNslookup)
	if len(answers) != 2 {
		t.Fatalf("answers = %+v, want 2", answers)
	}
	// The resolver's own "Address: 127.0.0.53#53" line must not leak in.
	for _, a := range answers {
		if strings.HasPrefix(a.Value, "127.0.0.53") {
			t.Fatalf("resolver address leaked into answers: %+v", a)
		}
	}
}

const digOutput = `
; <<>> DiG 9.18 <<>> +noall +answer example.com
;; global options: +cmd
example.com.		3600	IN	A	93.184.216.34
example.com.		3600	IN	AAAA	2606:2800:220:1:248:1893:25c8:1946
`

func TestParseDig(t *testing.T) {
	answers := parseDig(digOutput)
	if len(answers) != 2 {
		t.Fatalf("answers = %+v, want 2", answers)
	}
	if answers[0].Type != "A" || answers[0].Value != "93.184.216.34" || answers[0].TTL != 3600 {
		t.Fatalf("answer 0 = %+v", answers[0])
	}
}

func TestValidHost(t *testing.T) {
	valid := []string{"example.com", "router", "localhost", "8.8.8.8", "2001:db8::1", "sub.domain.example.com"}
	for _, h := range valid {
		if !validHost(h) {
			t.Errorf("host %q should be valid", h)
		}
	}
	invalid := []string{"", "-c", "bad host", "a;b", "a`b", "a$(x)", "a|b", "a<b", "a>b", "a&b", "a'b", "a\"b", "a(b)"}
	for _, h := range invalid {
		if validHost(h) {
			t.Errorf("host %q should be invalid", h)
		}
	}
}

func TestValidPortAndCount(t *testing.T) {
	if validTCPPort(0) || validTCPPort(65536) || !validTCPPort(443) || !validTCPPort(1) || !validTCPPort(65535) {
		t.Fatal("port validation wrong")
	}
	if validCount(0) || validCount(11) || !validCount(1) || !validCount(10) || !validCount(4) {
		t.Fatal("count validation wrong")
	}
}

func TestRunDiagnosticsUnknownTest(t *testing.T) {
	_, err := RunDiagnostics("bogus", DiagnosticsParams{})
	if err == nil {
		t.Fatal("expected error for unknown test")
	}
}

func TestRunDiagnosticsInvalidHost(t *testing.T) {
	_, err := RunDiagnostics("ping", DiagnosticsParams{Host: "bad host!"})
	if err == nil {
		t.Fatal("expected error for invalid host")
	}
	_, err = RunDiagnostics("tcp", DiagnosticsParams{Host: "example.com", Port: 99999})
	if err == nil {
		t.Fatal("expected error for invalid port")
	}
}

// A provider that drops ICMP on its end of the link is the common case, and
// it used to turn a working connection red with no explanation.
func TestSelfTestChecksCarryTheirReason(t *testing.T) {
	keepUsteerFleetCacheQuiet(t)
	res := RunSelfTest()
	seen := map[string]SelfTestCheck{}
	for _, c := range res.Checks {
		if c.Detail == "" {
			t.Errorf("%s has no reason attached", c.Key)
		}
		if c.Reason == "" {
			t.Errorf("%s has no reason code", c.Key)
		}
		seen[c.Key] = c
	}
	for _, k := range []string{"internet", "wan", "dns", "ntp"} {
		if _, ok := seen[k]; !ok {
			t.Errorf("missing check %q", k)
		}
	}
	// all_ok ignores what is merely unproven, and never ignores a failure.
	want := true
	for _, c := range res.Checks {
		if !c.OK && !c.Info {
			want = false
		}
	}
	if res.AllOk != want {
		t.Errorf("all_ok=%v, want %v for %+v", res.AllOk, want, res.Checks)
	}
	// The gateway row depends on the Internet one.
	if _, ok := seen["gateway"]; ok == seen["internet"].OK {
		t.Errorf("gateway row does not follow the internet check: %+v", res.Checks)
	}
	// The legacy booleans still mirror the checks, for anything reading them.
	if seen["dns"].OK != res.DNS || seen["wan"].OK != res.Wan {
		t.Errorf("the flat fields drifted from the checks: %+v", res)
	}
}

// The gateway only shows when the Internet fails, and its silence is never a
// fault by itself: the Internet check is the one that raises the alert.
func TestGatewayCheckFor(t *testing.T) {
	const addr = "198.51.100.1"
	for _, replies := range []bool{true, false} {
		if c, ok := gatewayCheckFor(addr, replies, true); ok {
			t.Errorf("row on a working line: %+v", c)
		}
	}
	for _, tc := range []struct {
		addr    string
		replies bool
		reason  string
	}{{addr, true, "gateway_replies"}, {addr, false, "gateway_silent"}, {"", false, "gateway_none"}} {
		c, ok := gatewayCheckFor(tc.addr, tc.replies, false)
		if !ok || c.Reason != tc.reason || c.OK != tc.replies || c.Info == tc.replies || c.Params["addr"] != tc.addr {
			t.Errorf("%s: %+v", tc.reason, c)
		}
	}
}

func TestProbeInternet(t *testing.T) {
	targets := []string{"a", "b", "c"}
	addr, took, ok := probeInternet(targets, func(s string) bool { return s == "b" })
	if c := internetCheckFor(addr, took, ok, false); !c.OK || c.Params["addr"] != "b" || c.Params["ms"] == "0" {
		t.Errorf("one answer is enough: %+v", c)
	}
	addr, took, ok = probeInternet(targets, func(string) bool { return false })
	if c := internetCheckFor(addr, took, ok, false); c.OK || c.Info || c.Reason != "internet_fail" {
		t.Errorf("no answer is a fault: %+v", c)
	}
}

// A login page answers every connection, so the content decides.
func TestBehindPortal(t *testing.T) {
	reply := func(status int, body string) *httptest.Server {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			if status == http.StatusFound {
				w.Header().Set("Location", "http://login.example/")
			}
			w.WriteHeader(status)
			_, _ = io.WriteString(w, body)
		}))
		t.Cleanup(srv.Close)
		return srv
	}
	gone := reply(http.StatusOK, "")
	gone.Close()
	good, redirect := reply(http.StatusOK, "success\n"), reply(http.StatusFound, "")
	page, broken := reply(http.StatusOK, "<html>Welcome"), reply(http.StatusBadGateway, "")
	for _, tc := range []struct {
		name    string
		servers []*httptest.Server
		want    bool
	}{
		{"both right", []*httptest.Server{good, good}, false},
		{"redirect", []*httptest.Server{redirect, redirect}, true},
		{"page with 200", []*httptest.Server{page, gone}, true},
		{"one name filtered", []*httptest.Server{page, good}, false},
		{"server fault", []*httptest.Server{broken, gone}, false},
		{"no answer", []*httptest.Server{gone, gone}, false},
	} {
		probes := []portalProbe{}
		for _, srv := range tc.servers {
			probes = append(probes, portalProbe{srv.URL, http.StatusOK, "success"})
		}
		if got := behindPortal(probes, askPortalProbe); got != tc.want {
			t.Errorf("%s: portal = %v", tc.name, got)
		}
	}
	if c := internetCheckFor("a", time.Millisecond, true, true); c.OK || c.Info || c.Reason != "internet_portal" {
		t.Errorf("an open connection hid the login page: %+v", c)
	}
}

func TestNameProblem(t *testing.T) {
	check := func(key string, ok bool) SelfTestCheck { return SelfTestCheck{Key: key, OK: ok} }
	silent := SelfTestCheck{Key: "gateway", Info: true}
	for _, tc := range []struct {
		name    string
		checks  []SelfTestCheck
		problem string
		because string // keys explained by it
	}{
		{"all fine", []SelfTestCheck{check("wan", true), check("internet", true), check("dns", true)}, "", ""},
		{"only a warning", []SelfTestCheck{check("wan", true), {Key: "wifi_country", Info: true}}, "", ""},
		{"link down", []SelfTestCheck{check("wan", false), check("internet", false), silent, check("dns", false), check("ntp", false)}, "wan", "internet gateway dns"},
		{"same addresses", []SelfTestCheck{check("wan", true), check("address_overlap", false), check("internet", false), check("dns", false)}, "address_overlap", "internet dns"},
		{"provider down", []SelfTestCheck{check("wan", true), check("internet", false), check("gateway", true), check("dns", false)}, "internet", "dns"},
		{"only names", []SelfTestCheck{check("wan", true), check("internet", true), check("dns", false), check("ntp", false)}, "dns", ""},
	} {
		problem := nameProblem(tc.checks)
		var explained []string
		for _, c := range tc.checks {
			if c.Because == problem && problem != "" {
				explained = append(explained, c.Key)
			}
		}
		if problem != tc.problem || strings.Join(explained, " ") != tc.because {
			t.Errorf("%s: problem %q explains %v", tc.name, problem, explained)
		}
	}
}
