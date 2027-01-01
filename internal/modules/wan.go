package modules

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gnacho/netgrip/internal/executor"
	"github.com/gnacho/netgrip/internal/ubus"
)

// WANConfig is the editable WAN configuration: whichever interface
// ubus.ActiveWANInterfaceName resolves as the active uplink, and its device.
type WANConfig struct {
	// Iface names the interface these settings belong to. With more than
	// one uplink, which one that is changes with the active connection, and
	// a form that silently follows it is a form that edits the wrong link.
	// Read-only: the server decides, the panel shows it.
	Iface    string `json:"iface,omitempty"`
	Proto    string `json:"proto" tsenum:"dhcp|static|pppoe"` // wan.go validates these three
	Device   string `json:"device,omitempty"`
	IPAddr   string `json:"ipaddr,omitempty"`
	Netmask  string `json:"netmask,omitempty"`
	Gateway  string `json:"gateway,omitempty"`
	DNS      string `json:"dns,omitempty"`
	MTU      string `json:"mtu,omitempty"`
	Username string `json:"username,omitempty"`
	Password string `json:"password,omitempty"`
	VlanID   string `json:"vlanid,omitempty"`
}

func wanUCI(key string) string {
	out, err := uciExec("-q", "get", "network."+ubus.ActiveWANInterfaceName()+"."+key)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// A tagged uplink is not an option of the interface section, which is what
// the panel used to write and netifd never read (#1330). The VLAN lives in a
// `device` section of type 8021q, and the interface points at the device that
// section names. Measured on a DSA router carrying a tagged WAN:
//
//	network.wan.device='wan.20'
//	network.wan20=device
//	network.wan20.name='wan.20'
//	network.wan20.type='8021q'
//	network.wan20.ifname='wan'
//	network.wan20.vid='20'
//
// There is no `option vlanid` anywhere on it.

// wanVLANSection finds the 8021q section that defines a device, returning its
// name and the vid it sets.
func wanVLANSection(sections map[string]uciSection, device string) (string, string) {
	if device == "" {
		return "", ""
	}
	name, ok := deviceSectionByName(sections, device)
	if !ok || sections[name].Option("type") != "8021q" {
		return "", ""
	}
	return name, sections[name].Option("vid")
}

// wanBaseDevice strips the VLAN suffix of a tagged device, so "wan.20" is
// edited as the device "wan" carrying a VLAN of 20.
func wanBaseDevice(device string) string {
	i := strings.LastIndex(device, ".")
	if i <= 0 {
		return device
	}
	if _, err := strconv.Atoi(device[i+1:]); err != nil {
		return device
	}
	return device[:i]
}

// ReadWANConfig reads the current network.wan configuration (password is NOT
// returned; a non-empty Password sent back means 'keep the stored one').
func ReadWANConfig() WANConfig {
	device := wanUCI("device")
	cfg := WANConfig{
		Iface:    ubus.ActiveWANInterfaceName(),
		Proto:    wanUCI("proto"),
		Device:   device,
		IPAddr:   wanUCI("ipaddr"),
		Netmask:  wanUCI("netmask"),
		Gateway:  wanUCI("gateway"),
		DNS:      wanUCI("dns"),
		MTU:      wanUCI("mtu"),
		Username: wanUCI("username"),
	}
	// The VLAN comes from the 8021q section behind the device, not from an
	// option of the interface: a router carrying a tagged uplink used to
	// show an empty VLAN field here.
	if _, vid := wanVLANSection(networkSections(), device); vid != "" {
		cfg.VlanID = vid
		cfg.Device = wanBaseDevice(device)
	}
	return cfg
}

// planWANConfig resolves what an apply of cfg would do: the interface it
// lands on, the committed state it lands on top of, and the ops that get it
// there.
//
// Apply and the preview (#1351) both go through here on purpose. A preview
// that built its own idea of the ops would be correct exactly until somebody
// edited one of the two, and a diff that quietly stops matching what the Save
// button writes is worse than no diff at all - it is the same promise the
// form already failed to keep, made twice.
func planWANConfig(cfg WANConfig) (string, map[string]uciSection, []executor.Op, error) {
	if cfg.Proto != "dhcp" && cfg.Proto != "static" && cfg.Proto != "pppoe" {
		return "", nil, nil, fmt.Errorf("invalid proto %q", cfg.Proto)
	}
	iface := ubus.ActiveWANInterfaceName()
	sections := networkSections()
	if err := validateWANConfig(iface, cfg, sections); err != nil {
		return "", nil, nil, err
	}
	cfg.Iface = iface
	return iface, sections, wanOps(iface, cfg, sections), nil
}

// ApplyWANConfig applies WAN settings with a snapshot/rollback so a bad
// config does not leave the router without connectivity. The bool says
// whether anything was written.
func ApplyWANConfig(cfg WANConfig) (_ WANConfig, rolledBack bool, err error) {
	var undo undoLog
	defer undo.report(&rolledBack, &err)
	_, sections, ops, err := planWANConfig(cfg)
	if err != nil {
		return ReadWANConfig(), false, err
	}
	// A request that changes nothing writes nothing (#1409). The form posts
	// every field it owns on every save, so "no change" is the ordinary
	// outcome of a retry or a second submit, and applying anyway would
	// re-write each option to the value it already has and reload the network
	// to arrive exactly where it started - a few seconds offline for a
	// request that asked for none. Measured on a gateway in service: the
	// config read back from a tagged PPPoE uplink plans eight writes and zero
	// changes.
	//
	// The check is the apply's own plan rather than a second opinion about
	// it, which is the same reason the preview goes through planWANConfig:
	// anything else drifts the moment one of the two is edited.
	diff, err := wanOpsAsChanges(ops, sections)
	if err != nil {
		return ReadWANConfig(), false, err
	}
	if len(diff.changes) == 0 {
		return ReadWANConfig(), false, nil
	}
	snap, err := executor.Snapshot("network")
	if err != nil {
		return ReadWANConfig(), false, err
	}
	rollback := func() {
		undo.restore("network", snap)
		undo.reload(executor.Op{Kind: "initd", Args: []string{"network", "reload"}})
	}
	if err := execOps(ops, nil); err != nil {
		rollback()
		return ReadWANConfig(), false, err
	}
	return ReadWANConfig(), true, nil
}

// wanManagedOptions are the options of the interface section this form owns.
// Anything else in there - metric, ipv6, auto, whatever the firmware shipped
// with - belongs to whoever put it there and is never touched.
var wanManagedOptions = []string{"ipaddr", "netmask", "gateway", "dns", "mtu", "username", "password"}

// wanProtoOptions says which of those each proto reads. The rest are deleted
// on apply, which is the point of #1330: a PPPoE username left behind on the
// way to DHCP, or a static address left behind on the way to PPPoE, keeps
// applying settings the operator believes they removed, and an empty field
// used to be skipped rather than cleared.
var wanProtoOptions = map[string][]string{
	"dhcp":   {"dns", "mtu"},
	"static": {"ipaddr", "netmask", "gateway", "dns", "mtu"},
	"pppoe":  {"username", "password", "dns", "mtu"},
}

// validateWANConfig refuses the two configurations that cannot work and that
// an empty field would now produce, because clearing an option is possible
// from here on: a static uplink without an address, and a VLAN with no device
// to tag.
func validateWANConfig(iface string, cfg WANConfig, sections map[string]uciSection) error {
	if cfg.Proto == "static" {
		if cfg.IPAddr == "" || cfg.Netmask == "" {
			return fmt.Errorf("a static uplink needs an address and a netmask")
		}
		if err := wanCheckIPv4("address", cfg.IPAddr); err != nil {
			return err
		}
		if err := wanCheckNetmask(cfg.Netmask); err != nil {
			return err
		}
		if cfg.Gateway != "" {
			if err := wanCheckIPv4("gateway", cfg.Gateway); err != nil {
				return err
			}
		}
	}
	// DNS and MTU belong to every proto, so they are checked outside the
	// static branch: a typo in the DNS box of a DHCP uplink is written just
	// the same.
	if err := wanCheckDNS(cfg.DNS); err != nil {
		return err
	}
	if err := wanCheckMTU(cfg.MTU); err != nil {
		return err
	}
	if cfg.VlanID == "" {
		return nil
	}
	vid, err := strconv.Atoi(cfg.VlanID)
	if err != nil || vid < 1 || vid > 4094 {
		return fmt.Errorf("invalid VLAN id %q", cfg.VlanID)
	}
	device := cfg.Device
	if device == "" {
		device = sections[iface].Option("device")
	}
	if wanBaseDevice(device) == "" {
		return fmt.Errorf("a VLAN needs a device to tag")
	}
	return nil
}

// The form fields that hold an address or a number used to be written exactly
// as typed: the server checked that they were there, not that they were an
// address (#1403). A comma instead of a dot - one slip on a numeric keypad -
// reached UCI, got committed, and `network reload` ran with it. The confirm
// window and the health watcher catch the dead uplink afterwards, which is a
// rollback and a minute offline for something the form can refuse outright.
//
// What is NOT checked here is whether the device exists. A name that no
// `uci show network` section declares can still be a real kernel interface,
// and refusing it would break a working config to catch a typo.

// wanCheckIPv4 refuses what cannot be an uplink address: a string that is not
// an IPv4 address, the unspecified one, and a multicast group. Anything else
// odd - a loopback, a private address on a public uplink - is somebody's
// deliberate lab and not this function's business.
func wanCheckIPv4(what, value string) error {
	addr, err := netip.ParseAddr(value)
	if err != nil || !addr.Is4() {
		return fmt.Errorf("invalid %s %q: not an IPv4 address", what, value)
	}
	if addr.IsUnspecified() || addr.IsMulticast() {
		return fmt.Errorf("invalid %s %q: not usable as an uplink address", what, value)
	}
	return nil
}

// wanCheckNetmask refuses a dotted quad that is not a mask. Size() returns
// zero bits for a non-contiguous one, which is how 255.0.255.0 - a plausible
// typo for 255.255.255.0 - is told apart from a real mask.
func wanCheckNetmask(value string) error {
	addr, err := netip.ParseAddr(value)
	if err != nil || !addr.Is4() {
		return fmt.Errorf("invalid netmask %q: not an IPv4 address", value)
	}
	v4 := addr.As4()
	ones, bits := net.IPv4Mask(v4[0], v4[1], v4[2], v4[3]).Size()
	if bits == 0 || ones == 0 {
		return fmt.Errorf("invalid netmask %q", value)
	}
	return nil
}

// wanCheckDNS reads the box the way netifd reads the option: space separated
// addresses, v4 or v6. A comma between them is the common way to write it and
// the one way netifd does not read it, so it is refused with the word that
// explains why rather than written and ignored.
func wanCheckDNS(value string) error {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	if strings.Contains(value, ",") {
		return fmt.Errorf("invalid DNS %q: separate the servers with a space, not a comma", value)
	}
	for _, server := range strings.Fields(value) {
		if _, err := netip.ParseAddr(server); err != nil {
			return fmt.Errorf("invalid DNS server %q: not an IP address", server)
		}
	}
	return nil
}

// wanCheckMTU keeps the number between the IPv4 minimum reassembly buffer and
// the largest jumbo frame a consumer router admits. Below 576 the uplink
// cannot carry a full-size datagram; above 9216 no driver here takes it.
func wanCheckMTU(value string) error {
	if value == "" {
		return nil
	}
	mtu, err := strconv.Atoi(value)
	if err != nil {
		return fmt.Errorf("invalid MTU %q: not a number", value)
	}
	if mtu < 576 || mtu > 9216 {
		return fmt.Errorf("invalid MTU %d: outside 576-9216", mtu)
	}
	return nil
}

// wanOps turns a requested config into the plan that applies it, deletes
// included. Pure on purpose: the plan is worth reading in a test, and the
// deletes depend on what is in the config now.
func wanOps(iface string, cfg WANConfig, sections map[string]uciSection) []executor.Op {
	key := "network." + iface + "."
	ops := []executor.Op{{Kind: "uci_set", Args: []string{key + "proto", cfg.Proto}}}

	reads := map[string]bool{}
	for _, opt := range wanProtoOptions[cfg.Proto] {
		reads[opt] = true
	}
	values := map[string]string{
		"ipaddr": cfg.IPAddr, "netmask": cfg.Netmask, "gateway": cfg.Gateway,
		"dns": cfg.DNS, "mtu": cfg.MTU, "username": cfg.Username, "password": cfg.Password,
	}
	drop := func(opt string) {
		// Only what is there. `uci delete` of a missing option exits 1 -
		// measured on 25.12.5, with and without -q - and executor.Run
		// swallows exactly that error, so a blind delete would not break the
		// apply. It would still fork uci for nothing and put an op in the
		// audit log for an option that was never set, so the plan says what
		// it changes and no more.
		if _, ok := sections[iface].Options[opt]; !ok {
			return
		}
		ops = append(ops, executor.Op{Kind: "uci_delete", Args: []string{key + opt}})
	}
	for _, opt := range wanManagedOptions {
		switch {
		case !reads[opt]:
			drop(opt)
		case values[opt] != "":
			ops = append(ops, executor.Op{Kind: "uci_set", Args: []string{key + opt, values[opt]}})
		case opt == "password":
			// Empty means "keep the stored one": the password is never read
			// back to the browser, so an empty field is not a cleared one.
			// Changing to another proto still drops it, above.
		default:
			drop(opt)
		}
	}
	ops = append(ops, wanVLANOps(iface, cfg, sections)...)
	// Older versions wrote the VLAN here, where netifd never read it.
	drop("vlanid")
	ops = append(ops,
		executor.Op{Kind: "uci_commit", Args: []string{"network"}},
		executor.Op{Kind: "initd", Args: []string{"network", "reload"}},
	)
	return ops
}

// wanVLANOps points the interface at the device it should use and keeps the
// 8021q section that defines a tagged one in step with it.
func wanVLANOps(iface string, cfg WANConfig, sections map[string]uciSection) []executor.Op {
	key := "network." + iface + "."
	current := sections[iface].Option("device")
	base := wanBaseDevice(cfg.Device)
	if base == "" {
		base = wanBaseDevice(current)
	}
	oldSection, _ := wanVLANSection(sections, current)
	// The old tagged device is only removed when this uplink was the last
	// thing using it, so a VLAN shared with another interface or wired into
	// a bridge survives.
	dropOld := func(section string) []executor.Op {
		if section == "" || wanDeviceInUse(sections, current, iface, section) {
			return nil
		}
		return []executor.Op{{Kind: "uci_delete", Args: []string{"network." + section}}}
	}

	if cfg.VlanID == "" {
		var ops []executor.Op
		if base != "" && base != current {
			ops = append(ops, executor.Op{Kind: "uci_set", Args: []string{key + "device", base}})
		}
		return append(ops, dropOld(oldSection)...)
	}

	name := base + "." + cfg.VlanID
	// Whoever already defines that device keeps defining it, rather than a
	// second section for the same name.
	section, _ := wanVLANSection(sections, name)
	if section == "" {
		section = wanVLANSectionName(base, cfg.VlanID)
	}
	ops := []executor.Op{
		{Kind: "uci_set", Args: []string{"network." + section, "device"}},
		{Kind: "uci_set", Args: []string{"network." + section + ".type", "8021q"}},
		{Kind: "uci_set", Args: []string{"network." + section + ".ifname", base}},
		{Kind: "uci_set", Args: []string{"network." + section + ".vid", cfg.VlanID}},
		{Kind: "uci_set", Args: []string{"network." + section + ".name", name}},
	}
	if current != name {
		ops = append(ops, executor.Op{Kind: "uci_set", Args: []string{key + "device", name}})
	}
	if oldSection != section {
		ops = append(ops, dropOld(oldSection)...)
	}
	return ops
}

// wanDeviceInUse says whether anything other than this uplink still points at
// a device: another interface, or a bridge carrying it as a port.
func wanDeviceInUse(sections map[string]uciSection, device, exceptIface, exceptSection string) bool {
	if device == "" {
		return false
	}
	for name, sec := range sections {
		switch {
		case name == exceptIface || name == exceptSection:
			continue
		case sec.Type == "interface":
			if sec.Option("device") == device || sec.Option("ifname") == device {
				return true
			}
		case sec.Type == "device":
			for _, port := range sec.Options["ports"] {
				if port == device {
					return true
				}
			}
		}
	}
	return false
}

// wanVLANSectionName names a new 8021q section after the device it defines,
// the way a router carrying one looks (wan.20 -> wan20). Section names take
// no dots.
func wanVLANSectionName(base, vid string) string {
	var b strings.Builder
	for _, r := range base {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			b.WriteRune(r)
		default:
			b.WriteRune('_')
		}
	}
	return b.String() + vid
}

