package modules

import (
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gnacho/netgrip/internal/executor"
)

const (
	vpnOutKeyA = "aAaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaE="
	vpnOutKeyB = "bBbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbE="
)

func vpnOutFile(replace ...string) string {
	return strings.NewReplacer(replace...).Replace(`# My provider
[Interface]
PrivateKey = ` + vpnOutKeyA + `
Address = 10.2.0.2/32, fd00::2/128
DNS = example.lan, 10.2.0.1
PostUp = rm -rf /

[Peer]
PublicKey = ` + vpnOutKeyB + `
AllowedIPs = 0.0.0.0/0, ::/0
Endpoint = vpn.example.org:51820 # nearest
`)
}

func TestParseVPNOutConf(t *testing.T) {
	c, err := parseVPNOutConf(vpnOutFile())
	if err != nil {
		t.Fatal(err)
	}
	if c.Host != "vpn.example.org" || c.Port != "51820" || c.DNS != "10.2.0.1" || c.Keepalive != "25" ||
		!slices.Equal(c.Addresses, []string{"10.2.0.2/32", "fd00::2/128"}) {
		t.Fatalf("conf = %+v", c)
	}
	if c, _ := parseVPNOutConf(vpnOutFile("DNS = example.lan, 10.2.0.1\n", "", "\n", "\r\n")); c.DNS != vpnOutDefaultDNS {
		t.Fatalf("no DNS in the file gives %q", c.DNS)
	}
	if _, err := parseVPNOutConf(vpnOutFile("0.0.0.0/0, ::/0", "0.0.0.0/1, 128.0.0.0/1")); err != nil {
		t.Fatalf("the two halves are all the traffic too: %v", err)
	}
	for name, file := range map[string]string{
		"empty":           "",
		"no private key":  vpnOutFile("PrivateKey", "Nothing"),
		"bad public key":  vpnOutFile(vpnOutKeyB, "short"),
		"split tunnel":    vpnOutFile("0.0.0.0/0", "10.0.0.0/8"),
		"no server":       vpnOutFile("Endpoint", "Nothing"),
		"bad server":      vpnOutFile("vpn.example.org", "a b;c"),
		"bad port":        vpnOutFile("51820", "99999"),
		"only IPv6":       vpnOutFile("10.2.0.2/32, ", ""),
		"address garbage": vpnOutFile("10.2.0.2/32", "10.2.0"),
		"two servers":     vpnOutFile() + "[Peer]\nPublicKey = " + vpnOutKeyA + "\n",
	} {
		if _, err := parseVPNOutConf(file); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

func TestVPNOutConfOpsAreValid(t *testing.T) {
	c, _ := parseVPNOutConf(vpnOutFile())
	ops := vpnOutConfOps(c, nil)
	for _, op := range ops {
		if err := executor.Validate(op); err != nil {
			t.Error(err)
		}
	}
	// Saving the file must not start anything.
	if !slices.ContainsFunc(ops, func(op executor.Op) bool {
		return slices.Equal(op.Args, []string{"network.vpnout.disabled", "1"})
	}) {
		t.Error("the tunnel is saved switched on")
	}
	c.Addresses = c.Addresses[:1]
	for _, op := range vpnOutConfOps(c, nil) {
		if slices.Contains(op.Args, "::/0") {
			t.Error("IPv6 goes into a tunnel that cannot carry it")
		}
	}
}

const vpnOutFirewallShow = `firewall.@zone[0]=zone
firewall.@zone[0].name='lan'
firewall.@zone[0].network='lan' 'wg0'
firewall.@zone[1]=zone
firewall.@zone[1].name='wan'
firewall.@zone[1].network='wan' 'wan6'
firewall.guest=zone
firewall.guest.name='guest'
firewall.guest.network='guest'
firewall.cams=zone
firewall.cams.name='cams'
firewall.cams.network='cams'
firewall.@forwarding[0]=forwarding
firewall.@forwarding[0].src='lan'
firewall.@forwarding[0].dest='wan'
firewall.guest_wan=forwarding
firewall.guest_wan.src='guest'
firewall.guest_wan.dest='wan'
firewall.guest_wan.enabled='1'
firewall.cams_wan=forwarding
firewall.cams_wan.src='cams'
firewall.cams_wan.dest='wan'
firewall.cams_wan.enabled='0'
firewall.lan_guest=forwarding
firewall.lan_guest.src='lan'
firewall.lan_guest.dest='guest'
firewall.cam_ntp=rule
firewall.cam_ntp.src='cams'
firewall.cam_ntp.dest='wan'
firewall.cam_ntp.target='ACCEPT'
firewall.block=rule
firewall.block.src='lan'
firewall.block.dest='wan'
firewall.block.target='REJECT'
firewall.ping=rule
firewall.ping.src='wan'
firewall.ping.target='ACCEPT'
firewall.dns_other=redirect
firewall.dns_other.src='lan'
firewall.dns_other.src_dport='53'
firewall.dns_other.dest_ip='192.168.1.9'
firewall.dns_here=redirect
firewall.dns_here.src='lan'
firewall.dns_here.src_dport='53'
firewall.dns_here.dest_port='53'
`

const vpnOutDHCPShow = `dhcp.@dnsmasq[0]=dnsmasq
dhcp.@dnsmasq[0].localuse='1'
dhcp.@dnsmasq[0].server='127.0.0.1#5353' '/lab.lan/192.168.1.9'
`

const vpnOutNetworkShow = `network.lan=interface
network.vpnout=interface
network.vpnout.proto='wireguard'
network.vpnout.disabled='1'
network.vpnout.addresses='10.2.0.2/32'
network.vpnout.netgrip_dns='10.2.0.1'
`

func vpnOutTestState() vpnOutState {
	return vpnOutState{uplink: "wan", network: parseUCIShow(vpnOutNetworkShow, "network"),
		firewall: parseUCIShow(vpnOutFirewallShow, "firewall"), dhcp: parseUCIShow(vpnOutDHCPShow, "dhcp")}
}

// runVPNOutOps applies the ops to a copy of the state, like uci would.
func runVPNOutOps(t *testing.T, s vpnOutState, ops []executor.Op) vpnOutState {
	t.Helper()
	clone := func(in map[string]uciSection) map[string]uciSection {
		out := map[string]uciSection{}
		for name, sec := range in {
			opts := map[string][]string{}
			for k, v := range sec.Options {
				opts[k] = slices.Clone(v)
			}
			sec.Options = opts
			out[name] = sec
		}
		return out
	}
	s.network, s.firewall, s.dhcp = clone(s.network), clone(s.firewall), clone(s.dhcp)
	configs := map[string]map[string]uciSection{"network": s.network, "firewall": s.firewall, "dhcp": s.dhcp}
	for _, op := range ops {
		if err := executor.Validate(op); err != nil {
			t.Fatal(err)
		}
		path := strings.SplitN(op.Args[0], ".", 3)
		config := configs[path[0]]
		if len(path) == 2 {
			if op.Kind == "uci_delete" {
				delete(config, path[1])
			} else if sec, ok := config[path[1]]; ok {
				sec.Type = op.Args[1]
				config[path[1]] = sec
			} else {
				config[path[1]] = uciSection{Type: op.Args[1], Options: map[string][]string{}}
			}
			continue
		}
		opts, name := config[path[1]].Options, path[2]
		if opts == nil {
			t.Fatalf("%v writes to a section that does not exist", op)
		}
		switch op.Kind {
		case "uci_set":
			opts[name] = []string{op.Args[1]}
		case "uci_add_list":
			opts[name] = append(opts[name], op.Args[1])
		case "uci_del_list":
			opts[name] = slices.DeleteFunc(opts[name], func(v string) bool { return v == op.Args[1] })
		case "uci_delete":
			delete(opts, name)
		}
		if len(opts[name]) == 0 {
			delete(opts, name)
		}
	}
	return s
}

func TestVPNOutOnClosesEveryWayOut(t *testing.T) {
	before := vpnOutTestState()
	if out := before.waysOut(false); len(out) != 4 {
		t.Fatalf("ways out = %v, want the two forwardings, the rule and the redirect", out)
	}
	on := runVPNOutOps(t, before, vpnOutOnOps(before))
	if !on.enabled() || len(on.outside()) != 0 {
		t.Fatalf("still outside: %v", on.outside())
	}
	// cams never had a way out and must not get one now.
	zones, networks := on.routed()
	if !slices.Equal(zones, []string{"guest", "lan"}) || !slices.Equal(networks, []string{"guest", "lan", "wg0"}) {
		t.Fatalf("routed = %v %v", zones, networks)
	}
	if _, ok := on.firewall["vpnout_from_cams"]; ok {
		t.Error("a zone without Internet got it through the VPN")
	}
	if got := on.dhcp["@dnsmasq[0]"].Options["server"]; !slices.Equal(got, []string{"/lab.lan/192.168.1.9", "10.2.0.1@vpnout"}) {
		t.Errorf("dns servers = %v", got)
	}

	// A way out that appears later is reported and closed by repeating.
	on.firewall["iot_wan"] = uciSection{Type: "forwarding", Options: map[string][]string{"src": {"cams"}, "dest": {"wan"}}}
	on.dhcp["@dnsmasq[0]"].Options["server"] = append(on.dhcp["@dnsmasq[0]"].Options["server"], "1.1.1.1")
	if got := on.outside(); !slices.Equal(got, []string{"cams", "dns"}) {
		t.Fatalf("outside = %v", got)
	}
	again := runVPNOutOps(t, on, vpnOutOnOps(on))
	if len(again.outside()) != 0 {
		t.Fatalf("still outside after repeating: %v", again.outside())
	}
	// The resolver of before the VPN is not forgotten by repeating.
	off := runVPNOutOps(t, again, vpnOutOffOps(again))
	if got := off.dhcp["@dnsmasq[0]"].Options["server"]; !slices.Equal(got, []string{"/lab.lan/192.168.1.9", "127.0.0.1#5353", "1.1.1.1"}) {
		t.Errorf("dns servers after switching off = %v", got)
	}
}

func TestVPNOutOffRestoresEverything(t *testing.T) {
	before := vpnOutTestState()
	on := runVPNOutOps(t, before, vpnOutOnOps(before))
	twice := runVPNOutOps(t, on, vpnOutOnOps(on))
	off := runVPNOutOps(t, twice, vpnOutOffOps(twice))
	for name, pair := range map[string][2]map[string]uciSection{
		"network": {before.network, off.network}, "firewall": {before.firewall, off.firewall}, "dhcp": {before.dhcp, off.dhcp},
	} {
		if len(pair[0]) != len(pair[1]) {
			t.Errorf("%s: sections %v, want %v", name, sortedKeys(pair[1]), sortedKeys(pair[0]))
		}
		for sec, want := range pair[0] {
			got := pair[1][sec]
			if got.Type != want.Type || len(got.Options) != len(want.Options) {
				t.Errorf("%s.%s = %+v, want %+v", name, sec, got, want)
			}
			for opt, v := range want.Options {
				g := slices.Clone(got.Options[opt])
				w := slices.Clone(v)
				slices.Sort(g)
				slices.Sort(w)
				if !slices.Equal(g, w) {
					t.Errorf("%s.%s.%s = %v, want %v", name, sec, opt, g, w)
				}
			}
		}
	}
}

func TestVPNOutBlocked(t *testing.T) {
	s := vpnOutTestState()
	s.dhcp["@dnsmasq[0]"].Options["port"] = []string{"5353"}
	if got := s.blocked(); got != "dns" {
		t.Errorf("dnsmasq on another port: %q", got)
	}
	s = vpnOutTestState()
	s.firewall = nil
	if got := s.blocked(); got != "no_way_out" {
		t.Errorf("no firewall: %q", got)
	}
}

func TestParseVPNOutDump(t *testing.T) {
	h, rx, tx := parseVPNOutDump("priv\tpub\t0\toff\npeer\t(none)\t9.9.9.9:1\t0.0.0.0/0\t1700000000\t12\t34\t25\n")
	if h != 1700000000 || rx != 12 || tx != 34 {
		t.Fatalf("got %d %d %d", h, rx, tx)
	}
	if h, _, _ := parseVPNOutDump(""); h != 0 {
		t.Fatal("no output is no handshake")
	}
}

func TestVPNOutOpenRulesExpire(t *testing.T) {
	rules := vpnOutOpenRules("wan", "10.0.0.1", []string{"br-lan", "br-guest"}, 5*time.Minute)
	if strings.Count(rules, "timeout 300s") != 2 {
		t.Errorf("every network has to expire:\n%s", rules)
	}
	// Opening the way out must not join the guests to the main network.
	for _, line := range strings.Split(rules, "\n") {
		if strings.HasSuffix(line, " accept") && !strings.Contains(line, `oifname "wan"`) {
			t.Errorf("accepts more than the uplink: %s", line)
		}
	}
}

// Without the rule, what a published server answers goes into the tunnel and
// the port forward stops working. Seen in a VM before it was added.
func TestVPNOutInboundRule(t *testing.T) {
	if !strings.Contains(vpnOutInboundRules, "ct status dnat meta mark set meta mark or "+vpnOutInboundMark) {
		t.Errorf("rules without the mark:\n%s", vpnOutInboundRules)
	}
	want := map[string]string{"mark": vpnOutInboundMark + "/" + vpnOutInboundMark, "lookup": "main", "priority": vpnOutPrioInbound}
	got := map[string]string{}
	for _, op := range vpnOutOnOps(vpnOutState{}) {
		if key, ok := strings.CutPrefix(op.Args[0], "network."+vpnOutIface+"_inbound."); ok {
			got[key] = op.Args[1]
		}
	}
	if !maps.Equal(got, want) {
		t.Errorf("rule = %v, want %v", got, want)
	}
}

// Zones left out (#1941) keep everything they had. The rest stay closed.
func TestVPNOutLeavesZonesOut(t *testing.T) {
	before := vpnOutTestState()
	before.firewall["lan_ntp"] = uciSection{Type: "rule", Options: map[string][]string{"src": {"lan"}, "dest": {"wan"}, "target": {"ACCEPT"}}}
	choose := func(s vpnOutState, zones ...string) vpnOutState {
		t.Helper()
		next, err := s.choose(zones)
		if err != nil {
			t.Fatal(err)
		}
		on := runVPNOutOps(t, next, vpnOutOnOps(next))
		on.nft = on.nftRules()
		if len(on.outside()) != 0 {
			t.Fatalf("without %v, still outside: %v", zones, on.outside())
		}
		return on
	}
	check := func(s vpnOutState) {
		t.Helper()
		for _, name := range []string{"@forwarding[0]", "lan_ntp"} {
			if s.firewall[name].Option("enabled") == "0" || s.firewall[name].Option(vpnOutMark) != "" {
				t.Errorf("%s was touched: %v", name, s.firewall[name])
			}
		}
		if s.firewall["guest_wan"].Option("enabled") != "0" {
			t.Error("the guests can go around the VPN")
		}
		for _, name := range []string{"vpnout_local_lan", "vpnout_out_lan", "vpnout_out_wg0"} {
			if _, ok := s.network[name]; ok {
				t.Errorf("%s sends a direct network into the tunnel", name)
			}
		}
		if _, ok := s.firewall["vpnout_from_lan"]; ok {
			t.Error("the direct network may use the tunnel")
		}
		if got := s.dhcp["@dnsmasq[0]"]; !maps.EqualFunc(got.Options, before.dhcp["@dnsmasq[0]"].Options, func(a, b []string) bool {
			return slices.Equal(slices.Sorted(slices.Values(a)), slices.Sorted(slices.Values(b)))
		}) {
			t.Errorf("dnsmasq changed: %v", got)
		}
	}
	fresh := choose(before, "lan")
	check(fresh)
	// From everything in the VPN to the same choice, and back.
	all := choose(before)
	moved := choose(all, "lan")
	check(moved)
	again := choose(moved)
	if _, networks := again.routed(); !slices.Equal(networks, []string{"guest", "lan", "wg0"}) {
		t.Errorf("networks = %v", networks)
	}
	// Something new that lets the guests out is noticed, for the LAN it is fine.
	moved.firewall["x"] = uciSection{Type: "forwarding", Options: map[string][]string{"src": {"guest"}, "dest": {"wan"}}}
	moved.firewall["y"] = uciSection{Type: "forwarding", Options: map[string][]string{"src": {"lan"}, "dest": {"wan"}}}
	moved.nft = ""
	if got := moved.outside(); !slices.Equal(got, []string{"dns", "guest"}) {
		t.Errorf("outside = %v", got)
	}
	// A network that appears later is inside.
	moved.firewall["cams_wan"] = uciSection{Type: "forwarding", Options: map[string][]string{"src": {"cams"}, "dest": {"wan"}}}
	if zones, _ := moved.routed(); !slices.Equal(zones, []string{"cams", "guest"}) {
		t.Errorf("zones = %v", zones)
	}
	off := runVPNOutOps(t, fresh, vpnOutOffOps(fresh))
	if len(off.firewall) != len(before.firewall) || off.firewall["guest_wan"].Option("enabled") != "1" {
		t.Errorf("switching off does not restore the firewall: %v", off.firewall)
	}
}

func TestVPNOutChoice(t *testing.T) {
	s := vpnOutTestState()
	for _, zones := range [][]string{{"guest", "lan"}, {"nope"}, {"cams"}, {"wan"}} {
		if _, err := s.choose(zones); err == nil {
			t.Errorf("%v was accepted", zones)
		}
	}
	s, err := s.choose([]string{"lan"})
	if err != nil {
		t.Fatal(err)
	}
	// dnsmasq somewhere else is fine: the firewall takes the queries.
	s.dhcp["@dnsmasq[0]"].Options["port"] = []string{"5353"}
	if got := s.blocked(); got != "" {
		t.Errorf("blocked = %q", got)
	}
	guest := s.network["guest"]
	s.network["guest"] = uciSection{Type: "interface", Options: map[string][]string{"proto": {"static"}}}
	if got := s.blocked(); got != "no_device" {
		t.Errorf("a network without a bridge: %q", got)
	}
	if got := s.outside(); !slices.Contains(got, "dns") {
		t.Errorf("outside = %v", got)
	}
	s.network["guest"] = guest
	s.firewall["any"] = uciSection{Type: "forwarding", Options: map[string][]string{"src": {"*"}, "dest": {"wan"}}}
	if got := s.blocked(); got != "shared_rule" {
		t.Errorf("a rule for every zone: %q", got)
	}
	// Another file keeps the choice.
	c, _ := parseVPNOutConf(vpnOutFile())
	if got := runVPNOutOps(t, s, vpnOutConfOps(c, s.network)).direct(); !slices.Equal(got, []string{"lan"}) {
		t.Errorf("direct = %v", got)
	}
}

func TestVPNOutSplitRules(t *testing.T) {
	s := vpnOutTestState()
	if s.nftRules() != vpnOutInboundRules+vpnOutInbound6Rules {
		t.Error("the DNS rules are only for when a zone is left out")
	}
	s.network["guest"] = uciSection{Type: "interface", Options: map[string][]string{"device": {"br-guest"}}}
	s.network["lan"] = uciSection{Type: "interface", Options: map[string][]string{"device": {"br-lan"}}}
	rules := s.withDirect([]string{"lan"}).nftRules()
	for _, want := range []string{
		"ct status dnat ct reply ip saddr != 10.2.0.1 meta mark set",
		`iifname { "br-guest" } meta mark & 0x4000000 == 0 meta nfproto ipv4 meta l4proto { tcp, udp } th dport 53 dnat ip to 10.2.0.1`,
		`iifname { "br-guest" } meta mark & 0x4000000 == 0 ct status dnat ct reply ip saddr 10.2.0.1 oifname != "vpnout" reject`,
		`iifname { "br-guest" } meta nfproto ipv6 meta l4proto { tcp, udp } th dport 53 reject`,
	} {
		if !strings.Contains(rules, want) {
			t.Errorf("missing %q in:\n%s", want, rules)
		}
	}
	if strings.Contains(rules, "br-lan") {
		t.Error("the DNS of a direct network goes to the VPN")
	}
	s.network["guest"].Options["device"] = []string{"@lan"}
	if got := s.devices("guest"); !slices.Equal(got, []string{"br-lan"}) {
		t.Errorf("alias = %v", got)
	}
}

// Without a firewall, and with the tunnel down or unable to carry IPv6, the
// routing alone has to keep the networks in (#1948).
func TestVPNOutClosesTheRouting(t *testing.T) {
	for _, addresses := range [][]string{{"10.2.0.2/32"}, {"10.2.0.2/32", "fd02::2/128"}} {
		before := vpnOutTestState()
		before.network["vpnout"].Options["addresses"] = addresses
		on := runVPNOutOps(t, before, vpnOutOnOps(before))
		v6 := len(addresses) == 2
		for _, n := range []string{"guest", "lan", "wg0"} {
			for suffix, family := range map[string]string{"": "rule", "6": "rule6"} {
				local, block := on.network["vpnout_local"+suffix+"_"+n], on.network["vpnout_block"+suffix+"_"+n]
				if block.Type != family || block.Option("in") != n || block.Option("action") != "unreachable" || block.Option("priority") != vpnOutPrioBlock {
					t.Errorf("%v: %s%s is not closed: %v", addresses, n, suffix, block)
				}
				if local.Type != family || local.Option("suppress_prefixlength") != "0" {
					t.Errorf("%v: %s%s does not reach the other networks: %v", addresses, n, suffix, local)
				}
			}
			if _, ok := on.network["vpnout_out6_"+n]; ok != v6 {
				t.Errorf("%v: IPv6 of %s into the tunnel = %v", addresses, n, ok)
			}
		}
		if strings.Contains(on.nftRules(), "ct direction reply") == v6 {
			t.Errorf("%v: wrong rules for the open IPv6 ports:\n%s", addresses, on.nftRules())
		}
		if on.incomplete() {
			t.Errorf("%v: reported as incomplete", addresses)
		}
		// What an older version left, which is completed after the update.
		delete(on.network, "vpnout_block6_lan")
		if !on.incomplete() || runVPNOutOps(t, on, vpnOutOnOps(on)).incomplete() {
			t.Errorf("%v: the missing rule is not put back", addresses)
		}
		off := runVPNOutOps(t, on, vpnOutOffOps(on))
		for name := range off.network {
			if strings.HasPrefix(name, "vpnout_") && name != "vpnout_peer" {
				t.Errorf("%v: %s stays after switching off", addresses, name)
			}
		}
	}
}

// The Tailscale network is looked up after the local ones, so a subnet route
// of another node cannot take them, and before the tunnel (#1950).
func TestVPNOutReachesTheTailnet(t *testing.T) {
	before := vpnOutTestState()
	on := runVPNOutOps(t, before, vpnOutOnOps(before))
	for _, n := range []string{"guest", "lan", "wg0"} {
		for suffix, family := range map[string]string{"": "rule", "6": "rule6"} {
			name := "vpnout_tailnet" + suffix + "_" + n
			r := on.network[name]
			if r.Type != family || r.Option("in") != n || r.Option("lookup") != "52" {
				t.Errorf("%s = %v", name, r)
			}
			if r.Option("suppress_prefixlength") != "0" {
				t.Errorf("%s: an exit node would take the Internet traffic out of the VPN", name)
			}
			prev := on.network["vpnout_local"+suffix+"_"+n].Option("priority")
			next := on.network["vpnout_block"+suffix+"_"+n].Option("priority")
			if out, ok := on.network["vpnout_out"+suffix+"_"+n]; ok {
				next = out.Option("priority")
			}
			if p := r.Option("priority"); p <= prev || p >= next {
				t.Errorf("%s has priority %s, between %s and %s expected", name, p, prev, next)
			}
			delete(on.network, name)
			if !on.incomplete() {
				t.Errorf("%s is not added after an update", name)
			}
			on = runVPNOutOps(t, on, vpnOutOnOps(on))
		}
	}
	if on.incomplete() {
		t.Error("still incomplete after writing the rules")
	}
}
