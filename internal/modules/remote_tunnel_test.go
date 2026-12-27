package modules

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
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

// remoteTunnelFixture points the tunnel at a fake frpc and returns the
// configuration that switches it on.
func remoteTunnelFixture(t *testing.T, frpc string) RemoteTunnelConfig {
	t.Helper()
	dir := t.TempDir()
	oldPath, oldRun, oldBin, oldLight := remoteTunnelPath, remoteTunnelRunPath, remoteTunnelBin, remoteTunnelLight
	remoteTunnelPath, remoteTunnelRunPath = filepath.Join(dir, "t.json"), filepath.Join(dir, "run.json")
	remoteTunnelBin, remoteTunnelLight = filepath.Join(dir, "frpc"), filepath.Join(dir, "xfrpc")
	t.Cleanup(func() {
		StartRemoteTunnel(nil)
		remoteTunnelPath, remoteTunnelRunPath, remoteTunnelBin, remoteTunnelLight = oldPath, oldRun, oldBin, oldLight
	})
	if err := os.WriteFile(remoteTunnelBin, []byte("#!/bin/sh\n"+frpc+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return RemoteTunnelConfig{Enabled: true, Server: "vps.example.com", Port: 7000, Token: "s3cret", URL: "https://router.example.com"}
}

// eventually polls for a condition.
func eventually(limit time.Duration, ok func() bool) bool {
	for end := time.Now().Add(limit); !ok(); time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			return false
		}
	}
	return true
}

// returnsIn says whether f comes back in time. It runs f aside, so that one
// stuck on a lock fails the test instead of hanging it.
func returnsIn(limit time.Duration, f func()) bool {
	done := make(chan struct{})
	go func() { defer close(done); f() }()
	select {
	case <-done:
		return true
	case <-time.After(limit):
		return false
	}
}

func liveSupervisors() int {
	buf := make([]byte, 4<<20)
	return strings.Count(string(buf[:runtime.Stack(buf, true)]), "modules.superviseFRPC(")
}

// The client never stops talking, so the supervisor always has a state to
// report, and needs the state lock, while it is being stopped (#1605).
func TestRemoteTunnelStopDoesNotWaitForItsOwnLock(t *testing.T) {
	cfg := remoteTunnelFixture(t, "exec yes '[panel] start proxy success'")
	reads := 0
	StartRemoteTunnel(func() (int, func(), error) {
		return 40123, func() {
			// Halfway through the stop.
			reads++
			var state string
			if !returnsIn(time.Second, func() { state = ProbeRemoteTunnel().State }) {
				t.Error("reading the state hangs while the tunnel stops")
			} else if reads == 1 && state != "connecting" {
				t.Errorf("state while it restarts = %q, want connecting", state)
			}
		}, nil
	})
	set := func(what string) {
		t.Helper()
		start := time.Now()
		if _, err := SetRemoteTunnel(cfg); err != nil {
			t.Fatal(err)
		}
		if took := time.Since(start); took > time.Second {
			t.Errorf("%s took %v: it waited for a supervisor that was waiting for it", what, took)
		}
	}
	connected := func() bool { return ProbeRemoteTunnel().State == "connected" }
	set("switching on")
	if !eventually(10*time.Second, connected) {
		t.Fatalf("probe = %+v", ProbeRemoteTunnel())
	}
	cfg.Port = 7001
	set("restarting")
	if !eventually(10*time.Second, connected) {
		t.Fatalf("probe after the restart = %+v", ProbeRemoteTunnel())
	}
	cfg.Enabled = false
	set("switching off")
	if p := ProbeRemoteTunnel(); p.State != "off" || reads != 2 {
		t.Errorf("probe = %+v after %d stops", p, reads)
	}
}

// A second change arrives while the first one is still stopping the old
// supervisor: only the last one is left running, and nothing else.
func TestRemoteTunnelSimultaneousChanges(t *testing.T) {
	for name, c := range map[string]struct {
		first, last bool
		want        string
	}{
		"on, on":  {true, true, "connecting"},
		"on, off": {true, false, "off"},
		"off, on": {false, true, "connecting"},
	} {
		t.Run(name, func(t *testing.T) {
			cfg := remoteTunnelFixture(t, "exec sleep 60")
			first, last := cfg, cfg
			first.Enabled, first.Port = c.first, 7001
			last.Enabled, last.Port = c.last, 7002
			second := make(chan error, 1)
			stops := 0
			StartRemoteTunnel(func() (int, func(), error) {
				// A supervisor that is ending may need a moment to go.
				if !eventually(time.Second, func() bool { return liveSupervisors() == 0 }) {
					t.Error("a supervisor starts with another one alive")
				}
				return 40123, func() {
					if stops++; stops > 1 {
						return
					}
					// The second change has to wait for this stop, so it is
					// given a while to prove it does not.
					returnsIn(200*time.Millisecond, func() {
						_, err := SetRemoteTunnel(last)
						second <- err
					})
				}, nil
			})
			if _, err := SetRemoteTunnel(cfg); err != nil {
				t.Fatal(err)
			}
			if _, err := SetRemoteTunnel(first); err != nil {
				t.Fatal(err)
			}
			select {
			case err := <-second:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("the second change never came back")
			}
			want := 0
			if c.last {
				want = 1
			}
			if !eventually(time.Second, func() bool { return liveSupervisors() == want }) {
				t.Errorf("%d supervisors alive, want %d", liveSupervisors(), want)
			}
			if p := ProbeRemoteTunnel(); p.State != c.want || p.Port != 7002 {
				t.Errorf("probe = %+v, want %s on port 7002", p, c.want)
			}
			conf, err := os.ReadFile(remoteTunnelRunPath)
			if c.last != (err == nil) || c.last && !strings.Contains(string(conf), "7002") {
				t.Errorf("client configuration = %s, %v", conf, err)
			}
		})
	}
}

// A supervisor that outlives its stop has nothing to say about the next one.
func TestRemoteTunnelLateSupervisor(t *testing.T) {
	cfg := remoteTunnelFixture(t, "exec sleep 60")
	old := 0
	StartRemoteTunnel(func() (int, func(), error) {
		return 40123, func() {
			if !returnsIn(time.Second, func() { setRemoteTunnelState(old, "connected", "") }) {
				t.Error("reporting a state hangs while the tunnel stops")
			}
			if !returnsIn(time.Second, func() {
				if p := ProbeRemoteTunnel(); p.State != "connecting" {
					t.Errorf("state while it stops = %q, want connecting", p.State)
				}
			}) {
				t.Error("reading the state hangs while the tunnel stops")
			}
		}, nil
	})
	if _, err := SetRemoteTunnel(cfg); err != nil {
		t.Fatal(err)
	}
	remoteTunnel.Lock()
	old = remoteTunnel.run
	remoteTunnel.Unlock()
	cfg.Port = 7001
	if _, err := SetRemoteTunnel(cfg); err != nil {
		t.Fatal(err)
	}
	setRemoteTunnelState(old, "error", "late")
	if p := ProbeRemoteTunnel(); p.State != "connecting" || p.Error != "" {
		t.Errorf("probe = %+v, want the state of the new supervisor", p)
	}
}
