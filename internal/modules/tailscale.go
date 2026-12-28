package modules

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/gnacho/netgrip/internal/executor"
)

// TSProbe is the read-only Tailscale state.
type TSProbe struct {
	Installed bool     `json:"installed"`
	Running   bool     `json:"running"`
	State     string   `json:"state"` // Running | NeedsLogin | NoState | Stopped
	AuthURL   string   `json:"auth_url,omitempty"`
	IPs       []string `json:"ips"`
	// LoginServer is the control server of the user, empty for the cloud.
	LoginServer string `json:"login_server,omitempty"`
	// LANAccess: tailscale0 is in the lan firewall zone, so the tailnet
	// reaches this router and, once the route is approved, its LAN.
	LANAccess bool `json:"lan_access"`
}

const (
	tsIface  = "tailscale"
	tsDevice = "tailscale0"
)

type tsStatus struct {
	BackendState string `json:"BackendState"`
	AuthURL      string `json:"AuthURL"`
	Self         struct {
		TailscaleIPs []string `json:"TailscaleIPs"`
	} `json:"Self"`
}

func tsInstalled() bool {
	_, err := exec.LookPath("tailscale")
	return err == nil
}

func tsStatusNow() *tsStatus {
	out, err := deadlineOutput("tailscale", "status", "--json")
	if err != nil {
		return nil
	}
	var st tsStatus
	if err := json.Unmarshal(out, &st); err != nil {
		return nil
	}
	return &st
}

// ProbeTailscale reads the Tailscale state.
func ProbeTailscale() *TSProbe {
	p := &TSProbe{Installed: tsInstalled(), IPs: []string{}}
	if !p.Installed {
		return p
	}
	p.Running = executor.ServiceRunning("tailscale")
	st := tsStatusNow()
	if st == nil {
		p.State = "NoState"
		return p
	}
	p.State = st.BackendState
	prefs := readTSPrefs()
	p.LoginServer = prefs.server()
	p.LANAccess = tsInLanZone()
	p.AuthURL = st.AuthURL
	if st.Self.TailscaleIPs != nil {
		p.IPs = st.Self.TailscaleIPs
	}
	// OpenWrt's tailscale status --json shows NeedsLogin but with an empty
	// AuthURL; the login URL only appears in the output of tailscale up.
	if p.State == "NeedsLogin" && p.AuthURL == "" {
		p.AuthURL = tsLoginURL(prefs)
	}
	return p
}

// tsLoginURL asks for the authentication URL: the command prints it and then
// blocks until authenticated, hence the timeout.
func tsLoginURL(now tsPrefs) string {
	server := now.server()
	args := []string{"up", "--timeout=5s"}
	if server != "" {
		// "up" refuses to run without repeating every setting that is not the
		// default one, and the login server is one of them.
		args = tsLoginArgs(server, "5s", now)
	}
	out, _ := deadlineCombined(deadlineAction, "tailscale", args...)
	return tsAuthURL(string(out), server)
}

// tsAuthURL takes the URL from the command's output. It ends up as a link in
// the panel, so it must belong to the server in use.
func tsAuthURL(out, server string) string {
	prefix := "https://login.tailscale.com/"
	if server != "" {
		prefix = server + "/"
	}
	for _, field := range strings.Fields(out) {
		if strings.HasPrefix(field, prefix) {
			return strings.TrimRight(field, ".,")
		}
	}
	return ""
}

// tsPrefs are the settings tailscaled remembers, so the panel keeps no copy.
type tsPrefs struct {
	ControlURL      string
	CorpDNS         bool
	RouteAll        bool
	RunSSH          bool
	ShieldsUp       bool
	NoSNAT          bool
	ExitNodeID      string
	Hostname        string
	AdvertiseRoutes []string
	AdvertiseTags   []string
}

func readTSPrefs() tsPrefs {
	var p tsPrefs
	if out, err := deadlineOutput("tailscale", "debug", "prefs"); err == nil {
		_ = json.Unmarshal(out, &p)
	}
	return p
}

// server is the control server in use, empty for the Tailscale cloud.
func (p tsPrefs) server() string {
	switch server := strings.TrimRight(p.ControlURL, "/"); server {
	case "https://controlplane.tailscale.com", "https://login.tailscale.com":
		return ""
	default:
		return server
	}
}

// tsLoginArgs logs in to a control server, the Tailscale cloud when it is
// empty. "login" starts from the default settings, so logging in again to the
// same server has to repeat the ones there were: without that, a router would
// stop announcing its LAN.
func tsLoginArgs(server, timeout string, now tsPrefs) []string {
	args := []string{"login", "--timeout=" + timeout}
	if server != "" {
		args = append(args, "--login-server="+server)
	}
	if now.ControlURL == "" || now.server() != server {
		if server != "" {
			// The router keeps its own DNS with a server of the user's:
			// Tailscale would replace /etc/resolv.conf, and the names of the
			// router would depend on it.
			args = append(args, "--accept-dns=false")
		}
		return args
	}
	args = append(args, fmt.Sprintf("--accept-dns=%t", now.CorpDNS))
	for flag, on := range map[string]bool{
		"--accept-routes":            now.RouteAll,
		"--ssh":                      now.RunSSH,
		"--shields-up":               now.ShieldsUp,
		"--snat-subnet-routes=false": now.NoSNAT,
	} {
		if on {
			args = append(args, flag)
		}
	}
	for flag, value := range map[string]string{
		"--exit-node=":        now.ExitNodeID,
		"--hostname=":         now.Hostname,
		"--advertise-routes=": strings.Join(now.AdvertiseRoutes, ","),
		"--advertise-tags=":   strings.Join(now.AdvertiseTags, ","),
	} {
		if value != "" {
			args = append(args, flag+value)
		}
	}
	return args
}

