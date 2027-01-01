package modules

import (
	"strings"
	"testing"
)

// The profile NetGrip hands to the official clients (#659): every mandatory
// line present, a fixed ListenPort and the DNS pointing at the tunnel.
func TestBuildWGClientConfigHasEveryLine(t *testing.T) {
	got := buildWGClientConfig(wgClientConfig{
		PrivateKey:   "WLnqI2qYqezEEj4yg7K2ovuBhef651W4CNgKER41AkY=",
		Address:      "10.66.0.2/32",
		DNS:          "10.66.0.1",
		ServerKey:    "2aj3afnzd5mmgemKifwfiBE+b4V07C0rEHq2aKXWDEg=",
		PresharedKey: "rvMZHh+Y/l+q+rnQcNEC7lqzoyn1Q1TjsbrcnNMRHKo=",
		Endpoint:     "hub.example.com",
		Port:         "51820",
	})
	want := `[Interface]
PrivateKey = WLnqI2qYqezEEj4yg7K2ovuBhef651W4CNgKER41AkY=
Address = 10.66.0.2/32
DNS = 10.66.0.1
ListenPort = 51820

[Peer]
PublicKey = 2aj3afnzd5mmgemKifwfiBE+b4V07C0rEHq2aKXWDEg=
PresharedKey = rvMZHh+Y/l+q+rnQcNEC7lqzoyn1Q1TjsbrcnNMRHKo=
AllowedIPs = 0.0.0.0/0
Endpoint = hub.example.com:51820
PersistentKeepalive = 25
`
	if got != want {
		t.Fatalf("profile mismatch\n got:\n%s\nwant:\n%s", got, want)
	}
	if !strings.HasSuffix(got, "\n") {
		t.Fatal("profile must end with a newline: qrencode and the apps rely on it")
	}
}

// The routing mode is what the client sends through the tunnel, so it is the
// AllowedIPs of the profile and not the allowed_ips of the server peer
// (#1318). An empty value keeps the historical full tunnel.
func TestBuildWGClientConfigAllowedIPs(t *testing.T) {
	cases := []struct {
		name  string
		value string
		want  string
	}{
		{"full tunnel", "0.0.0.0/0, ::/0", "AllowedIPs = 0.0.0.0/0, ::/0"},
		{"lan only", "192.168.1.0/24", "AllowedIPs = 192.168.1.0/24"},
		{"split", "10.0.0.0/8, 192.168.5.0/24", "AllowedIPs = 10.0.0.0/8, 192.168.5.0/24"},
		{"no stored mode", "", "AllowedIPs = 0.0.0.0/0"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := buildWGClientConfig(wgClientConfig{
				PrivateKey: "priv",
				Address:    "10.66.0.2/32",
				ServerKey:  "pub",
				AllowedIPs: c.value,
			})
			if !strings.Contains(got, c.want+"\n") {
				t.Fatalf("missing %q in:\n%s", c.want, got)
			}
		})
	}
}

// A missing preshared key, DNS or endpoint drops only that line.
func TestBuildWGClientConfigOmitsEmptyOptions(t *testing.T) {
	got := buildWGClientConfig(wgClientConfig{
		PrivateKey: "priv",
		Address:    "10.66.0.3/32",
		ServerKey:  "pub",
		Port:       "",
	})
	for _, unwanted := range []string{"PresharedKey", "DNS", "Endpoint"} {
		if strings.Contains(got, unwanted) {
			t.Fatalf("%s must be left out when empty:\n%s", unwanted, got)
		}
	}
	if !strings.Contains(got, "ListenPort = 51820") {
		t.Fatalf("ListenPort is mandatory for a fixed client port:\n%s", got)
	}
}

// The endpoint port falls back to the default when UCI has none.
func TestBuildWGClientConfigDefaultPort(t *testing.T) {
	got := buildWGClientConfig(wgClientConfig{
		PrivateKey: "priv",
		Address:    "10.66.0.4/32",
		ServerKey:  "pub",
		Endpoint:   "203.0.113.4",
	})
	if !strings.Contains(got, "Endpoint = 203.0.113.4:51820\n") {
		t.Fatalf("missing default port:\n%s", got)
	}
}

// The DNS line uses the server's tunnel address, not the client's.
func TestWGClientDNS(t *testing.T) {
	probe := &WGProbe{Address: "10.66.0.1/24"}
	if got := wgClientDNS(probe); got != "10.66.0.1" {
		t.Fatalf("dns = %q, want the tunnel address", got)
	}
	if got := wgClientDNS(&WGProbe{}); got != "" {
		t.Fatalf("no address must mean no DNS line, got %q", got)
	}
}
