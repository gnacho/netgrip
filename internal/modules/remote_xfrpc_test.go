package modules

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestXFRPCRecent(t *testing.T) {
	for v, want := range map[string]bool{
		"version: 5.11.1004": true,
		"5.09.982-r1":        true,
		"6.0.1":              true,
		"5.06.909-r1":        false,
		"version: 3.05.661":  false,
		"":                   false,
	} {
		if got := xfrpcRecent(v); got != want {
			t.Errorf("%q = %v, want %v", v, got, want)
		}
	}
}

func TestRemoteTunnelTOML(t *testing.T) {
	data, err := remoteTunnelTOML(RemoteTunnelConfig{Server: "vps.example.com", Port: 7000, Token: `a"b\`, URL: "https://router.example.com:8443"}, 40123)
	if err != nil {
		t.Fatal(err)
	}
	got := string(data)
	for _, want := range []string{
		`serverAddr = "vps.example.com"`, "serverPort = 7000", `auth.token = "a\"b\\"`,
		`name = "netgrip-router-example-com"`, `type = "https"`, `localIP = "127.0.0.1"`,
		"localPort = 40123", `customDomains = ["router.example.com"]`, `transport.proxyProtocolVersion = "v2"`,
	} {
		if !strings.Contains(got, want+"\n") {
			t.Errorf("missing %s in\n%s", want, got)
		}
	}
	if strings.Count(got, "[[proxies]]") != 1 {
		t.Errorf("one proxy only:\n%s", got)
	}
}

// Lines of xfrpc 5.11.1004 on rt-lab.
func TestReadXFRPCLine(t *testing.T) {
	for line, want := range map[string]struct {
		reason string
		sticky bool
	}{
		"[3][Sat Dec 26 07:51:22 2026][2692](control.c:2065) Connection to server [192.168.1.81:7000] failed: Connection refused":        {"Connection refused", false},
		"[3][Sat Dec 26 07:51:20 2026][2692](control.c:2065) Connection to server [192.168.1.81:7000] failed: No such file or directory": {"the server closed the connection", false},
		"[3][Sat Dec 26 08:02:20 2026][9000](control.c:2065) Connection to server [192.168.1.81:7000] failed: Operation in progress":     {"the server does not answer", false},
		"[3][Sat Dec 26 07:53:33 2026][4459](login.c:179) login response error: token in login doesn't match token from configuration":   {"token in login doesn't match token from configuration", true},
		"[3][Sat Dec 26 07:53:33 2026][4459](control.c:871) New proxy response error: router config conflict":                            {"router config conflict", true},
		"[3][Sat Dec 26 07:51:22 2026][2692](control.c:2157) connect_event_cb disconnect event: what=0x20":                               {"", false},
	} {
		if reason, sticky := readXFRPCLine(line); reason != want.reason || sticky != want.sticky {
			t.Errorf("%q = %q %v, want %+v", line, reason, sticky, want)
		}
	}
}

func TestTCPTableHas(t *testing.T) {
	table := `  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
   0: 00000000:1F9A 00000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 1111 1 0 100 0 0 10 0
   1: 8701A8C0:9BC2 5101A8C0:1B58 01 00000000:00000000 02:000A6F2B 00000000 65534        0 2222 2 0 20 10 -1
   2: 8701A8C0:9BC4 5101A8C0:1B58 06 00000000:00000000 03:00001234 00000000 65534        0 3333 2 0 20 10 -1
`
	if !tcpTableHas(table, 7000, map[string]bool{"2222": true}) {
		t.Error("established connection not found")
	}
	if tcpTableHas(table, 7000, map[string]bool{"3333": true}) || tcpTableHas(table, 7000, map[string]bool{"9999": true}) || tcpTableHas(table, 7001, map[string]bool{"2222": true}) {
		t.Error("found what is not there")
	}
}

// TestXFRPCHelper is the fake xfrpc: it connects to the server and waits.
func TestXFRPCHelper(t *testing.T) {
	if os.Getenv("NETGRIP_FAKE_XFRPC") == "" {
		t.Skip("helper process")
	}
	args := os.Args
	for i, a := range args {
		if a == "-c" && i+1 < len(args) {
			data, _ := os.ReadFile(args[i+1])
			fmt.Fprintf(os.Stderr, "config %s\n", filepath.Ext(args[i+1]))
			if !strings.Contains(string(data), "transport.proxyProtocolVersion") {
				os.Exit(3)
			}
		}
	}
	c, err := net.Dial("tcp", os.Getenv("NETGRIP_FAKE_XFRPC"))
	if err != nil {
		os.Exit(2)
	}
	defer c.Close()
	time.Sleep(time.Minute)
}

func TestRemoteTunnelPrefersXFRPC(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			defer c.Close()
		}
	}()
	port := l.Addr().(*net.TCPAddr).Port
	t.Setenv("NETGRIP_FAKE_XFRPC", l.Addr().String())

	dir := t.TempDir()
	oldPath, oldRun, oldBin, oldLight, oldTick := remoteTunnelPath, remoteTunnelRunPath, remoteTunnelBin, remoteTunnelLight, remoteTunnelTick
	remoteTunnelPath, remoteTunnelRunPath = filepath.Join(dir, "t.json"), filepath.Join(dir, "run.json")
	remoteTunnelBin, remoteTunnelLight = filepath.Join(dir, "frpc"), filepath.Join(dir, "xfrpc")
	remoteTunnelTick = 30 * time.Millisecond
	t.Cleanup(func() {
		StartRemoteTunnel(nil)
		remoteTunnelPath, remoteTunnelRunPath, remoteTunnelBin, remoteTunnelLight, remoteTunnelTick = oldPath, oldRun, oldBin, oldLight, oldTick
	})
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	fake := fmt.Sprintf("#!/bin/sh\n[ \"$1\" = -v ] && { echo 'version: 5.11.1004'; exit 0; }\nexec %q -test.run='^TestXFRPCHelper$' -- \"$@\"\n", self)
	if err := os.WriteFile(remoteTunnelLight, []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	// An frpc that never connects: it must not be the one chosen.
	if err := os.WriteFile(remoteTunnelBin, []byte("#!/bin/sh\nexec sleep 60\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if c, ok := pickRemoteClient(); !ok || !c.light || c.runPath() != filepath.Join(dir, "run.toml") {
		t.Fatalf("picked %+v %v", c, ok)
	}
	StartRemoteTunnel(func() (int, func(), error) { return 40123, func() {}, nil })
	cfg := RemoteTunnelConfig{Enabled: true, Server: "127.0.0.1", Port: port, Token: "s3cret", URL: "https://router.example.com"}
	if _, err := SetRemoteTunnel(cfg); err != nil {
		t.Fatal(err)
	}
	for range 200 {
		if ProbeRemoteTunnel().State == "connected" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if p := ProbeRemoteTunnel(); p.State != "connected" || !p.Installed {
		t.Fatalf("probe = %+v", p)
	}
	if _, err := os.Stat(filepath.Join(dir, "run.toml")); err != nil {
		t.Errorf("no TOML: %v", err)
	}

	// An old xfrpc is left out for frpc.
	if err := os.WriteFile(remoteTunnelLight, []byte("#!/bin/sh\necho 'version: 5.06.909'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if c, ok := pickRemoteClient(); !ok || c.light {
		t.Errorf("old xfrpc picked: %+v", c)
	}
	os.Remove(remoteTunnelBin)
	if _, ok := pickRemoteClient(); ok {
		t.Error("an old xfrpc alone counts as installed")
	}
}