// checkTSServer validates what the form sends. Empty is the Tailscale cloud.
func checkTSServer(server, key string) (string, error) {
	server = strings.TrimRight(strings.TrimSpace(server), "/")
	if server != "" {
		u, err := url.Parse(server)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
			return "", errors.New("the server must be like https://headscale.example.com")
		}
		server = "https://" + strings.ToLower(u.Host)
	}
	if len(key) > 512 || strings.ContainsFunc(key, func(r rune) bool { return r <= ' ' || r > '~' }) {
		return "", errors.New("the key has characters it cannot have")
	}
	return server, nil
}

// tsInLanZone reports whether the tailscale interface exists and belongs to
// the lan firewall zone.
func tsInLanZone() bool {
	if uciGet("network."+tsIface+".device") != tsDevice {
		return false
	}
	zone := wgLanZoneSection()
	return zone != "" && tsZoneHas(uciGet("firewall."+zone+".network"))
}

func tsZoneHas(networks string) bool {
	for _, n := range strings.Fields(networks) {
		if n == tsIface {
			return true
		}
	}
	return false
}

// tsLanOps puts tailscale0 in the lan zone, the trust WireGuard peers get.
// Without a zone fw4 rejects everything that arrives on tailscale0: the
// tailnet reached neither the router nor the advertised LAN (verified on
// OpenWrt 25.12.5 with tailscale 1.106, refused until it had a zone).
func tsLanOps(haveIface bool, lanZone, zoneNetworks string) []executor.Op {
	var ops []executor.Op
	if !haveIface {
		ops = append(ops,
			executor.Op{Kind: "uci_set", Args: []string{"network." + tsIface, "interface"}},
			executor.Op{Kind: "uci_set", Args: []string{"network." + tsIface + ".proto", "none"}},
			executor.Op{Kind: "uci_set", Args: []string{"network." + tsIface + ".device", tsDevice}},
			executor.Op{Kind: "uci_commit", Args: []string{"network"}},
		)
	}
	if lanZone != "" && !tsZoneHas(zoneNetworks) {
		ops = append(ops,
			executor.Op{Kind: "uci_add_list", Args: []string{"firewall." + lanZone + ".network", tsIface}},
			executor.Op{Kind: "uci_commit", Args: []string{"firewall"}},
		)
	}
	return ops
}

// tsOpenLan applies tsLanOps and reloads what they touched.
func tsOpenLan() error {
	zone := wgLanZoneSection()
	haveIface := uciGet("network."+tsIface+".device") == tsDevice
	ops := tsLanOps(haveIface, zone, uciGet("firewall."+zone+".network"))
	if len(ops) == 0 {
		return nil
	}
	ops = append(ops, executor.Op{Kind: "initd", Args: []string{"network", "reload"}})
	if executor.ServiceEnabled("firewall") {
		ops = append(ops, executor.Op{Kind: "initd", Args: []string{"firewall", "reload"}})
	}
	if err := executor.Apply(ops, nil); err != nil {
		return err
	}
	if !haveIface {
		// netifd flushes the addresses of tailscale0 the first time it
		// claims the device; a restart of tailscaled puts them back
		// (verified on 25.12.5: the 100.x address was gone until then).
		_ = executor.Run(executor.Op{Kind: "initd", Args: []string{"tailscale", "restart"}})
		for range 10 {
			if st := tsStatusNow(); st != nil && st.BackendState != "NoState" {
				break
			}
			time.Sleep(time.Second)
		}
	}
	return nil
}

// tsWithRoute adds cidr to the --advertise-routes of a login, next to the
// routes the router already announced.
func tsWithRoute(args []string, cidr string) []string {
	if cidr == "" {
		return args
	}
	const flag = "--advertise-routes="
	for i, a := range args {
		if routes, ok := strings.CutPrefix(a, flag); ok {
			for _, r := range strings.Split(routes, ",") {
				if r == cidr {
					return args
				}
			}
			out := append([]string(nil), args...)
			out[i] = a + "," + cidr
			return out
		}
	}
	return append(append([]string(nil), args...), flag+cidr)
}