// ---------------------------------------------------------------------------
// The address the internet sees
// ---------------------------------------------------------------------------

// PublicIP is what an outside service reports this router as coming from.
// It is not always the address on the uplink: a provider may hand out one
// of its own and put the customer behind its NAT, which is why a phone on
// the same connection shows a different number to any "what is my IP" site.
type PublicIP struct {
	IP string `json:"ip"`
	// Iface: the uplink it was measured through, so the answer is not
	// mistaken for the other connection's after a failover.
	Iface string `json:"iface"`
	// Source: who was asked, named rather than hidden.
	Source    string `json:"source"`
	CheckedAt int64  `json:"checked_at"`
	// Exposure: what the uplink address actually is (public, provider NAT or
	// another router in front) and what that breaks. Facts only; the wording
	// lives in the UI (#1222).
	Exposure WanExposure `json:"exposure"`
}

// publicIPServices are asked in order until one answers with an address.
// Both return the address as plain text and nothing else.
var publicIPServices = []string{
	"https://api.ipify.org",
	"https://checkip.amazonaws.com",
}

// CheckPublicIP asks an outside service what address this router appears to
// come from.
//
// This is the only place netgrip talks to anything beyond the user's own
// network, so it happens on request and never on a poll: the panel wires it
// to a button, not to a refresh. The request follows the active uplink like
// any other traffic from the router, which is what makes the answer belong
// to the connection currently in use.
func CheckPublicIP() (*PublicIP, error) {
	return CheckPublicIPFresh(false)
}

