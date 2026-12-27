package modules

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gnacho/netgrip/internal/ubus"
)

const restrictedMAC = "aa:bb:cc:00:00:01"

// restrictionRig is a router with one client and no rules. Tests add the
// files and the uci packages they need.
type restrictionRig struct {
	dir     string
	clock   time.Time
	clockOK bool
	uci     map[string]string
	fdb     map[string][]string
	radios  []ubus.WirelessRadio
}

func newRestrictionRig(t *testing.T) *restrictionRig {
	t.Helper()
	r := &restrictionRig{
		dir: t.TempDir(),
		// Wednesday.
		clock: time.Date(2026, 10, 7, 12, 0, 0, 0, time.UTC), clockOK: true,
		uci: map[string]string{"wireless": "", "firewall": "", "netgrip": ""},
		fdb: map[string][]string{"lan2": {strings.ToUpper(restrictedMAC)}},
	}
	path := func(name string) string { return filepath.Join(r.dir, name) }
	SetClientsSeamsForTest(t, ClientsSeams{
		LeaseFile:           path("dhcp.leases"),
		ArpFile:             path("arp"),
		BridgeFdb:           func() map[string][]string { return r.fdb },
		RouterClock:         func() (time.Time, bool) { return r.clock, r.clockOK },
		ParentalPath:        path("parental.json"),
		ParentalAppliedPath: path("parental-applied.json"),
		QuotaConfigFile:     path("quotas.json"),
		QuotaStateFile:      path("quota-state.json"),
	})
	r.write(t, "arp", "IP address HW type Flags HW address Mask Device\n192.168.1.50 0x1 0x2 "+restrictedMAC+" * br-lan\n")
	SetUciExecForTest(t, r.runUCI)
	SetGatewaySSHForTest(t, func(string) (string, error) { return "", errors.New("no gateway in test") })
	ubus.SetBackendForTest(t, rigBackend{&fakeClientsBackend{}, r})

	setForTest(t, &suspendMarkerPath, path("suspended"))
	setForTest(t, &liftedBlocksPath, path("lifted-blocks.json"))
	setForTest(t, &clientLimitsPath, path("client-limits.json"))
	setForTest(t, &rateConfPath, path("rate.conf"))
	setForTest(t, &macAclPath, path("mac-acl.json"))
	setForTest(t, &macACLPortsFn, func() map[string]bool { return map[string]bool{"lan2": true, "lan3": true} })
	setForTest(t, &netdevExistsFn, func(string) bool { return true })
	setForTest(t, &restrictionsUciDir, r.dir)
	setForTest(t, &restrictionsHasWan, func() bool { return true })
	setForTest(t, &tcReady, func() bool { return true })
	setForTest(t, &restrictionsHWFlows, func() bool { return false })
	setForTest(t, &restrictionsLinkSpeed, func(string) int { return 1000 })
	for _, pkg := range []string{"wireless", "firewall", "netgrip"} {
		r.write(t, pkg, "")
	}
	return r
}

type rigBackend struct {
	*fakeClientsBackend
	rig *restrictionRig
}

func (b rigBackend) WirelessStatus() ([]ubus.WirelessRadio, error) { return b.rig.radios, nil }

// runUCI answers show and get from the same text, and fails for a package the
// test removed.
func (r *restrictionRig) runUCI(args ...string) ([]byte, error) {
	key := args[len(args)-1]
	pkg, rest, _ := strings.Cut(key, ".")
	show, ok := r.uci[pkg]
	if !ok {
		return nil, errors.New("uci failed")
	}
	if args[0] == "show" {
		return []byte(show), nil
	}
	name, option, isOption := strings.Cut(rest, ".")
	sec, ok := parseUCIShow(show, pkg)[name]
	if !ok {
		return nil, errors.New("not found")
	}
	if !isOption {
		return []byte(sec.Type), nil
	}
	if len(sec.Options[option]) == 0 {
		return nil, errors.New("not found")
	}
	return []byte(strings.Join(sec.Options[option], " ")), nil
}

