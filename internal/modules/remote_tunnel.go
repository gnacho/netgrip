// remote_tunnel.go - reaching the panel from the Internet through a reverse
// proxy the user runs (FRP), for the lines with no public address and the
// phones with no VPN (#1544).
//
// The panel runs the client itself, with its own configuration, instead of
// the package's service: frpc's ships a sample that publishes SSH, and either
// may already carry tunnels of the user.
//
// The client is xfrpc when there is a recent one (C, under 1 MB installed) and
// frpc otherwise (Go, about 17 MB installed and 17 MB of memory) (#1555).
package modules

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	remoteTunnelPackage      = "frpc"
	remoteTunnelLightPackage = "xfrpc"
)

// Variables so tests can point them elsewhere.
var (
	remoteTunnelPath    = "/etc/netgrip/remote-tunnel.json"
	remoteTunnelRunPath = "/var/etc/netgrip-frpc.json"
	remoteTunnelBin     = "/usr/bin/frpc"
	remoteTunnelLight   = "/usr/bin/xfrpc"
	// remoteTunnelTick is how often the state of xfrpc is read from its
	// connection to the server: release builds log nothing but errors.
	remoteTunnelTick  = 2 * time.Second
	remoteTunnelRetry = 10 * time.Second
	// remoteTunnelUID is nobody: the tunnel needs no privilege, only the
	// network.
	remoteTunnelUID = 65534
)

// RemoteTunnelConfig is what the user knows about their FRP server.
type RemoteTunnelConfig struct {
	Enabled bool `json:"enabled"`
	// Server and Port are where frps listens for routers.
	Server string `json:"server"`
	Port   int    `json:"port"`
	Token  string `json:"token,omitempty"`
	// URL is the address of this router from outside.
	URL string `json:"url"`
}

// RemoteTunnelProbe is the state for the panel. The token never leaves the
// router: the panel only learns whether there is one.
type RemoteTunnelProbe struct {
	Installed bool   `json:"installed"`
	Enabled   bool   `json:"enabled"`
	Server    string `json:"server"`
	Port      int    `json:"port"`
	TokenSet  bool   `json:"token_set"`
	URL       string `json:"url"`
	State     string `json:"state" tsenum:"off|connecting|connected|error"`
	Error     string `json:"error,omitempty"`
}

var remoteTunnel struct {
	sync.Mutex
	// door opens the panel's listener for remote requests, and returns its
	// port and how to close it.
	door  func() (int, func(), error)
	stop  func()
	run   int
	state string
	err   string
}

// remoteTunnelApply lets one change through at a time. It is always taken
// before the lock of remoteTunnel, and never by the supervisor, which a change
// waits for.
var remoteTunnelApply sync.Mutex

func loadRemoteTunnel() RemoteTunnelConfig {
	cfg := RemoteTunnelConfig{Port: 7000}
	if data, err := os.ReadFile(remoteTunnelPath); err == nil {
		if err := json.Unmarshal(data, &cfg); err != nil {
			return RemoteTunnelConfig{Port: 7000}
		}
	}
	return cfg
}

