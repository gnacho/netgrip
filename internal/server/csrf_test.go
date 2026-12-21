package server

import (
	"net/http/httptest"
	"testing"
)

func TestCrossSiteBrowserWrite(t *testing.T) {
	cases := []struct {
		name    string
		method  string
		host    string
		headers map[string]string
		want    bool
	}{
		{"panel fetch", "POST", "192.168.1.1:8080", map[string]string{"Sec-Fetch-Site": "same-origin", "Origin": "http://192.168.1.1:8080"}, false},
		{"luci on :80 posting", "POST", "192.168.1.1:8080", map[string]string{"Sec-Fetch-Site": "same-site", "Origin": "http://192.168.1.1"}, true},
		{"foreign site", "POST", "192.168.1.1:8080", map[string]string{"Sec-Fetch-Site": "cross-site", "Origin": "https://evil.example"}, true},
		{"old browser same origin", "POST", "192.168.1.1:8080", map[string]string{"Origin": "http://192.168.1.1:8080"}, false},
		{"old browser other port", "POST", "192.168.1.1:8080", map[string]string{"Origin": "http://192.168.1.1:3000"}, true},
		{"null origin", "POST", "192.168.1.1:8080", map[string]string{"Origin": "null"}, true},
		{"behind proxy", "POST", "127.0.0.1:8080", map[string]string{"Origin": "https://router.lan", "X-Forwarded-Host": "router.lan"}, false},
		{"curl with cookie", "POST", "192.168.1.1:8080", nil, false},
		{"bearer token", "POST", "192.168.1.1:8080", map[string]string{"Authorization": "Bearer x", "Sec-Fetch-Site": "cross-site"}, false},
		{"plain GET cross-site", "GET", "192.168.1.1:8080", map[string]string{"Sec-Fetch-Site": "cross-site"}, false},
		{"websocket hijack", "GET", "192.168.1.1:8080", map[string]string{"Upgrade": "websocket", "Origin": "http://192.168.1.1:3000"}, true},
		{"websocket from panel", "GET", "192.168.1.1:8080", map[string]string{"Upgrade": "websocket", "Sec-Fetch-Site": "same-origin"}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := httptest.NewRequest(c.method, "http://"+c.host+"/api/x", nil)
			r.Host = c.host
			for k, v := range c.headers {
				r.Header.Set(k, v)
			}
			if got := crossSiteBrowserWrite(r); got != c.want {
				t.Fatalf("crossSiteBrowserWrite = %v, want %v", got, c.want)
			}
		})
	}
}
