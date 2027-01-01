package modules

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gnacho/netgrip/internal/executor"
)

const (
	wgDefaultPort  = "51820"
	wgDefaultAddr  = "10.66.0.1/24"
	wgFirewallRule = "allow_netgrip_wg"
)

// wgIface is the WireGuard server the panel manages. It used to be a hardcoded
// "wg0", which made NetGrip create a second VPN next to an existing server
// with another name. Resolved once at startup: the interface with more peers,
// wg0 on a tie, and wg0 when there is none yet.
var wgIface = resolveWGIface()

// WGPeer is one WireGuard peer as stored in UCI. The preshared key itself
// is never exposed through the API, only its presence.
type WGPeer struct {
	Section    string   `json:"section"`
	Name       string   `json:"name"`
	PublicKey  string   `json:"public_key"`
	AllowedIPs []string `json:"allowed_ips"`
	Admin      bool     `json:"admin"`
	HasPSK     bool     `json:"has_psk"`
	// Routing says what this peer sends through the tunnel: everything
	// (full), only the router's own LAN (lan), or the networks in
	// RoutingNetworks (split). It is the operator's choice, stored next to
	// the peer, and inferred from allowed_ips for peers written before it
	// was stored (#1318).
	Routing string `json:"routing"`
	// RoutingNetworks are the split-mode networks, which live in the client
	// profile and not in allowed_ips: a server peer only holds the client's
	// tunnel address.
	RoutingNetworks []string `json:"routing_networks,omitempty"`
}

// WGGLTunnel is a WireGuard tunnel managed by the GL.iNet firmware
// (gl-sdk4): its own netifd proto "wgserver" on network plus the server
// definition and peers in /etc/config/wireguard_server. Read-only for
// NetGrip (same call as AdGuard on GL.iNet: never a second source of
// truth); private keys present in the config are never exposed.
type WGGLTunnel struct {
	Iface     string   `json:"iface"`
	Address   string   `json:"address"`
	Port      string   `json:"port"`
	PublicKey string   `json:"public_key"`
	Peers     []WGPeer `json:"peers"`
	Running   bool     `json:"running"`
}

// WGProbe is the read-only WireGuard state.
type WGProbe struct {
	Installed  bool     `json:"installed"`
	Active     bool     `json:"active"`
	Running    bool     `json:"running"`
	ZoneMember bool     `json:"zone_member"`
	Port       string   `json:"port"`
	Address    string   `json:"address"`
	PublicKey  string   `json:"public_key"`
	Peers      []WGPeer `json:"peers"`
	// Endpoint es el nombre (dominio DDNS recomendado, o IP) que va en el
	// "Endpoint =" de las configs de cliente. Sin él se usa la IP WAN, que
	// cambia con el operador y deja la VPN muerta (#629).
	Endpoint string `json:"endpoint"`
	// SuggestedEndpoint propone el primer dominio DDNS ya configurado.
	SuggestedEndpoint string       `json:"suggested_endpoint,omitempty"`
	ManagedBy         string       `json:"managed_by,omitempty"` // "gl_firmware" when GL.iNet tunnels exist
	GLTunnels         []WGGLTunnel `json:"gl_tunnels"`
	// Unmanaged lists WireGuard interfaces that exist on the router but are
	// not the one NetGrip manages. Read-only: the panel flags them so a
	// second VPN is not created on top of one that already works.
	Unmanaged []WGUnmanaged `json:"unmanaged"`
}

// WGUnmanaged is a WireGuard interface running outside NetGrip's control.
type WGUnmanaged struct {
	Iface   string `json:"iface"`
	Address string `json:"address"`
	Port    string `json:"port"`
	Peers   int    `json:"peers"`
	Running bool   `json:"running"`
}

// wgEndpointFile guarda el nombre externo elegido (una linea, sin adorno).
var wgEndpointFile = "/etc/netgrip/wg_endpoint"