var remoteHostname = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$`)

// checkRemoteTunnel validates and normalizes what the form sends.
func checkRemoteTunnel(cfg RemoteTunnelConfig) (RemoteTunnelConfig, error) {
	cfg.Server = strings.ToLower(strings.TrimSpace(cfg.Server))
	cfg.Token = strings.TrimSpace(cfg.Token)
	raw := strings.TrimRight(strings.TrimSpace(cfg.URL), "/")
	if raw != "" && !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	switch {
	case !remoteHostname.MatchString(cfg.Server):
		return cfg, errors.New("the server must be a name or an IPv4 address")
	case cfg.Port < 1 || cfg.Port > 65535:
		return cfg, errors.New("the server port must be between 1 and 65535")
	case cfg.Token == "":
		return cfg, errors.New("the token of the FRP server is required")
	// frpc runs its configuration through a template engine.
	case strings.Contains(cfg.Token, "{{") || strings.ContainsFunc(cfg.Token, func(r rune) bool { return r < ' ' || r > '~' }):
		return cfg, errors.New("the token has characters FRP does not accept")
	case err != nil || u.Scheme != "https" || u.Path != "" || u.RawQuery != "" || u.User != nil || u.Fragment != "":
		return cfg, errors.New("the address must be like https://router.example.com")
	}
	host := strings.ToLower(u.Hostname())
	// The proxy tells routers apart by name, and an address has none.
	if !remoteHostname.MatchString(host) || strings.Trim(host, "0123456789.") == "" {
		return cfg, errors.New("the address needs a domain name of its own, not an IP address")
	}
	cfg.URL = "https://" + host
	if port := u.Port(); port != "" && port != "443" {
		if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
			return cfg, errors.New("the port of the address is not valid")
		}
		cfg.URL += ":" + port
	}
	return cfg, nil
}

// remoteTunnelFRPC is frpc's configuration: the panel's remote door and
// nothing else. The https type passes TLS through untouched, so the server in
// the middle sees no content.
func remoteTunnelFRPC(cfg RemoteTunnelConfig, port int) ([]byte, error) {
	host, err := remoteTunnelHost(cfg)
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{
		"serverAddr":    cfg.Server,
		"serverPort":    cfg.Port,
		"loginFailExit": false,
		"auth":          map[string]any{"method": "token", "token": cfg.Token},
		"log":           map[string]any{"to": "console", "level": "info", "disablePrintColor": true},
		"proxies": []any{map[string]any{
			"name":          remoteTunnelProxyName(host),
			"type":          "https",
			"localIP":       "127.0.0.1",
			"localPort":     port,
			"customDomains": []string{host},
			"transport":     map[string]any{"proxyProtocolVersion": "v2"},
		}},
	})
}

// remoteTunnelHost is the name the server routes to this router.
func remoteTunnelHost(cfg RemoteTunnelConfig) (string, error) {
	u, err := url.Parse(cfg.URL)
	if err != nil {
		return "", err
	}
	return u.Hostname(), nil
}

// remoteTunnelProxyName names the proxy. Names are shared by every router on
// the same server.
func remoteTunnelProxyName(host string) string {
	return "netgrip-" + strings.ReplaceAll(host, ".", "-")
}

// ProbeRemoteTunnel is the state for the card.
func ProbeRemoteTunnel() *RemoteTunnelProbe {
	cfg := loadRemoteTunnel()
	_, ok := pickRemoteClient()
	p := &RemoteTunnelProbe{
		Installed: ok, Enabled: cfg.Enabled, Server: cfg.Server, Port: cfg.Port,
		TokenSet: cfg.Token != "", URL: cfg.URL, State: "off",
	}
	if cfg.Enabled {
		remoteTunnel.Lock()
		p.State, p.Error = remoteTunnel.state, remoteTunnel.err
		remoteTunnel.Unlock()
		if p.State == "" {
			p.State = "connecting"
		}
	}
	return p
}

// SetRemoteTunnel stores the configuration and applies it. An empty token
// keeps the stored one, as long as it is for the same server.
func SetRemoteTunnel(cfg RemoteTunnelConfig) (*RemoteTunnelProbe, error) {
	old := loadRemoteTunnel()
	if strings.TrimSpace(cfg.Token) == "" && strings.EqualFold(strings.TrimSpace(cfg.Server), old.Server) {
		cfg.Token = old.Token
	}
	cfg, err := checkRemoteTunnel(cfg)
	if err != nil {
		return nil, err
	}
	if _, ok := pickRemoteClient(); cfg.Enabled && !ok {
		return nil, errors.New("no FRP client is installed (xfrpc 5.09 or later, or frpc)")
	}
	data, err := json.Marshal(cfg)
	if err != nil {
		return nil, err
	}
	if err := writePrivate(remoteTunnelPath, data); err != nil {
		return nil, err
	}
	applyRemoteTunnel()
	return ProbeRemoteTunnel(), nil
}

// DeleteRemoteTunnel switches it off and forgets the server and its token.
func DeleteRemoteTunnel() (*RemoteTunnelProbe, error) {
	if err := os.Remove(remoteTunnelPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	applyRemoteTunnel()
	return ProbeRemoteTunnel(), nil
}

// writePrivate replaces a file that carries a secret, never leaving half of it.
func writePrivate(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	// A name of its own: with a fixed one, two saves at once wrote to the same
	// file. CreateTemp makes it 0600.
	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // nothing to remove once renamed
	_, err = tmp.Write(data)
	if err := errors.Join(err, tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// StartRemoteTunnel gives the tunnel the panel's door and brings it up if it
// was on.
func StartRemoteTunnel(door func() (int, func(), error)) {
	remoteTunnel.Lock()
	remoteTunnel.door = door
	remoteTunnel.Unlock()
	applyRemoteTunnel()
}

// applyRemoteTunnel stops what runs and starts what is configured.
func applyRemoteTunnel() {
	remoteTunnelApply.Lock()
	defer remoteTunnelApply.Unlock()
	remoteTunnel.Lock()
	stop := remoteTunnel.stop
	remoteTunnel.stop = nil
	remoteTunnel.run++
	remoteTunnel.state, remoteTunnel.err = "", ""
	remoteTunnel.Unlock()
	if stop != nil {
		// Without the state lock: the supervisor needs it to finish.
		stop()
	}
	remoteTunnel.Lock()
	defer remoteTunnel.Unlock()
	cfg := loadRemoteTunnel()
	if !cfg.Enabled || remoteTunnel.door == nil {
		return
	}
	fail := func(err error) {
		remoteTunnel.state, remoteTunnel.err = "error", err.Error()
		log.Printf("remote access: %v", err)
	}
	client, ok := pickRemoteClient()
	if !ok {
		fail(errors.New("no FRP client is installed"))
		return
	}
	port, closeDoor, err := remoteTunnel.door()
	if err != nil {
		fail(err)
		return
	}
	conf, err := client.config(cfg, port)
	if err == nil {
		err = writePrivate(client.runPath(), conf)
	}
	if err == nil && os.Getuid() == 0 {
		err = os.Chown(client.runPath(), remoteTunnelUID, remoteTunnelUID)
	}
	if err != nil {
		closeDoor()
		fail(err)
		return
	}
	if !client.light {
		disableSampleFRPC()
	}
	quit, done := make(chan struct{}), make(chan struct{})
	go superviseFRPC(client, cfg.Port, remoteTunnel.run, quit, done)
	remoteTunnel.stop = func() {
		close(quit)
		closeDoor()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
		}
		os.Remove(client.runPath())
	}
}

// superviseFRPC keeps the client running until quit closes.
func superviseFRPC(client remoteClient, serverPort, run int, quit, done chan struct{}) {
	defer close(done)
	// Pdeathsig fires when the thread that started the child ends, not the
	// process, so the goroutine keeps its thread.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	for {
		setRemoteTunnelState(run, "connecting", "")
		cmd := exec.Command(client.bin, client.args()...)
		cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
		if os.Getuid() == 0 {
			cmd.SysProcAttr.Credential = &syscall.Credential{Uid: uint32(remoteTunnelUID), Gid: uint32(remoteTunnelUID)}
		}
		out, err := cmd.StdoutPipe()
		cmd.Stderr = cmd.Stdout
		if err == nil {
			err = cmd.Start()
		}
		if err == nil {
			ended := make(chan struct{})
			go func() {
				select {
				case <-quit:
					cmd.Process.Kill()
				case <-ended:
				}
			}()
			if client.light {
				followXFRPC(run, out, cmd.Process.Pid, serverPort)
			} else {
				followFRPC(run, out)
			}
			err = cmd.Wait()
			close(ended)
		}
		select {
		case <-quit:
			return
		default:
		}
		if err == nil {
			err = errors.New(filepath.Base(client.bin) + " stopped")
		}
		setRemoteTunnelState(run, "error", err.Error())
		log.Printf("remote access: %s: %v, starting it again", filepath.Base(client.bin), err)
		select {
		case <-quit:
			return
		case <-time.After(remoteTunnelRetry):
		}
	}
}

func followFRPC(run int, out io.Reader) {
	lines := bufio.NewScanner(out)
	for lines.Scan() {
		if state, reason := readFRPCLine(lines.Text()); state != "" {
			setRemoteTunnelState(run, state, reason)
		}
	}
	// A line too long for the scanner must not leave frpc blocked on a full
	// pipe.
	io.Copy(io.Discard, out)
}

// readFRPCLine is what a line of frpc's log says about the connection.
func readFRPCLine(line string) (state, reason string) {
	for _, mark := range []string{"connect to server error: ", "start error: "} {
		if _, after, ok := strings.Cut(line, mark); ok {
			return "error", strings.TrimSpace(after)
		}
	}
	switch {
	case strings.Contains(line, "start proxy success"):
		return "connected", ""
	case strings.Contains(line, "try to connect to server"):
		return "connecting", ""
	}
	return "", ""
}

func setRemoteTunnelState(run int, state, reason string) {
	remoteTunnel.Lock()
	defer remoteTunnel.Unlock()
	if run != remoteTunnel.run {
		return
	}
	// frpc says "try to connect" before every retry: the reason of the last
	// failure is worth more than that.
	if state == "connecting" && remoteTunnel.state == "error" {
		return
	}
	if state != remoteTunnel.state {
		log.Printf("remote access: %s %s", state, reason)
	}
	remoteTunnel.state, remoteTunnel.err = state, reason
}

// disableSampleFRPC stops the package's own service while it only has the
// sample it ships with, which tries to publish SSH. One the user edited is
// left alone.
func disableSampleFRPC() {
	if uciGet("frpc.common.server_addr") == "127.0.0.1" && uciGet("frpc.ssh.local_port") == "22" {
		if err := runProbe("/etc/init.d/frpc", "enabled"); err == nil {
			for _, action := range []string{"stop", "disable"} {
				if out, err := deadlineCombined(deadlineAction, "/etc/init.d/frpc", action); err != nil {
					log.Printf("remote access: frpc %s: %s", action, strings.TrimSpace(string(out)))
				}
			}
		}
	}
}

// StartRemoteTunnelInstall installs xfrpc when the feeds carry one recent
// enough, and frpc otherwise.
func StartRemoteTunnelInstall() (InstallProgress, error) {
	if err := PackagesBusy(); err != nil {
		return InstallProgress{}, err
	}
	if xfrpcRecent(feedVersion(remoteTunnelLightPackage)) {
		return StartInstallPackages([]string{remoteTunnelLightPackage})
	}
	if !availablePackages([]string{remoteTunnelPackage})[remoteTunnelPackage] {
		return InstallProgress{}, fmt.Errorf("%s is not available in this firmware's feeds", remoteTunnelPackage)
	}
	return StartInstallPackages([]string{remoteTunnelPackage})
}