// SetTailscaleServer joins the network of a control server. With a key it
// joins at once, without one the probe carries the URL to approve the router.
// With lan, the tailnet may reach the router and its LAN, which is announced
// as a route. If it fails, the connection there was before comes back.
func SetTailscaleServer(server, key string, lan bool) (*TSProbe, bool, error) {
	key = strings.TrimSpace(key)
	server, err := checkTSServer(server, key)
	if err != nil {
		return nil, false, err
	}
	InvalidateKey("tailscale")
	defer InvalidateKey("tailscale")
	if !tsInstalled() {
		return nil, false, errors.New("tailscale is not installed")
	}
	if err := startTailscaled(); err != nil {
		return ProbeTailscale(), true, err
	}
	before := ""
	if st := tsStatusNow(); st != nil && st.BackendState == "Running" {
		before = tsCurrentProfile()
	}
	now := readTSPrefs()
	args := tsLoginArgs(server, "5s", now)
	if key != "" {
		file, err := os.CreateTemp("", "netgrip-ts-")
		if err != nil {
			return nil, false, err
		}
		defer os.Remove(file.Name())
		_, err = file.WriteString(key)
		if cerr := file.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return nil, false, err
		}
		// In a file, because the arguments of a process are public.
		args = append(tsLoginArgs(server, "20s", now), "--auth-key=file:"+file.Name())
	}
	if lan {
		args = tsWithRoute(args, lanCIDR())
	}
	out, err := deadlineCombined(deadlineAction, "tailscale", args...)
	if err == nil || (key == "" && tsAuthURL(string(out), server) != "") {
		// The firewall zone and the LAN route are touched only after the
		// login has worked: a wrong key or server leaves no trust behind.
		if lan {
			if err := tsOpenLan(); err != nil {
				return ProbeTailscale(), false, err
			}
		}
		return ProbeTailscale(), false, nil
	}
	reason := tsLoginError(string(out))
	if before != "" {
		if out, err := deadlineCombined(deadlineAction, "tailscale", "switch", before); err != nil {
			reason += ", and the previous connection did not come back: " + strings.TrimSpace(string(out))
		}
	}
	return ProbeTailscale(), before != "", errors.New(reason)
}

// tsLoginError is the reason, without the URL and the advice around it.
func tsLoginError(out string) string {
	if strings.Contains(out, "timeout waiting") {
		return "the server did not answer in time"
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	last := strings.TrimSpace(lines[len(lines)-1])
	if last == "" {
		return "tailscale could not log in"
	}
	return strings.TrimPrefix(last, "backend error: ")
}

// tsCurrentProfile is the ID of the account in use, the one marked with an
// asterisk.
func tsCurrentProfile() string {
	out, err := deadlineOutput("tailscale", "switch", "--list")
	if err != nil {
		return ""
	}
	for line := range strings.Lines(string(out)) {
		if f := strings.Fields(line); len(f) > 1 && strings.HasSuffix(f[len(f)-1], "*") {
			return f[0]
		}
	}
	return ""
}

// SetTailscale enables or disables Tailscale.
func SetTailscale(enable bool) (*TSProbe, bool, error) {
	InvalidateKey("tailscale")
	if enable {
		return enableTailscale()
	}
	return disableTailscale()
}

// startTailscaled installs the package if needed, starts the service and waits
// for it to answer.
func startTailscaled() error {
	var ops []executor.Op
	if !tsInstalled() {
		ops = append(ops, executor.Op{Kind: "pkg_add", Args: []string{"tailscale"}})
	}
	ops = append(ops,
		executor.Op{Kind: "initd", Args: []string{"tailscale", "enable"}},
		executor.Op{Kind: "initd", Args: []string{"tailscale", "start"}},
	)
	if err := executor.Apply(ops, nil); err != nil {
		return err
	}
	for range 10 {
		// Until it has read its state, it does not know whether it is logged in.
		if st := tsStatusNow(); st != nil && st.BackendState != "NoState" {
			break
		}
		time.Sleep(time.Second)
	}
	return nil
}

func enableTailscale() (*TSProbe, bool, error) {
	if err := startTailscaled(); err != nil {
		return ProbeTailscale(), true, err
	}
	// A router that was logged in connects by itself, unless somebody ran
	// "tailscale down". One that was not gets its URL from the probe.
	if st := tsStatusNow(); st != nil && st.BackendState == "Stopped" {
		// Without flags: with any, it demands every other setting too.
		if out, err := deadlineCombined(deadlineAction, "tailscale", "up"); err != nil {
			log.Printf("tailscale up: %s", strings.TrimSpace(string(out)))
		}
	}
	probe := ProbeTailscale()
	if !probe.Running {
		return probe, true, fmt.Errorf("tailscaled is not running after enable, rolled back")
	}
	return probe, false, nil
}

func disableTailscale() (*TSProbe, bool, error) {
	ops := []executor.Op{
		{Kind: "initd", Args: []string{"tailscale", "stop"}},
		{Kind: "initd", Args: []string{"tailscale", "disable"}},
	}
	if err := executor.Apply(ops, nil); err != nil {
		return ProbeTailscale(), true, err
	}
	// procd stops the service asynchronously: give it a moment before
	// declaring failure.
	for range 5 {
		probe := ProbeTailscale()
		if !probe.Running {
			return probe, false, nil
		}
		time.Sleep(time.Second)
	}
	return ProbeTailscale(), true, fmt.Errorf("tailscaled is still running after disable, rolled back")
}