// reWGHost acepta un nombre de host o una IPv4: nada de esquema ni puerto.
var reWGHost = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]*[A-Za-z0-9])?$`)

// storedWGEndpoint lee el nombre externo configurado.
func storedWGEndpoint() string {
	data, err := os.ReadFile(wgEndpointFile)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

// suggestedWGEndpoint propone el dominio de un DDNS ya configurado en el
// router: es justo el nombre que sobrevive a un cambio de IP.
func suggestedWGEndpoint() string {
	for _, e := range ProbeDDNS().Entries {
		if e.Enabled && e.Domain != "" {
			return e.Domain
		}
	}
	return ""
}

// SetWGEndpoint guarda el nombre externo de la VPN. Vacio vuelve a usar la IP
// WAN de cada momento.
func SetWGEndpoint(endpoint string) (*WGProbe, error) {
	endpoint = strings.TrimSpace(endpoint)
	endpoint = strings.TrimPrefix(strings.TrimPrefix(endpoint, "https://"), "http://")
	endpoint = strings.TrimSuffix(endpoint, "/")
	// Un puerto pegado al nombre se descarta: el puerto lo pone el panel.
	if i := strings.LastIndexByte(endpoint, ':'); i >= 0 {
		if _, err := strconv.Atoi(endpoint[i+1:]); err == nil {
			endpoint = endpoint[:i]
		}
	}
	if strings.ContainsAny(endpoint, " /\\") {
		return ProbeWG(), fmt.Errorf("invalid endpoint: use a domain name or an IPv4 address")
	}
	if endpoint != "" && !reWGHost.MatchString(endpoint) {
		return ProbeWG(), fmt.Errorf("invalid endpoint: use a domain name or an IPv4 address")
	}
	if endpoint == "" {
		_ = os.Remove(wgEndpointFile)
		return ProbeWG(), nil
	}
	if err := os.MkdirAll(filepath.Dir(wgEndpointFile), 0o755); err != nil {
		return ProbeWG(), err
	}
	if err := os.WriteFile(wgEndpointFile, []byte(endpoint+"\n"), 0o644); err != nil {
		return ProbeWG(), err
	}
	return ProbeWG(), nil
}

// wgManagedGL marks a router whose WireGuard is governed by the GL.iNet
// firmware.
const wgManagedGL = "gl_firmware"

// wgGLManagedError is returned when a management action would compete with
// the GL.iNet firmware's own WireGuard stack.
// WireGuard's commands are local and must answer quickly: a wedged `wg`
// (stuck on a netlink dump) or a `uci show` waiting on a lock would otherwise
// hold the request that asked, and Go leaves a killed child running (#1046).
// A var so the test can shorten it.
var wgCommandTimeout = 8 * time.Second

func wgExec(stdin, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), wgCommandTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = 5 * time.Second
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	return cmd.Output()
}

var wgGLManagedError = fmt.Errorf("wireguard is managed by the GL.iNet firmware; use the GL.iNet admin UI to change it")

var reWGPubkey = regexp.MustCompile(`^[A-Za-z0-9+/]{43}=$`)

func wgInstalled() bool {
	_, err := exec.LookPath("wg")
	return err == nil
}

func wgShowIface(iface string) bool {
	out, err := wgExec("", "wg", "show", iface)
	return err == nil && strings.Contains(string(out), "interface: "+iface)
}

// resolveWGIface picks the WireGuard interface the panel should manage.
func resolveWGIface() string {
	out, err := exec.Command("uci", "show", "network").Output()
	if err != nil {
		return "wg0"
	}
	return pickWGIface(string(out))
}

// pickWGIface returns the interface with more peers, wg0 on a tie, and wg0
// when there is none yet.
func pickWGIface(show string) string {
	best, bestPeers := "", -1
	for name, s := range parseUCIShow(show, "network") {
		if s.Option("proto") != "wireguard" {
			continue
		}
		peers := 0
		for _, line := range strings.Split(show, "\n") {
			if strings.HasSuffix(strings.TrimSpace(line), "=wireguard_"+name) {
				peers++
			}
		}
		if peers > bestPeers || (peers == bestPeers && name == "wg0") {
			best, bestPeers = name, peers
		}
	}
	if best == "" {
		return "wg0"
	}
	return best
}

// wgEffectivePort is the port the server will listen on, even before the
// config is committed. Reading listen_port alone returns empty on a fresh or
// just-deleted interface, which wrote the WAN rule without a port and opened
// all UDP (#1040).
func wgEffectivePort() string {
	if p := uciGet("network." + wgIface + ".listen_port"); p != "" {
		return p
	}
	return wgDefaultPort
}

// wgRestartIfaceOps restarts the managed interface so peer changes reach the
// kernel. `network reload` commits them to UCI but leaves a running interface
// with the old peer set (verified on 25.12.6: the new peer never appeared in
// `wg show` and the client could not connect).
func wgRestartIfaceOps() []executor.Op {
	return []executor.Op{
		{Kind: "ifdown", Args: []string{wgIface}},
		{Kind: "ifup", Args: []string{wgIface}},
	}
}

// wgRuntimePeerKeys reads the peer keys the kernel currently has.
func wgRuntimePeerKeys() []string {
	out, err := exec.Command("wg", "show", wgIface, "peers").Output()
	if err != nil {
		return nil
	}
	return strings.Fields(string(out))
}

// wgRuntimePeerCheck waits for a peer to appear (want=true) or disappear
// (want=false) in the running interface.
func wgRuntimePeerCheck(pub string, want bool) bool {
	for range 10 {
		found := false
		for _, k := range wgRuntimePeerKeys() {
			if k == pub {
				found = true
				break
			}
		}
		if found == want {
			return true
		}
		time.Sleep(time.Second)
	}
	return false
}

func wgPublicKey(priv string) string {
	out, err := wgExec(priv+"\n", "wg", "pubkey")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// ProbeWG reads the current WireGuard state from UCI and the kernel.
func ProbeWG() *WGProbe {
	p := &WGProbe{Peers: []WGPeer{}, GLTunnels: []WGGLTunnel{}, Unmanaged: []WGUnmanaged{}}
	p.Installed = wgInstalled()
	if uciSectionExists("network." + wgIface) {
		p.Active = true
		p.Port = uciGet("network." + wgIface + ".listen_port")
		p.Address = uciGet("network." + wgIface + ".addresses")
		if priv := uciGet("network." + wgIface + ".private_key"); priv != "" {
			p.PublicKey = wgPublicKey(priv)
		}
		p.Running = p.Installed && wgShowIface(wgIface)
		p.ZoneMember = wgZoneSection() != ""
		p.Peers = wgPeers()
	}
	p.GLTunnels = probeWGGLTunnels()
	if len(p.GLTunnels) > 0 {
		p.ManagedBy = wgManagedGL
	}
	p.Unmanaged = unmanagedWGInterfaces()
	p.Endpoint = storedWGEndpoint()
	if p.Endpoint == "" {
		p.SuggestedEndpoint = suggestedWGEndpoint()
	}
	return p
}

// unmanagedFromSections lists the WireGuard interfaces in `uci show network`
// that are not the one NetGrip manages.
func unmanagedFromSections(sections map[string]uciSection, managed string) []WGUnmanaged {
	out := []WGUnmanaged{}
	for name, s := range sections {
		if name == managed || s.Option("proto") != "wireguard" {
			continue
		}
		out = append(out, WGUnmanaged{
			Iface:   name,
			Address: s.Option("addresses"),
			Port:    s.Option("listen_port"),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Iface < out[j].Iface })
	return out
}

// unmanagedWGInterfaces reads the live router and fills the running state and
// peer count of the interfaces above.
func unmanagedWGInterfaces() []WGUnmanaged {
	show, err := uciShowNetwork()
	if err != nil {
		return []WGUnmanaged{}
	}
	out := unmanagedFromSections(parseUCIShow(show, "network"), wgIface)
	for i := range out {
		if out[i].Port == "" {
			out[i].Port = wgDefaultPort
		}
		out[i].Running = wgInstalled() && wgShowIface(out[i].Iface)
		if !out[i].Running {
			continue
		}
		if peers, err := exec.Command("wg", "show", out[i].Iface, "peers").Output(); err == nil {
			out[i].Peers = len(strings.Fields(string(peers)))
		}
	}
	return out
}

var (
	reWGServerIface = regexp.MustCompile(`^network\.([A-Za-z0-9_]+)\.proto='wgserver'$`)
	reWGNetworkOpt  = regexp.MustCompile(`^network\.([A-Za-z0-9_]+)\.([A-Za-z0-9_]+)='(.*)'$`)
	reWGServerHdr   = regexp.MustCompile(`^wireguard_server\.([A-Za-z0-9_]+)=(servers|peers)$`)
	reWGServerOpt   = regexp.MustCompile(`^wireguard_server\.([A-Za-z0-9_]+)\.([A-Za-z0-9_]+)='(.*)'$`)
)

// probeWGGLTunnels discovers GL.iNet-managed tunnels live on this router.
func probeWGGLTunnels() []WGGLTunnel {
	networkOut, _ := wgExec("", "sh", "-c", "uci show network 2>/dev/null")
	serverOut, _ := wgExec("", "sh", "-c", "uci show wireguard_server 2>/dev/null")
	tunnels := parseWGGLTunnels(string(networkOut), string(serverOut))
	for i := range tunnels {
		tunnels[i].Running = wgInstalled() && wgShowIface(tunnels[i].Iface)
	}
	return tunnels
}

// wgGLManaged reports whether the GL.iNet firmware runs its own WireGuard
// tunnels here (NetGrip must then stay read-only on them).
func wgGLManaged() bool {
	return len(probeWGGLTunnels()) > 0
}

// parseWGGLTunnels extracts the GL.iNet-managed WireGuard tunnels from the
// real `uci show` shapes captured on a Flint2 (GL 4.9.1-op25):
//
//	network.wgserver=interface
//	network.wgserver.proto='wgserver'
//	network.wgserver.config='main_server'
//	wireguard_server.main_server=servers
//	wireguard_server.main_server.address_v4='10.1.0.1/24'
//	wireguard_server.main_server.port='59999'
//	wireguard_server.main_server.public_key='...'
//	wireguard_server.peer_3087=peers
//	wireguard_server.peer_3087.name='phone'
//	wireguard_server.peer_3087.public_key='...'
//	wireguard_server.peer_3087.client_ip='10.1.0.2/24,fd00:...::2/64'
//	wireguard_server.peer_3087.deprecated='0'
//
// GL's UI manages a single server per file, so peers are global to it; the
// server matched by the interface's `config` option wins (single fallback).
// Peers flagged deprecated='1' (deleted in the GL UI) are skipped, and the
// private keys sitting next to the public ones are never copied over. Peer
// AllowedIPs carry the client tunnel IPs, the part users recognize.
func parseWGGLTunnels(networkShow, wgServerShow string) []WGGLTunnel {
	tunnels := []WGGLTunnel{}
	var order []string
	configOf := map[string]string{}
	for _, line := range strings.Split(networkShow, "\n") {
		trimmed := strings.TrimSpace(line)
		if m := reWGServerIface.FindStringSubmatch(trimmed); m != nil {
			if _, seen := configOf[m[1]]; !seen {
				order = append(order, m[1])
				configOf[m[1]] = ""
			}
			continue
		}
		if m := reWGNetworkOpt.FindStringSubmatch(trimmed); m != nil {
			if _, known := configOf[m[1]]; known && m[2] == "config" {
				configOf[m[1]] = m[3]
			}
		}
	}
	if len(order) == 0 {
		return tunnels
	}

	servers := map[string]map[string]string{}
	type glPeer struct {
		peer       WGPeer
		deprecated bool
	}
	var peers []glPeer
	curServer, curPeer := "", -1
	for _, line := range strings.Split(wgServerShow, "\n") {
		line = strings.TrimSpace(line)
		if hdr := reWGServerHdr.FindStringSubmatch(line); hdr != nil {
			curPeer = -1
			curServer = ""
			switch hdr[2] {
			case "servers":
				curServer = hdr[1]
				servers[curServer] = map[string]string{}
			case "peers":
				curPeer = len(peers)
				peers = append(peers, glPeer{peer: WGPeer{Section: hdr[1], AllowedIPs: []string{}}})
			}
			continue
		}
		if opt := reWGServerOpt.FindStringSubmatch(line); opt != nil {
			value := opt[3]
			switch {
			case curPeer >= 0:
				p := &peers[curPeer].peer
				switch opt[2] {
				case "name":
					p.Name = value
				case "public_key":
					p.PublicKey = value
				case "client_ip":
					p.AllowedIPs = splitGLList(value)
				case "deprecated":
					peers[curPeer].deprecated = value == "1"
				}
			case curServer != "":
				servers[curServer][opt[2]] = value
			}
		}
	}

	for _, iface := range order {
		t := WGGLTunnel{Iface: iface, Peers: []WGPeer{}}
		details := servers[configOf[iface]]
		if details == nil && len(servers) == 1 {
			for _, opts := range servers {
				details = opts
			}
		}
		if details != nil {
			t.Address = details["address_v4"]
			t.Port = details["port"]
			t.PublicKey = details["public_key"]
		}
		for _, gp := range peers {
			if gp.deprecated || gp.peer.PublicKey == "" {
				continue
			}
			t.Peers = append(t.Peers, gp.peer)
		}
		tunnels = append(tunnels, t)
	}
	return tunnels
}

// splitGLList splits a comma-separated GL.iNet option value
// ("10.1.0.2/24,fd00::2/64") into trimmed tokens.
func splitGLList(value string) []string {
	tokens := []string{}
	for _, tok := range strings.Split(value, ",") {
		if tok = strings.TrimSpace(tok); tok != "" {
			tokens = append(tokens, tok)
		}
	}
	return tokens
}

// wgZoneSection returns the firewall zone section whose network list
// contains wg0 ("" when absent).
func wgZoneSection() string {
	out, err := wgExec("", "sh", "-c", "uci show firewall | grep '=zone' | cut -d. -f2 | cut -d= -f1")
	if err != nil {
		return ""
	}
	for _, section := range strings.Fields(string(out)) {
		networks := uciGet("firewall." + section + ".network")
		for _, n := range strings.Fields(networks) {
			if n == wgIface {
				return section
			}
		}
	}
	return ""
}

// wgLanZoneSection returns the firewall section of the zone named 'lan'.
func wgLanZoneSection() string {
	out, err := wgExec("", "sh", "-c", "uci show firewall | grep '=zone' | cut -d. -f2 | cut -d= -f1")
	if err != nil {
		return ""
	}
	for _, section := range strings.Fields(string(out)) {
		if uciGet("firewall."+section+".name") == "lan" {
			return section
		}
	}
	return ""
}

func wgPeers() []WGPeer {
	out, err := wgExec("", "sh", "-c", "uci show network | grep '=wireguard_"+wgIface+"$' | cut -d. -f2 | cut -d= -f1")
	if err != nil {
		return []WGPeer{}
	}
	peers := []WGPeer{}
	for _, section := range strings.Fields(string(out)) {
		base := "network." + section
		ipList, _ := wgExec("", "sh", "-c", "uci get "+base+".allowed_ips 2>/dev/null")
		allowed := strings.Fields(strings.TrimSpace(string(ipList)))
		if allowed == nil {
			allowed = []string{}
		}
		netsList, _ := wgExec("", "sh", "-c", "uci get "+base+"."+wgRoutingNetsOption+" 2>/dev/null")
		nets := strings.Fields(strings.TrimSpace(string(netsList)))
		peers = append(peers, WGPeer{
			Section:         section,
			Name:            uciGet(base + ".description"),
			PublicKey:       uciGet(base + ".public_key"),
			AllowedIPs:      allowed,
			Admin:           uciGet(base+".netgrip_admin") == "1",
			HasPSK:          uciGet(base+".preshared_key") != "",
			Routing:         wgRoutingOf(uciGet(base+"."+wgRoutingOption), allowed, uciGet(base+".route_allowed_ips") == "1"),
			RoutingNetworks: nets,
		})
	}
	return peers
}

func wgApply(ops []executor.Op, snapNetwork, snapFirewall string, check func() bool) (bool, error) {
	err := executor.Apply(ops, nil)
	if err == nil {
		if check() {
			return false, nil
		}
		err = errors.New("healthcheck failed after apply")
	}
	return true, undone(err, rollbackWG(snapNetwork, snapFirewall))
}

// rollbackWG puts every config back even when one of them fails, and reports
// what could not be restored or reloaded.
func rollbackWG(snapNetwork, snapFirewall string) error {
	err := executor.Restore("network", snapNetwork)
	if snapFirewall != "" {
		err = errors.Join(err, executor.Restore("firewall", snapFirewall),
			execRun(executor.Op{Kind: "initd", Args: []string{"firewall", "reload"}}))
	}
	return errors.Join(err, execRun(executor.Op{Kind: "initd", Args: []string{"network", "reload"}}))
}

// SetWG enables or disables the WireGuard server. Enabling is refused on
// routers where the GL.iNet firmware runs its own WireGuard stack (second
// source of truth); disabling our own wg0 stays possible for cleanup.
func SetWG(enable bool) (*WGProbe, bool, error) {
	if enable && wgGLManaged() {
		return ProbeWG(), false, wgGLManagedError
	}
	snapNetwork, err := executor.Snapshot("network")
	if err != nil {
		return nil, false, fmt.Errorf("snapshot network: %w", err)
	}
	snapFirewall, err := executor.Snapshot("firewall")
	if err != nil {
		return nil, false, fmt.Errorf("snapshot firewall: %w", err)
	}

	if enable {
		_, rolledBack, err := enableWG(snapNetwork, snapFirewall)
		SyncWGInside()
		return ProbeWG(), rolledBack, err
	}
	_, rolledBack, err := disableWG(snapNetwork, snapFirewall)
	SyncWGInside()
	return ProbeWG(), rolledBack, err
}

func enableWG(snapNetwork, snapFirewall string) (*WGProbe, bool, error) {
	var ops []executor.Op
	set := func(key, value string) {
		ops = append(ops, executor.Op{Kind: "uci_set", Args: []string{key, value}})
	}
	freshInstall := !wgInstalled()
	if freshInstall {
		ops = append(ops, executor.Op{Kind: "pkg_add", Args: []string{"wireguard-tools", "kmod-wireguard"}})
	}
	priv := uciGet("network." + wgIface + ".private_key")
	if priv == "" {
		out, err := wgExec("", "wg", "genkey")
		if err != nil {
			// wg binary missing before pkg_add: install first, then retry.
			if err := executor.Run(executor.Op{Kind: "pkg_add", Args: []string{"wireguard-tools", "kmod-wireguard"}}); err != nil {
				return ProbeWG(), false, fmt.Errorf("install wireguard packages: %w", err)
			}
			ops = nil
			out, err = wgExec("", "wg", "genkey")
			if err != nil {
				return ProbeWG(), false, fmt.Errorf("wg genkey: %w", err)
			}
		}
		priv = strings.TrimSpace(string(out))
	}
	set("network."+wgIface, "interface")
	set("network."+wgIface+".proto", "wireguard")
	set("network."+wgIface+".private_key", priv)
	port := wgEffectivePort()
	if uciGet("network."+wgIface+".listen_port") == "" {
		set("network."+wgIface+".listen_port", port)
	}
	if uciGet("network."+wgIface+".addresses") == "" {
		ops = append(ops, executor.Op{Kind: "uci_add_list", Args: []string{"network." + wgIface + ".addresses", wgDefaultAddr}})
	}
	ops = append(ops, executor.Op{Kind: "uci_commit", Args: []string{"network"}})

	// Firewall: only when fw4 is actually running (dumb APs disable it;
	// there `firewall reload` fails hard, verified on a Redmi AX6).
	// Two distinct things per the official server guide:
	//   1. input rule accepting UDP <port> from wan (clients reaching us)
	//   2. wg0 in the lan zone network list (tunnel traffic treated as LAN,
	//      which gives clients lan/wan access via the zone forwardings)
	if executor.ServiceEnabled("firewall") {
		src := "lan"
		if hasUplink() {
			src = internetZone()
		}
		set("firewall."+wgFirewallRule, "rule")
		set("firewall."+wgFirewallRule+".name", "Allow-netgrip-WireGuard")
		set("firewall."+wgFirewallRule+".src", src)
		set("firewall."+wgFirewallRule+".dest_port", port)
		set("firewall."+wgFirewallRule+".proto", "udp")
		set("firewall."+wgFirewallRule+".target", "ACCEPT")
		if wgZoneSection() == "" {
			if zone := wgLanZoneSection(); zone != "" {
				member := false
				for _, n := range strings.Fields(uciGet("firewall." + zone + ".network")) {
					if n == wgIface {
						member = true
					}
				}
				if !member {
					ops = append(ops, executor.Op{Kind: "uci_add_list", Args: []string{"firewall." + zone + ".network", wgIface}})
				}
			}
		}
		ops = append(ops, executor.Op{Kind: "uci_commit", Args: []string{"firewall"}})
	}
	if freshInstall {
		// netifd only scans /lib/netifd/proto at startup: a proto handler
		// installed after boot is invisible until a full network restart
		// (reload and ifup are not enough; verified on 25.12.5).
		ops = append(ops, executor.Op{Kind: "initd", Args: []string{"network", "restart"}})
	} else {
		ops = append(ops, executor.Op{Kind: "initd", Args: []string{"network", "reload"}})
		// network reload does not always ifup a brand new interface; do it
		// explicitly so the healthcheck sees the kernel device.
		ops = append(ops, executor.Op{Kind: "ifup", Args: []string{wgIface}})
	}
	if executor.ServiceEnabled("firewall") {
		ops = append(ops, executor.Op{Kind: "initd", Args: []string{"firewall", "reload"}})
	}

	rolledBack, err := wgApply(ops, snapNetwork, snapFirewall, func() bool {
		// After a network restart the interface takes a moment to come up.
		for range 10 {
			if wgShowIface(wgIface) {
				if executor.ServiceEnabled("firewall") && wgLanZoneSection() != "" && wgZoneSection() == "" {
					return false
				}
				return true
			}
			time.Sleep(time.Second)
		}
		return false
	})
	return ProbeWG(), rolledBack, err
}

func disableWG(snapNetwork, snapFirewall string) (*WGProbe, bool, error) {
	var ops []executor.Op
	// ifdown BEFORE removing the config: deleting the section and reloading
	// leaves the kernel device behind (verified); ifdown only exists while
	// netifd still has the interface config.
	if wgShowIface(wgIface) {
		ops = append(ops, executor.Op{Kind: "ifdown", Args: []string{wgIface}})
	}
	for _, peer := range wgPeers() {
		ops = append(ops, executor.Op{Kind: "uci_delete", Args: []string{"network." + peer.Section}})
	}
	if uciSectionExists("network." + wgIface) {
		ops = append(ops, executor.Op{Kind: "uci_delete", Args: []string{"network." + wgIface}})
	}
	ops = append(ops, executor.Op{Kind: "uci_commit", Args: []string{"network"}})
	firewallDirty := false
	if zone := wgZoneSection(); zone != "" {
		ops = append(ops, executor.Op{Kind: "uci_del_list", Args: []string{"firewall." + zone + ".network", wgIface}})
		firewallDirty = true
	}
	if uciSectionExists("firewall." + wgFirewallRule) {
		ops = append(ops, executor.Op{Kind: "uci_delete", Args: []string{"firewall." + wgFirewallRule}})
		firewallDirty = true
	}
	if firewallDirty {
		ops = append(ops, executor.Op{Kind: "uci_commit", Args: []string{"firewall"}})
	}
	ops = append(ops, executor.Op{Kind: "initd", Args: []string{"network", "reload"}})
	if executor.ServiceEnabled("firewall") {
		ops = append(ops, executor.Op{Kind: "initd", Args: []string{"firewall", "reload"}})
	}
	rolledBack, err := wgApply(ops, snapNetwork, snapFirewall, func() bool { return !wgShowIface(wgIface) })
	return ProbeWG(), rolledBack, err
}

// nextWGPeerSection returns the first wgpeerN that nothing in network uses.
// It looks at the sections that exist instead of counting the peers: after a
// removal the count is the name of a peer that is still there, and `uci set`
// on an existing section rewrites it without failing (#1600). A section of
// another interface or of another type holds its name just the same.
func nextWGPeerSection(sections map[string]uciSection, peers []WGPeer) string {
	taken := map[string]bool{}
	for name := range sections {
		taken[name] = true
	}
	for _, p := range peers {
		taken[p.Section] = true
	}
	for n := 0; ; n++ {
		if name := "wgpeer" + strconv.Itoa(n); !taken[name] {
			return name
		}
	}
}

// AddWGPeer registers a peer. Admin peers can never be removed later.
// Refused while the GL.iNet firmware manages WireGuard (its peers live in
// its own config and are managed from its UI).
func AddWGPeer(name, pubkey string, allowedIPs []string, admin bool) (*WGProbe, bool, error) {
	return addWGPeer(name, pubkey, allowedIPs, admin, "", nil)
}

// addWGPeer is AddWGPeer with the routing mode to store alongside the peer.
// An empty mode writes no mode at all, which is what the raw allowed_ips path
// does: the caller gave the exact list and nothing is being remembered for it.
func addWGPeer(name, pubkey string, allowedIPs []string, admin bool, routing string, networks []string) (*WGProbe, bool, error) {
	probe := ProbeWG()
	if !probe.Active {
		return probe, false, fmt.Errorf("wireguard is not enabled")
	}
	if probe.ManagedBy == wgManagedGL {
		return probe, false, wgGLManagedError
	}
	if !reWGPubkey.MatchString(pubkey) {
		return probe, false, fmt.Errorf("invalid public key format")
	}
	for _, p := range probe.Peers {
		if p.PublicKey == pubkey {
			return probe, false, fmt.Errorf("peer already exists")
		}
	}
	if len(allowedIPs) == 0 {
		address, err := nextWGAddress(probe)
		if err != nil {
			return probe, false, err
		}
		allowedIPs = []string{address}
	}
	show, err := uciShowNetwork()
	if err != nil {
		return probe, false, fmt.Errorf("read network config: %w", err)
	}
	section := nextWGPeerSection(parseUCIShow(show, "network"), probe.Peers)
	snapNetwork, err := executor.Snapshot("network")
	if err != nil {
		return probe, false, err
	}
	base := "network." + section
	ops := []executor.Op{
		{Kind: "uci_set", Args: []string{base, "wireguard_" + wgIface}},
		{Kind: "uci_set", Args: []string{base + ".public_key", pubkey}},
	}
	// Best practice from the official guide: route peer traffic back through
	// the tunnel. Never for a default route, though - OpenWrt would install
	// the peer as the router's own default route and the gateway would lose
	// its uplink (#1318). A caller that asks for 0.0.0.0/0 on a server peer
	// gets the list it asked for, but not the routes.
	if !wgHasDefaultRoute(allowedIPs) {
		ops = append(ops, executor.Op{Kind: "uci_set", Args: []string{base + ".route_allowed_ips", "1"}})
	}
	if routing != "" {
		ops = append(ops, wgRoutingModeOps(base, routing, networks)...)
	}
	// A per-peer preshared key on top of the keypair (extra layer recommended
	// by the WireGuard docs).
	if psk, err := wgExec("", "wg", "genpsk"); err == nil {
		ops = append(ops, executor.Op{Kind: "uci_set", Args: []string{base + ".preshared_key", strings.TrimSpace(string(psk))}})
	}
	if name != "" {
		ops = append(ops, executor.Op{Kind: "uci_set", Args: []string{base + ".description", name}})
	}
	if admin {
		ops = append(ops, executor.Op{Kind: "uci_set", Args: []string{base + ".netgrip_admin", "1"}})
	}
	for _, ip := range allowedIPs {
		ops = append(ops, executor.Op{Kind: "uci_add_list", Args: []string{base + ".allowed_ips", ip}})
	}
	ops = append(ops, executor.Op{Kind: "uci_commit", Args: []string{"network"}})
	ops = append(ops, wgRestartIfaceOps()...)
	rolledBack, err := wgApply(ops, snapNetwork, "", func() bool {
		return wgRuntimePeerCheck(pubkey, true)
	})
	return ProbeWG(), rolledBack, err
}

// AddWGPeerRouted is AddWGPeer with an explicit routing mode. An empty mode
// keeps the old behaviour (route the given IPs), which is what the existing
// callers get; the panel passes "full", "lan" or "split".
func AddWGPeerRouted(name, pubkey string, allowedIPs []string, admin bool, routing string) (*WGProbe, bool, error) {
	if routing == "" {
		return AddWGPeer(name, pubkey, allowedIPs, admin)
	}
	if !validWGRouting(routing) {
		return ProbeWG(), false, fmt.Errorf("invalid routing mode %q", routing)
	}
	// The mode describes the CLIENT profile, so the networks it names never
	// reach the server peer's allowed_ips: that one gets the client's tunnel
	// address, which addWGPeer assigns from the interface subnet (#1318).
	var networks []string
	switch routing {
	case wgRouteLAN:
		if lanCIDR() == "" {
			return ProbeWG(), false, fmt.Errorf("the LAN address could not be read")
		}
	case wgRouteSplit:
		if len(allowedIPs) == 0 {
			return ProbeWG(), false, fmt.Errorf("split routing needs at least one network")
		}
		for _, n := range allowedIPs {
			if _, _, err := net.ParseCIDR(strings.TrimSpace(n)); err != nil {
				return ProbeWG(), false, fmt.Errorf("invalid network %q", n)
			}
		}
		networks = allowedIPs
	}
	return addWGPeer(name, pubkey, nil, admin, routing, networks)
}

// RemoveWGPeer deletes a peer by public key. Admin peers are protected.
func RemoveWGPeer(pubkey string) (*WGProbe, bool, error) {
	probe := ProbeWG()
	var target *WGPeer
	for i, p := range probe.Peers {
		if p.PublicKey == pubkey {
			target = &probe.Peers[i]
			break
		}
	}
	if target == nil {
		return probe, false, fmt.Errorf("peer not found")
	}
	if target.Admin {
		return probe, false, fmt.Errorf("admin peer cannot be removed (anti-lockout)")
	}
	snapNetwork, err := executor.Snapshot("network")
	if err != nil {
		return probe, false, err
	}
	ops := []executor.Op{
		{Kind: "uci_delete", Args: []string{"network." + target.Section}},
		{Kind: "uci_commit", Args: []string{"network"}},
	}
	ops = append(ops, wgRestartIfaceOps()...)
	rolledBack, err := wgApply(ops, snapNetwork, "", func() bool {
		return wgRuntimePeerCheck(pubkey, false)
	})
	if err == nil && !rolledBack {
		ForgetWGClient(pubkey)
	}
	return ProbeWG(), rolledBack, err
}

// AddWGPeerGenerated creates a peer with a server-side generated keypair
// and returns the ready client config (private key included) exactly once.
// The private key is never persisted by the panel; only the public key and
// the preshared key live in UCI.
func AddWGPeerGenerated(name string, admin bool, endpoint string) (string, *WGProbe, error) {
	return AddWGPeerGeneratedRouted(name, admin, endpoint, "")
}

// AddWGPeerGeneratedRouted is the QR path with a routing mode. The networks
// are variadic because split is the only mode that needs them, and every
// caller of the other two would have to pass a nil otherwise.
func AddWGPeerGeneratedRouted(name string, admin bool, endpoint, routing string, networks ...string) (string, *WGProbe, error) {
	privOut, err := wgExec("", "wg", "genkey")
	if err != nil {
		return "", nil, fmt.Errorf("wg genkey: %w", err)
	}
	priv := strings.TrimSpace(string(privOut))
	pub := wgPublicKey(priv)
	if pub == "" {
		return "", nil, fmt.Errorf("wg pubkey failed")
	}
	probe, _, err := AddWGPeerRouted(name, pub, networks, admin, routing)
	if err != nil {
		return "", probe, err
	}
	// Read back the peer data the module just wrote (address + psk). The
	// address is the tunnel one, never a routed network: a profile with
	// "Address = 0.0.0.0/0" is not a profile (#1318).
	var address, psk, allowed string
	for _, p := range probe.Peers {
		if p.PublicKey == pub {
			address = wgTunnelAddress(p.AllowedIPs)
			psk = uciGet("network." + p.Section + ".preshared_key")
			allowed = wgClientAllowedIPs(p.Routing, p.RoutingNetworks)
		}
	}
	if endpoint == "" {
		endpoint = storedWGEndpoint()
	}
	if endpoint == "" {
		endpoint = wanIPv4()
	}
	if endpoint == "" {
		endpoint = lanIPv4()
	}
	// Guardada solo para poder volver a pintar el QR (#756); el fichero es 0600.
	if err := SaveWGClientPrivate(pub, priv); err != nil {
		return "", probe, fmt.Errorf("save client key: %w", err)
	}
	return buildWGClientConfig(wgClientConfig{
		PrivateKey:   priv,
		Address:      address,
		DNS:          wgClientDNS(probe),
		ServerKey:    probe.PublicKey,
		PresharedKey: psk,
		AllowedIPs:   allowed,
		Endpoint:     endpoint,
		Port:         probe.Port,
	}), probe, nil
}

// wgClientConfig is one client profile as the official WireGuard apps expect
// it. Kept as data so the rendering has unit tests (#659).
type wgClientConfig struct {
	PrivateKey string
	Address    string
	DNS        string
	ServerKey  string
	// AllowedIPs is what the client sends through the tunnel, which is the
	// whole point of the routing mode. Empty keeps the historical default of
	// a full tunnel, so a peer with no stored mode exports what it always did.
	AllowedIPs   string
	PresharedKey string
	Endpoint     string
	Port         string
}

// wgClientPort is the listening port written into client profiles. Fixed
// instead of left out: with no ListenPort the client picks a random port on
// every start, and profiles exported by other tools (qrencode included)
// always carry one.
const wgClientPort = "51820"

// wgClientDNS returns the DNS address for client profiles. The tunnel
// address of the server is the safe default, a VPN without DNS breaks name
// resolution; when the server address is unknown the line is left out.
func wgClientDNS(probe *WGProbe) string {
	return strings.Split(probe.Address, "/")[0]
}

// buildWGClientConfig renders the profile. Order and spacing follow the
// official clients' own export so the file is identical to what qrencode
// prints from a working config.
func buildWGClientConfig(c wgClientConfig) string {
	var b strings.Builder
	b.WriteString("[Interface]\n")
	b.WriteString("PrivateKey = " + c.PrivateKey + "\n")
	b.WriteString("Address = " + c.Address + "\n")
	if c.DNS != "" {
		b.WriteString("DNS = " + c.DNS + "\n")
	}
	b.WriteString("ListenPort = " + wgClientPort + "\n")
	b.WriteString("\n[Peer]\n")
	b.WriteString("PublicKey = " + c.ServerKey + "\n")
	if c.PresharedKey != "" {
		b.WriteString("PresharedKey = " + c.PresharedKey + "\n")
	}
	allowed := c.AllowedIPs
	if allowed == "" {
		allowed = "0.0.0.0/0"
	}
	b.WriteString("AllowedIPs = " + allowed + "\n")
	if c.Endpoint != "" {
		port := c.Port
		if port == "" {
			port = wgDefaultPort
		}
		b.WriteString("Endpoint = " + c.Endpoint + ":" + port + "\n")
	}
	b.WriteString("PersistentKeepalive = 25\n")
	return b.String()
}

// wgIPv4Entry parses one entry of the interface's addresses or of a peer's
// allowed_ips. netifd takes an address without a mask as a single host, so
// that is how one comes back. IPv6 entries and text that does not parse
// report false.
func wgIPv4Entry(entry string) (netip.Prefix, bool) {
	s, err := parseVPNOutAddress(strings.TrimSpace(entry))
	if err != nil {
		return netip.Prefix{}, false
	}
	p, err := netip.ParsePrefix(s)
	return p, err == nil && p.Addr().Is4()
}

// errWGRangeFull is what a tunnel with no address left for one more peer
// answers. Handing out one in use would cut off the device that holds it.
var errWGRangeFull = errors.New("no free address left in the tunnel network")

// nextWGAddress returns the first free host of the server's network, with the
// /32 a peer's allowed_ips takes. Taken are the interface's own addresses and
// every host a peer names, with or without a mask: comparing only the peers'
// literal entries handed out the server's address and the address of a peer
// written without one (#1600). addresses is a list and may carry IPv6: the
// network is that of its first IPv4 entry.
//
// In a network larger than a /24 the search starts in the server's own /24.
func nextWGAddress(probe *WGProbe) (string, error) {
	used := map[netip.Addr]bool{}
	var server netip.Prefix
	for _, a := range strings.Fields(probe.Address) {
		p, ok := wgIPv4Entry(a)
		if !ok {
			continue
		}
		used[p.Addr()] = true
		if !server.IsValid() {
			server = p
		}
	}
	if !server.IsValid() {
		server = netip.MustParsePrefix("10.66.0.1/24")
	}
	if server.IsSingleIP() { // written without a mask
		server = netip.PrefixFrom(server.Addr(), 24)
	}
	for _, peer := range probe.Peers {
		for _, ip := range peer.AllowedIPs {
			// A network such as 10.0.0.0/24 is a route to a site, not a
			// host: it holds no address and does not use up the range.
			if p, ok := wgHostEntry(ip); ok {
				used[p.Addr()] = true
			}
		}
	}
	ranges := []netip.Prefix{server.Masked()}
	if server.Bits() < 24 {
		ranges = []netip.Prefix{netip.PrefixFrom(server.Addr(), 24).Masked(), server.Masked()}
	}
	for _, r := range ranges {
		for a := r.Addr(); r.Contains(a); a = a.Next() {
			if wgAssignable(a, server) && !used[a] {
				return netip.PrefixFrom(a, 32).String(), nil
			}
		}
	}
	return "", errWGRangeFull
}

// wgAssignable leaves out the network and broadcast addresses of the tunnel.
// From a /24 up it also leaves out .0, .1 and .255, which the panel has never
// handed out. A /31 has two hosts and nothing else.
func wgAssignable(a netip.Addr, server netip.Prefix) bool {
	if server.Bits() <= 24 {
		last := a.As4()[3]
		return last > 1 && last < 255
	}
	return server.Bits() == 31 || (a != server.Masked().Addr() && server.Contains(a.Next()))
}

// wgHostEntry reads an allowed_ips entry that names one IPv4 host: with its
// /32, without a mask, or with the mask of its network.
func wgHostEntry(entry string) (netip.Prefix, bool) {
	p, ok := wgIPv4Entry(entry)
	return p, ok && (p.IsSingleIP() || p.Masked().Addr() != p.Addr())
}
