package modules

import (
	"os"
	"testing"
)

func TestExternalURLUsesPanelSchemeAndPort(t *testing.T) {
	cases := []struct {
		host  string
		port  int
		https bool
		want  string
	}{
		{"mandor.cloudless.club", 443, true, "https://mandor.cloudless.club"},
		{"mandor.cloudless.club", 8090, true, "https://mandor.cloudless.club:8090"},
		{"mandor.cloudless.club", 8090, false, "http://mandor.cloudless.club:8090"},
		{"mandor.cloudless.club", 80, false, "http://mandor.cloudless.club"},
		{"http://mandor.cloudless.club/", 443, true, "https://mandor.cloudless.club"},
		{"mandor.cloudless.club:8090", 443, true, "https://mandor.cloudless.club"},
		{"", 443, true, ""},
	}
	for _, c := range cases {
		if got := externalURL(c.host, c.port, c.https); got != c.want {
			t.Fatalf("externalURL(%q, %d, %v) = %q, want %q", c.host, c.port, c.https, got, c.want)
		}
	}
}

func TestPickExternalHostPrefersWireGuard(t *testing.T) {
	entries := []DDNSEntry{
		{Enabled: false, Domain: "off.example.com"},
		{Enabled: true, Domain: "first.example.com"},
		{Enabled: true, Domain: "second.example.com"},
	}
	if host, source := pickExternalHost("vpn.example.com", entries); host != "vpn.example.com" || source != "wireguard" {
		t.Fatalf("got %q/%q, want the WireGuard endpoint first", host, source)
	}
	if host, source := pickExternalHost("", entries); host != "first.example.com" || source != "ddns" {
		t.Fatalf("got %q/%q, want the first enabled DDNS domain", host, source)
	}
	if host, source := pickExternalHost("", nil); host != "" || source != "" {
		t.Fatalf("got %q/%q, want no external host", host, source)
	}
}

func TestExternalCandidatesDeduplicate(t *testing.T) {
	dir := t.TempDir()
	oldFile := wgEndpointFile
	wgEndpointFile = dir + "/wg_endpoint"
	defer func() { wgEndpointFile = oldFile }()
	if err := os.WriteFile(wgEndpointFile, []byte("vpn.example.com\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := ProbeExternalAccess(443, true)
	if len(got.Candidates) == 0 {
		t.Fatal("no candidates")
	}
	if got.Candidates[0].Source != "wireguard" || got.Candidates[0].URL != "https://vpn.example.com" {
		t.Fatalf("first candidate = %+v", got.Candidates[0])
	}
	for i := 1; i < len(got.Candidates); i++ {
		if got.Candidates[i].Host == got.Candidates[i-1].Host {
			t.Fatalf("duplicate candidate %q", got.Candidates[i].Host)
		}
	}
}