func (r *restrictionRig) write(t *testing.T, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(r.dir, name), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (r *restrictionRig) onWifi() {
	r.fdb = nil
	r.radios = []ubus.WirelessRadio{{Name: "radio0", Interfaces: []ubus.WirelessInterface{{
		Ifname: "phy0-ap0", SSID: "casa", RFaceName: "default_radio0",
		Clients: []ubus.WirelessClient{{MAC: strings.ToUpper(restrictedMAC)}},
	}}}}
}

func (r *restrictionRig) probe(t *testing.T, at string) *ClientRestrictions {
	t.Helper()
	for _, pkg := range []string{"wireless", "firewall", "netgrip"} {
		InvalidateKey("ucishow|" + pkg)
	}
	res, err := ProbeClientRestrictions(strings.ToUpper(restrictedMAC), at)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// only asserts a single entry and returns it.
func only(t *testing.T, res *ClientRestrictions) ClientRestriction {
	t.Helper()
	if len(res.Restrictions) != 1 {
		t.Fatalf("restrictions = %+v, want exactly one", res.Restrictions)
	}
	return res.Restrictions[0]
}

func none(t *testing.T, res *ClientRestrictions) {
	t.Helper()
	if res.Restrictions == nil || len(res.Restrictions) != 0 {
		t.Fatalf("restrictions = %+v, want an empty list", res.Restrictions)
	}
}

func TestRestrictionsNoRules(t *testing.T) {
	r := newRestrictionRig(t)
	res := r.probe(t, "")
	none(t, res)
	if !res.Now || !res.ClockOK || res.At != "2026-10-07T12:00" || res.MAC != restrictedMAC {
		t.Errorf("answer = %+v", res)
	}
}

func TestRestrictionsRejectsBadInput(t *testing.T) {
	newRestrictionRig(t)
	for _, in := range [][2]string{{"", ""}, {"nope", ""}, {"aa:bb:cc:00:00", ""}, {restrictedMAC, "tomorrow"}, {restrictedMAC, "2026-13-01T00:00"}} {
		if _, err := ProbeClientRestrictions(in[0], in[1]); err == nil {
			t.Errorf("mac %q at %q accepted", in[0], in[1])
		}
	}
}

func TestRestrictionsParentalAcrossMidnight(t *testing.T) {
	r := newRestrictionRig(t)
	// Wednesday 22:00 to Thursday 07:00.
	r.write(t, "parental.json", `{"`+restrictedMAC+`":{"mac":"`+restrictedMAC+`","enabled":true,"days":[3],"start":"22:00","end":"07:00"}}`)
	none(t, r.probe(t, ""))
	none(t, r.probe(t, "2026-10-07T21:59"))
	none(t, r.probe(t, "2026-10-08T07:00"))
	none(t, r.probe(t, "2026-10-08T23:00"))
	none(t, r.probe(t, "2026-10-07T03:00"))
	for _, at := range []string{"2026-10-07T22:00", "2026-10-08T06:59"} {
		got := only(t, r.probe(t, at))
		if got.Type != "parental" || got.Effect != "block" || got.Status != "active" || got.Until != "2026-10-08T07:00" || got.Page != "parental" {
			t.Errorf("at %s: %+v", at, got)
		}
	}
}

func TestRestrictionsParentalPausedAndDisabled(t *testing.T) {
	r := newRestrictionRig(t)
	rule := func(enabled, paused string) string {
		return `{"` + restrictedMAC + `":{"enabled":` + enabled + `,"paused":` + paused + `,"days":[0,1,2,3,4,5,6],"start":"00:00","end":"00:00"}}`
	}
	r.write(t, "parental.json", rule("false", "false"))
	none(t, r.probe(t, ""))

	// Switched off is certain whatever the clock says.
	r.clockOK = false
	none(t, r.probe(t, ""))

	r.write(t, "parental.json", rule("false", "true"))
	if got := only(t, r.probe(t, "")); !got.Paused || got.Status != "active" || got.Until != "" {
		t.Errorf("paused rule = %+v", got)
	}
	r.clockOK = true

	// Every day, all day: it blocks and there is no end to announce.
	r.write(t, "parental.json", rule("true", "false"))
	if got := only(t, r.probe(t, "")); got.Until != "" || got.Status != "active" {
		t.Errorf("permanent window = %+v", got)
	}
}

func TestRestrictionsUnreliableClock(t *testing.T) {
	r := newRestrictionRig(t)
	r.write(t, "parental.json", `{"`+restrictedMAC+`":{"enabled":true,"days":[3],"start":"11:00","end":"13:00"}}`)
	r.clockOK = false
	res := r.probe(t, "")
	if got := only(t, res); got.Status != "unknown" || got.Reason != "clock" {
		t.Errorf("unreadable clock: %+v", got)
	}
	if res.ClockOK || res.At != "" {
		t.Errorf("unreadable clock not reported: %+v", res)
	}
	// An explicit time does not need the clock to be evaluated.
	res = r.probe(t, "2026-10-07T12:00")
	if got := only(t, res); got.Status != "active" || res.ClockOK {
		t.Errorf("explicit time: %+v clock_ok=%v", got, res.ClockOK)
	}
	// Booted without NTP: readable, but in the past.
	r.clock, r.clockOK = time.Date(1970, 1, 1, 0, 5, 0, 0, time.UTC), true
	if r.probe(t, "").ClockOK {
		t.Error("a 1970 clock passes as reliable")
	}
}

func TestRestrictionsQuota(t *testing.T) {
	r := newRestrictionRig(t)
	config := func(action string) string {
		return `{"` + restrictedMAC + `":{"mac":"` + restrictedMAC + `","ip":"192.168.1.50","period":"monthly","limit":10,"action":"` + action + `","throttle_kbps":512}}`
	}
	state := func(key, throttled string) string {
		return `{"` + restrictedMAC + `":{"period_key":"` + key + `","used":20,"throttled":` + throttled + `}}`
	}
	r.write(t, "quotas.json", config("throttle"))
	r.write(t, "quota-state.json", state("2026-10", "true"))
	got := only(t, r.probe(t, ""))
	if got.Type != "quota" || got.Effect != "slow" || got.Status != "active" || got.DownKbps != 512 || got.Until != "2026-11-01T00:00" {
		t.Errorf("exhausted now = %+v", got)
	}
	// The same quota at any other time depends on usage nobody knows.
	got = only(t, r.probe(t, "2026-10-07T12:01"))
	if got.Status != "unknown" || got.Reason != "usage" || got.Until != "" {
		t.Errorf("exhausted, other time = %+v", got)
	}
	// The current minute written out is still now.
	if got = only(t, r.probe(t, "2026-10-07T12:00")); got.Status != "active" {
		t.Errorf("explicit now = %+v", got)
	}
	r.write(t, "quota-state.json", state("2026-09", "true"))
	if got = only(t, r.probe(t, "")); got.Status != "unknown" {
		t.Errorf("last period's throttle = %+v", got)
	}
	r.write(t, "quota-state.json", state("2026-10", "false"))
	none(t, r.probe(t, ""))
	r.write(t, "quota-state.json", state("2026-10", "true"))
	r.write(t, "arp", "header\n192.168.1.99 0x1 0x2 "+restrictedMAC+" * br-lan\n")
	if got = only(t, r.probe(t, "")); got.Status != "unknown" || got.Reason != "address" {
		t.Errorf("client moved to another address = %+v", got)
	}
	r.write(t, "quotas.json", config("notify"))
	none(t, r.probe(t, ""))
	none(t, r.probe(t, "2027-01-01T00:00"))
}

func TestRestrictionsManualBlock(t *testing.T) {
	r := newRestrictionRig(t)
	r.uci["firewall"] = "firewall.netgrip_block_aabbcc000001=rule\nfirewall.netgrip_block_aabbcc000001.src_mac='" + restrictedMAC + "'\n"
	if got := only(t, r.probe(t, "2027-01-01T00:00")); got.Type != "manual_block" || got.Effect != "block" || got.Bands != nil || got.Page != "clients" {
		t.Errorf("wired block = %+v", got)
	}
	r.uci["firewall"] = "firewall.netgrip_parental_aabbcc000001=rule\nfirewall.netgrip_parental_aabbcc000001.src_mac='" + restrictedMAC + "'\n"
	none(t, r.probe(t, ""))

	r.uci["wireless"] = "wireless.radio0=wifi-device\nwireless.radio0.band='2g'\nwireless.default_radio0=wifi-iface\nwireless.default_radio0.device='radio0'\nwireless.default_radio0.macfilter='deny'\nwireless.default_radio0.maclist='" + strings.ToUpper(restrictedMAC) + "'\n"
	if got := only(t, r.probe(t, "")); got.Type != "manual_block" || len(got.Bands) != 1 || got.Bands[0] != "2g" {
		t.Errorf("wifi block = %+v", got)
	}
	// The same entry written by the parental scheduler is not a manual block.
	r.write(t, "parental-applied.json", `{"`+restrictedMAC+`":true}`)
	none(t, r.probe(t, ""))
}

func TestRestrictionsWifiSchedule(t *testing.T) {
	r := newRestrictionRig(t)
	r.uci["netgrip"] = "netgrip.wifisec_default_radio0=wifisched\nnetgrip.wifisec_default_radio0.enabled='1'\nnetgrip.wifisec_default_radio0.start='23:00'\nnetgrip.wifisec_default_radio0.end='06:00'\nnetgrip.wifisec_default_radio0.days='3'\n"
	// Wired: a wifi schedule has nothing to say.
	none(t, r.probe(t, "2026-10-08T01:00"))
	// Nowhere to be seen: some network has a schedule, its own is unknown.
	r.fdb = nil
	if got := only(t, r.probe(t, "")); got.Type != "wifi_schedule" || got.Status != "unknown" || got.Reason != "network" {
		t.Errorf("absent client = %+v", got)
	}
	r.onWifi()
	none(t, r.probe(t, ""))
	if got := only(t, r.probe(t, "2026-10-08T01:00")); got.Network != "casa" || got.Until != "2026-10-08T06:00" || got.Status != "active" {
		t.Errorf("wifi client = %+v", got)
	}
}

func TestRestrictionsPortRules(t *testing.T) {
	r := newRestrictionRig(t)
	r.write(t, "rate.conf", "lan2=10,25\nlan3=1,1\n")
	got := only(t, r.probe(t, ""))
	// Ingress is what the client uploads.
	if got.Type != "port_limit" || got.Port != "lan2" || got.UpKbps != 100000 || got.DownKbps != 250000 || got.Status != "active" {
		t.Errorf("port limit = %+v", got)
	}
	setForTest(t, &restrictionsHWFlows, func() bool { return true })
	if got = only(t, r.probe(t, "")); got.Status != "unknown" || got.Reason != "offload" {
		t.Errorf("offloaded = %+v", got)
	}
	r.fdb = map[string][]string{"lan2": {restrictedMAC}, "lan3": {restrictedMAC}}
	if got = only(t, r.probe(t, "")); got.Status != "unknown" || got.Reason != "port" {
		t.Errorf("client on two ports = %+v", got)
	}
	r.onWifi()
	none(t, r.probe(t, ""))
}

func TestRestrictionsMACLists(t *testing.T) {
	const other = "aa:bb:cc:00:00:99"
	list := func(port, mode, mac, extra string) string {
		return `[{"port":"` + port + `","mode":"` + mode + `","macs":["` + strings.ToUpper(mac) + `"]` + extra + `}]`
	}
	r := newRestrictionRig(t)
	for name, tc := range map[string]struct {
		file   string
		blocks bool
	}{
		"denied":                {list("lan2", "deny", restrictedMAC, ""), true},
		"another device denied": {list("lan2", "deny", other, ""), false},
		"denied elsewhere":      {list("lan3", "deny", restrictedMAC, ""), false},
		"allowed":               {list("lan2", "allow", restrictedMAC, `,"confirmed":true`), false},
		"not allowed":           {list("lan2", "allow", other, `,"confirmed":true`), true},
		"allow list pending":    {list("lan2", "allow", other, ""), false},
		"no valid address":      {list("lan2", "allow", "zz", `,"confirmed":true`), false},
		"not a LAN port":        {list("wan", "deny", restrictedMAC, ""), false},
	} {
		r.write(t, "mac-acl.json", tc.file)
		res := r.probe(t, "")
		if !tc.blocks {
			if len(res.Restrictions) != 0 {
				t.Errorf("%s: %+v", name, res.Restrictions)
			}
			continue
		}
		if got := only(t, res); got.Type != "mac_acl" || got.Effect != "block" || got.Status != "active" || got.Port != "lan2" || got.Page != "ports" {
			t.Errorf("%s: %+v", name, got)
		}
	}

	r.write(t, "mac-acl.json", list("lan2", "deny", restrictedMAC, ""))
	// The bridge never learns a device whose frames are dropped.
	r.fdb = nil
	if got := only(t, r.probe(t, "")); got.Status != "unknown" || got.Reason != "port" || got.Port != "lan2" {
		t.Errorf("port not known: %+v", got)
	}
	r.write(t, "mac-acl.json", list("wan", "deny", restrictedMAC, ""))
	none(t, r.probe(t, ""))
	r.write(t, "mac-acl.json", list("lan2", "deny", restrictedMAC, ""))
	setForTest(t, &netdevExistsFn, func(string) bool { return false })
	none(t, r.probe(t, ""))
	setForTest(t, &netdevExistsFn, func(string) bool { return true })
	r.onWifi()
	none(t, r.probe(t, ""))
}

func TestRestrictionsClientLimit(t *testing.T) {
	r := newRestrictionRig(t)
	r.write(t, "client-limits.json", `[{"mac":"`+restrictedMAC+`","ip":"192.168.1.50","down":20}]`)
	if got := only(t, r.probe(t, "")); got.Type != "client_limit" || got.DownKbps != 20000 || got.UpKbps != 0 || got.Status != "active" {
		t.Errorf("limit = %+v", got)
	}
	// Enforced by address: the entry of the device that had this one before
	// slows this client down, and its own entry with an old address does not.
	r.write(t, "client-limits.json", `[{"mac":"aa:bb:cc:00:00:99","ip":"192.168.1.50","up":5}]`)
	if got := only(t, r.probe(t, "")); got.UpKbps != 5000 || got.Status != "active" {
		t.Errorf("inherited address = %+v", got)
	}
	r.write(t, "client-limits.json", `[{"mac":"`+restrictedMAC+`","ip":"192.168.1.77","down":20}]`)
	if got := only(t, r.probe(t, "")); got.Status != "unknown" || got.Reason != "address" {
		t.Errorf("old address = %+v", got)
	}
	r.write(t, "client-limits.json", `[{"mac":"`+restrictedMAC+`","ip":"","down":20}]`)
	none(t, r.probe(t, ""))
	r.write(t, "client-limits.json", `[{"mac":"`+restrictedMAC+`","ip":"192.168.1.50","down":20}]`)
	setForTest(t, &tcReady, func() bool { return false })
	none(t, r.probe(t, ""))
}

// A source that cannot be read must never look like "nothing".
func TestRestrictionsReadErrors(t *testing.T) {
	for file, typ := range map[string]string{
		"parental.json":      "parental",
		"quotas.json":        "quota",
		"client-limits.json": "client_limit",
		"mac-acl.json":       "mac_acl",
	} {
		r := newRestrictionRig(t)
		r.write(t, file, "{broken")
		if got := only(t, r.probe(t, "")); got.Type != typ || got.Status != "unknown" || got.Reason != "read_error" {
			t.Errorf("%s: %+v", file, got)
		}
	}
	r := newRestrictionRig(t)
	if err := os.Mkdir(filepath.Join(r.dir, "rate.conf"), 0o700); err != nil {
		t.Fatal(err)
	}
	if got := only(t, r.probe(t, "")); got.Type != "port_limit" || got.Reason != "read_error" {
		t.Errorf("rate.conf: %+v", got)
	}

	// Present but unreadable, not just malformed.
	r = newRestrictionRig(t)
	if err := os.Mkdir(filepath.Join(r.dir, "parental.json"), 0o700); err != nil {
		t.Fatal(err)
	}
	if got := only(t, r.probe(t, "")); got.Type != "parental" || got.Reason != "read_error" {
		t.Errorf("parental.json: %+v", got)
	}

	r = newRestrictionRig(t)
	r.onWifi()
	delete(r.uci, "netgrip")
	if got := only(t, r.probe(t, "")); got.Type != "wifi_schedule" || got.Reason != "read_error" {
		t.Errorf("netgrip package: %+v", got)
	}
	for _, pkg := range []string{"wireless", "firewall"} {
		r = newRestrictionRig(t)
		delete(r.uci, pkg)
		if got := only(t, r.probe(t, "")); got.Type != "manual_block" || got.Reason != "read_error" {
			t.Errorf("%s package: %+v", pkg, got)
		}
		// No such config at all is not a failure.
		if err := os.Remove(filepath.Join(r.dir, pkg)); err != nil {
			t.Fatal(err)
		}
		none(t, r.probe(t, ""))
	}
}

const (
	wifiBlockUCI = "wireless.radio0=wifi-device\nwireless.radio0.band='2g'\nwireless.default_radio0=wifi-iface\n" +
		"wireless.default_radio0.device='radio0'\nwireless.default_radio0.macfilter='deny'\n"
	wifiDeniedUCI  = "wireless.default_radio0.maclist='AA:BB:CC:00:00:01'\n"
	cableBlockUCI  = "firewall.netgrip_block_aabbcc000001=rule\nfirewall.netgrip_block_aabbcc000001.src_mac='" + restrictedMAC + "'\n"
	cableSwitchOff = "firewall.netgrip_block_aabbcc000001.enabled='0'\n"
)

func TestRestrictionsSuspended(t *testing.T) {
	r := newRestrictionRig(t)
	r.write(t, "parental.json", `{"`+restrictedMAC+`":{"enabled":true,"days":[3],"start":"11:00","end":"13:00"}}`)
	r.write(t, "quotas.json", `{"`+restrictedMAC+`":{"ip":"192.168.1.50","period":"monthly","limit":10,"action":"throttle","throttle_kbps":512}}`)
	r.write(t, "quota-state.json", `{"`+restrictedMAC+`":{"period_key":"2026-10","used":20,"throttled":true}}`)
	r.write(t, "client-limits.json", `[{"mac":"`+restrictedMAC+`","ip":"192.168.1.50","down":20}]`)
	r.write(t, "rate.conf", "lan2=10,25\n")
	r.write(t, "mac-acl.json", `[{"port":"lan2","mode":"deny","macs":["`+restrictedMAC+`"]}]`)

	statuses := func(at string) map[string]string {
		out := map[string]string{}
		for _, e := range r.probe(t, at).Restrictions {
			out[e.Type] = e.Status
		}
		return out
	}
	types := []string{"parental", "mac_acl", "quota", "client_limit", "port_limit"}
	if res := r.probe(t, ""); res.Suspended {
		t.Error("suspended without a marker")
	}
	got := statuses("")
	for _, typ := range types {
		if got[typ] != "active" {
			t.Errorf("before: %s = %q", typ, got[typ])
		}
	}

	r.write(t, "suspended", "")
	if res := r.probe(t, ""); !res.Suspended {
		t.Error("the suspension is not reported")
	}
	// Now and at any other time: nothing here comes back by itself.
	for _, at := range []string{"", "2026-10-14T12:00"} {
		got = statuses(at)
		for _, typ := range types {
			if got[typ] != "suspended" {
				t.Errorf("suspended, at %q: %s = %q", at, typ, got[typ])
			}
		}
	}
}

func TestRestrictionsSuspendedKeepsWifiSchedule(t *testing.T) {
	r := newRestrictionRig(t)
	r.onWifi()
	r.uci["netgrip"] = "netgrip.wifisec_default_radio0=wifisched\nnetgrip.wifisec_default_radio0.enabled='1'\nnetgrip.wifisec_default_radio0.start='11:00'\nnetgrip.wifisec_default_radio0.end='13:00'\nnetgrip.wifisec_default_radio0.days='3'\n"
	r.write(t, "suspended", "")
	if got := only(t, r.probe(t, "")); got.Type != "wifi_schedule" || got.Status != "active" {
		t.Errorf("wifi schedule = %+v", got)
	}
}

func TestRestrictionsSuspendedManualBlocks(t *testing.T) {
	const liftedWifi = `{"wifi":[{"section":"default_radio0","mac":"AA:BB:CC:00:00:01"}]}`
	const liftedCable = `{"cable":["netgrip_block_aabbcc000001"]}`
	for _, tc := range []struct {
		name, wireless, firewall, lifted, ledger string
		suspended                                bool
		want                                     string // "" is no entry
	}{
		{name: "wifi lifted", wireless: wifiBlockUCI, lifted: liftedWifi, suspended: true, want: "suspended"},
		{name: "wifi entry the suspension keeps", wireless: wifiBlockUCI + wifiDeniedUCI, suspended: true, want: "active"},
		{name: "wifi lifted from the scheduler", wireless: wifiBlockUCI, lifted: liftedWifi, ledger: `{"` + restrictedMAC + `":true}`, suspended: true},
		{name: "wifi record left by a failed resume", wireless: wifiBlockUCI, lifted: liftedWifi},
		{name: "cable lifted", firewall: cableBlockUCI + cableSwitchOff, lifted: liftedCable, suspended: true, want: "suspended"},
		{name: "cable not lifted", firewall: cableBlockUCI, suspended: true, want: "active"},
		{name: "cable switched off by hand", firewall: cableBlockUCI + cableSwitchOff},
		{name: "cable switched off by hand, suspended", firewall: cableBlockUCI + cableSwitchOff, suspended: true},
		{name: "unreadable record", lifted: "{broken", suspended: true, want: "unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRestrictionRig(t)
			r.uci["wireless"], r.uci["firewall"] = tc.wireless, tc.firewall
			for name, content := range map[string]string{"lifted-blocks.json": tc.lifted, "parental-applied.json": tc.ledger} {
				if content != "" {
					r.write(t, name, content)
				}
			}
			if tc.suspended {
				r.write(t, "suspended", "")
			}
			res := r.probe(t, "")
			if tc.want == "" {
				none(t, res)
				return
			}
			if got := only(t, res); got.Type != "manual_block" || got.Status != tc.want {
				t.Errorf("got %+v, want %s", got, tc.want)
			}
		})
	}
}