// publicIPTTL keeps the panel from asking an outside service on every visit:
// the answer barely changes and the call is the only traffic that leaves the
// user's network.
const publicIPTTL = 60 * time.Second

var publicIPCache struct {
	mu  sync.Mutex
	at  time.Time
	res *PublicIP
}

// CheckPublicIPFresh is CheckPublicIP with an optional bypass of the cache,
// used by the "check again" button.
func CheckPublicIPFresh(force bool) (*PublicIP, error) {
	now := time.Now()
	publicIPCache.mu.Lock()
	if !force && publicIPCache.res != nil && now.Sub(publicIPCache.at) < publicIPTTL {
		cached := *publicIPCache.res
		publicIPCache.mu.Unlock()
		return &cached, nil
	}
	publicIPCache.mu.Unlock()

	client := &http.Client{Timeout: 6 * time.Second}
	var lastErr error
	for _, service := range publicIPServices {
		req, err := http.NewRequest(http.MethodGet, service, nil)
		if err != nil {
			lastErr = err
			continue
		}
		resp, err := client.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, 64))
		resp.Body.Close()
		if err != nil || resp.StatusCode != http.StatusOK {
			lastErr = fmt.Errorf("%s: %s", service, resp.Status)
			continue
		}
		ip := strings.TrimSpace(string(body))
		if net.ParseIP(ip) == nil {
			lastErr = fmt.Errorf("%s answered something that is not an address", service)
			continue
		}
		host := service
		if u, err := url.Parse(service); err == nil {
			host = u.Host
		}
		res := &PublicIP{
			IP:        ip,
			Iface:     ubus.ActiveWANInterfaceName(),
			Source:    host,
			CheckedAt: time.Now().Unix(),
			// The classification belongs with the answer: the caller asked
			// what address the internet sees, and the useful part is whether
			// that is the address this router holds (#1222).
			Exposure: AssessExposure(wanIPv4(), ip),
		}
		publicIPCache.mu.Lock()
		publicIPCache.res = res
		publicIPCache.at = now
		publicIPCache.mu.Unlock()
		return res, nil
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("no address service answered")
	}
	return nil, lastErr
}
