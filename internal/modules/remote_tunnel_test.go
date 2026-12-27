package modules

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCheckRemoteTunnel(t *testing.T) {
	good := RemoteTunnelConfig{Server: " VPS.example.com ", Port: 7000, Token: "s3cret", URL: "Router.example.com/"}
	cfg, err := checkRemoteTunnel(good)
	if err != nil || cfg.Server != "vps.example.com" || cfg.URL != "https://router.example.com" {
		t.Fatalf("cfg = %+v, err = %v", cfg, err)
	}
	for name, change := range map[string]func(*RemoteTunnelConfig){
		"server":   func(c *RemoteTunnelConfig) { c.Server = "a b" },
		"port":     func(c *RemoteTunnelConfig) { c.Port = 0 },
		"no token": func(c *RemoteTunnelConfig) { c.Token = "" },
		"template": func(c *RemoteTunnelConfig) { c.Token = "{{ .Envs.PATH }}" },
		"http":     func(c *RemoteTunnelConfig) { c.URL = "http://router.example.com" },
		"path":     func(c *RemoteTunnelConfig) { c.URL = "https://router.example.com/x" },
		"ip":       func(c *RemoteTunnelConfig) { c.URL = "https://203.0.113.9" },
		"url port": func(c *RemoteTunnelConfig) { c.URL = "https://router.example.com:99999" },
	} {
		bad := good
		change(&bad)
		if _, err := checkRemoteTunnel(bad); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestRemoteTunnelPublishesOnlyThePanel(t *testing.T) {
	data, err := remoteTunnelFRPC(RemoteTunnelConfig{Server: "vps.example.com", Port: 7000, Token: `a"b\`, URL: "https://router.example.com:8443"}, 40123)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Auth    struct{ Token string }
		Proxies []struct {
			Type, LocalIP string
			LocalPort     int
			CustomDomains []string
			Transport     struct{ ProxyProtocolVersion string }
		}
	}
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if got.Auth.Token != `a"b\` || len(got.Proxies) != 1 {
		t.Fatalf("got %+v", got)
	}
	if p := got.Proxies[0]; p.Type != "https" || p.LocalIP != "127.0.0.1" || p.LocalPort != 40123 || p.CustomDomains[0] != "router.example.com" || p.Transport.ProxyProtocolVersion != "v2" {
		t.Fatalf("proxy = %+v", p)
	}
}

// Lines of frpc 0.66.0.
func TestReadFRPCLine(t *testing.T) {
	for line, want := range map[string]string{
		"2026-12-25 23:23:17.767 [I] [client/service.go:331] try to connect to server...":                                   "connecting",
		"2026-12-25 23:23:17.773 [I] [client/control.go:172] [46be] [panel] start proxy success":                            "connected",
		"2026-12-25 23:23:17.773 [W] [client/control.go:168] [46be] [panel] start error: router conflict":                   "error",
		"2026-12-25 23:23:17.773 [W] [client/service.go:334] connect to server error: dial tcp 192.0.2.1:7000: i/o timeout": "error",
		"2026-12-25 23:23:17.772 [I] [client/service.go:323] [46be] login to server success, get run id [46be]":             "",
	} {
		if got, _ := readFRPCLine(line); got != want {
			t.Errorf("%q = %q, want %q", line, got, want)
		}
	}
}

func TestRemoteTunnelLifecycle(t *testing.T) {
	dir := t.TempDir()
	oldPath, oldRun, oldBin := remoteTunnelPath, remoteTunnelRunPath, remoteTunnelBin
	remoteTunnelPath, remoteTunnelRunPath, remoteTunnelBin = filepath.Join(dir, "t.json"), filepath.Join(dir, "run.json"), filepath.Join(dir, "frpc")
	if err := os.WriteFile(remoteTunnelBin, []byte("#!/bin/sh\necho '[panel] start proxy success'\nexec sleep 60\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	open := 0
	StartRemoteTunnel(func() (int, func(), error) { open++; return 40123, func() { open-- }, nil })
	t.Cleanup(func() {
		StartRemoteTunnel(nil)
		remoteTunnelPath, remoteTunnelRunPath, remoteTunnelBin = oldPath, oldRun, oldBin
	})
	if open != 0 || ProbeRemoteTunnel().State != "off" {
		t.Fatal("open without being asked for")
	}
	cfg := RemoteTunnelConfig{Enabled: true, Server: "vps.example.com", Port: 7000, Token: "s3cret", URL: "https://router.example.com"}
	if _, err := SetRemoteTunnel(cfg); err != nil {
		t.Fatal(err)
	}
	for range 100 {
		if ProbeRemoteTunnel().State == "connected" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	p := ProbeRemoteTunnel()
	if out, _ := json.Marshal(p); p.State != "connected" || open != 1 || strings.Contains(string(out), "s3cret") {
		t.Fatalf("probe = %s, doors open = %d", out, open)
	}
	if got := ProbeExternalAccess(443, true); got.URL != "https://router.example.com" || got.Source != "tunnel" {
		t.Errorf("external = %+v", got)
	}
	// Another server must not receive this one's token.
	other := cfg
	other.Server, other.Token = "other.example.com", ""
	if _, err := SetRemoteTunnel(other); err == nil {
		t.Error("the token was carried over to another server")
	}
	cfg.Enabled, cfg.Token = false, ""
	if _, err := SetRemoteTunnel(cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(remoteTunnelRunPath); open != 0 || err == nil {
		t.Errorf("still open: doors = %d, stat = %v", open, err)
	}
}

// The supervisor reports its state through the state lock while the stop waits
// for it, so applyRemoteTunnel must not hold that lock across the stop.
func TestApplyRemoteTunnelStopDoesNotHoldState(t *testing.T) {
	oldPath := remoteTunnelPath
	remoteTunnelPath = filepath.Join(t.TempDir(), "t.json")
	remoteTunnel.Lock()
	oldStop := remoteTunnel.stop
	remoteTunnel.stop = func() {
		done := make(chan struct{})
		go func() {
			setRemoteTunnelState(0, "connected", "")
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
		}
	}
	remoteTunnel.Unlock()
	t.Cleanup(func() {
		remoteTunnelPath = oldPath
		remoteTunnel.Lock()
		remoteTunnel.stop = oldStop
		remoteTunnel.Unlock()
	})
	returned := make(chan struct{})
	go func() {
		applyRemoteTunnel()
		close(returned)
	}()
	select {
	case <-returned:
	case <-time.After(time.Second):
		t.Fatal("applyRemoteTunnel waited for the stop while holding the state lock")
	}
}
