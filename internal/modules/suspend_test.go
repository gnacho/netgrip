package modules

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

const (
	panelMAC    = "aa:aa:aa:aa:aa:01"
	luciMAC     = "aa:aa:aa:aa:aa:02"
	parentalMAC = "aa:aa:aa:aa:aa:03"
)

const suspendWireless = `wireless.radio0=wifi-device
wireless.radio0.band='2g'
wireless.wifi0=wifi-iface
wireless.wifi0.device='radio0'
wireless.wifi0.mode='ap'
wireless.wifi0.macfilter='deny'
wireless.wifi0.maclist='` + luciMAC + `' '` + panelMAC + `' '` + parentalMAC + `'
`

// tcOurs is what the LAN bridge and a limited port print with our rules on.
const (
	tcBridgeOurs = "qdisc htb 1: root refcnt 2 r2q 10 default 0x9999 direct_packets_stat 0\n" +
		"qdisc ingress ffff: parent ffff:fff1 ----------------\n"
	tcPortOurs = "qdisc tbf 1: root refcnt 2 rate 100Mbit burst 32Kb lat 100ms\n" +
		"qdisc clsact ffff: parent ffff:fff1\n"
)

// suspendEnv is a router with one restriction of each kind saved and applied,
// next to things NetGrip did not put there. nft, tc and wifi are fakes on PATH
// that keep their state in files.
type suspendEnv struct {
	t        *testing.T
	dir      string // tool state
	conf     string // uci configs and module files
	firewall func() string
}

func newSuspendEnv(t *testing.T) *suspendEnv {
	t.Helper()
	block, pause := wiredWriters[0], wiredWriters[1]
	firewall, _ := fakeWiredFirewall(t, wiredOtherRule+block.inputRule()+block.forwardRule()+pause.inputRule(), "")
	e := &suspendEnv{t: t, dir: t.TempDir(), conf: filepath.Dir(parentalPath), firewall: firewall}
	head := "#!/bin/sh\nd='" + e.dir + "'\n"
	fail := `[ -f "$d/fail" ] && grep -qxF -- "$(basename "$0") $*" "$d/fail" && { echo 'I/O error' >&2; exit 1; }
echo "$*" >> "$d/$(basename "$0").log"
`
	for name, body := range map[string]string{
		"nft": `case "$1 $2" in
"list table") [ -f "$d/table.$3.$4" ] || { echo 'Error: No such file or directory' >&2; exit 1; } ;;
"delete table") rm "$d/table.$3.$4" 2>/dev/null || { echo 'Error: No such file or directory' >&2; exit 1; } ;;
"-j list") [ -f "$d/table.$4.$5" ] || exit 1
	cat "$d/nft.json" ;;
-f*) cat "$2" | while read -r a b c _; do [ "$a" = table ] && : > "$d/table.$b.$c"; done; : ;;
esac
`,
		"tc": `case "$1 $2" in
"qdisc show") cat "$d/tc.$4" 2>/dev/null || { echo "Cannot find device \"$4\""; exit 1; } ;;
"filter show") cat "$d/filters.$4" 2>/dev/null; : ;;
"qdisc del")
	case $5 in root) pat=' root ' ;; ingress) pat='qdisc ingress' ;; *) exit 0 ;; esac
	grep -q "$pat" "$d/tc.$4" || { echo 'Error: Invalid handle.'; exit 2; }
	grep -v "$pat" "$d/tc.$4" > "$d/tmp"; mv "$d/tmp" "$d/tc.$4"
	[ "$5" != root ] || echo 'qdisc noqueue 0: root refcnt 2' >> "$d/tc.$4" ;;
"filter del")
	for p; do :; done
	grep -v "pref $p " "$d/filters.$4" > "$d/tmp"; mv "$d/tmp" "$d/filters.$4" ;;
esac
`,
		"wifi": "",
		// The rest of PATH is the real one: no offset, and never a real hwclock.
		"date":    "exit 1\n",
		"hwclock": "",
		"ubus": `echo '{"interface":[{"interface":"wan","up":true,"device":"eth1","l3_device":"eth1"}]}'
`,
	} {
		if err := os.WriteFile(filepath.Join(e.dir, name), []byte(head+fail+body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", e.dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	setForTest(t, &suspendMarkerPath, filepath.Join(e.conf, "suspended"))
	setForTest(t, &liftedBlocksPath, filepath.Join(e.conf, "lifted-blocks.json"))
	setForTest(t, &wifiBlocksPath, filepath.Join(e.conf, "wifi-blocks.json"))
	setForTest(t, &suspendLockPath, filepath.Join(e.conf, "lock"))
	setForTest(t, &suspendLockWait, 5*time.Second)
	setForTest(t, &clientLimitsPath, filepath.Join(e.conf, "client-limits.json"))
	setForTest(t, &rateConfPath, filepath.Join(e.conf, "rate.conf"))
	setForTest(t, &macAclPath, filepath.Join(e.conf, "mac-acl.json"))
	setForTest(t, &macACLPortsFn, func() map[string]bool { return map[string]bool{"lan1": true, "lan2": true, "lan3": true} })
	setForTest(t, &netdevExistsFn, func(string) bool { return true })
	setForTest(t, &quotaRulesFile, filepath.Join(e.conf, "quota.nft"))
	setForTest(t, &parentalNftPath, filepath.Join(e.conf, "parental.nft"))
	setForTest(t, &tcReady, func() bool { return true })
	setForTest(t, &lanBridgeFn, func() string { return "br-lan" })
	SetClientsSeamsForTest(t, ClientsSeams{
		QuotaConfigFile: filepath.Join(e.conf, "quota.json"),
		QuotaStateFile:  filepath.Join(e.conf, "quota-state.json"),
		RouterClock:     func() (time.Time, bool) { return time.Date(2026, 10, 7, 12, 0, 0, 0, time.UTC), true },
	})
	setForTest(t, &stormTcCheck, func() error { return nil })
	setForTest(t, &ratePortsFn, func() map[string]bool { return map[string]bool{"lan1": true, "lan3": true} })
	t.Setenv("NETGRIP_UBUS_NATIVE", "0")

	writeToolFile(t, e.conf, "network", "network.wan=interface\n")
	writeToolFile(t, e.conf, "wireless", suspendWireless)
	writeToolFile(t, e.conf, "wifi-blocks.json", `{"wifi0":["`+panelMAC+`"]}`)
	writeToolFile(t, e.conf, "parental-applied.json", `{"`+parentalMAC+`":true}`)
	if err := saveParentalRules(map[string]ParentalRule{
		parentalMAC: {MAC: parentalMAC, Paused: true}, wiredMAC: {MAC: wiredMAC, Paused: true},
	}); err != nil {
		t.Fatal(err)
	}
	writeToolFile(t, e.conf, "client-limits.json", `[{"mac":"`+panelMAC+`","ip":"192.168.1.50","down":10,"up":5}]`)
	writeToolFile(t, e.conf, "rate.conf", "lan1=10,20\n")
	writeToolFile(t, e.conf, "mac-acl.json", `[{"port":"lan2","mode":"deny","macs":["`+panelMAC+`"]}]`)
	writeToolFile(t, e.conf, "quota.json", `{"`+panelMAC+`":{"mac":"`+panelMAC+`","ip":"192.168.1.50","period":"daily","limit":110,"action":"throttle","throttle_kbps":64}}`)
	writeToolFile(t, e.conf, "quota-state.json", `{"`+panelMAC+`":{"period":"daily","period_key":"2026-10-07","ip":"192.168.1.50","used":100}}`)
	writeToolFile(t, e.dir, "nft.json", quotaCountersJSON(7, 5))
	for _, table := range []string{"inet.netgrip", "inet.netgrip_quota", "netdev.netgrip_acl", "bridge.netgrip_acl", "inet.fw4"} {
		writeToolFile(t, e.dir, "table."+table, "")
	}
	writeToolFile(t, e.conf, "parental.nft", "table inet netgrip {}\n")
	writeToolFile(t, e.dir, "tc.br-lan", tcBridgeOurs)
	writeToolFile(t, e.dir, "filters.br-lan", "filter protocol ip pref 20 u32 chain 0\n")
	writeToolFile(t, e.dir, "tc.lan1", tcPortOurs)
	writeToolFile(t, e.dir, "filters.lan1", "filter protocol all pref 1 matchall\nfilter protocol all pref 20 matchall\n")
	return e
}

func setForTest[T any](t *testing.T, p *T, v T) {
	t.Helper()
	old := *p
	*p = v
	t.Cleanup(func() { *p = old })
}

func (e *suspendEnv) read(dir, name string) string {
	b, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		return ""
	}
	return string(b)
}

func (e *suspendEnv) has(table string) bool {
	_, err := os.Stat(filepath.Join(e.dir, "table."+table))
	return err == nil
}

// saved is every file with configuration the user made.
func (e *suspendEnv) saved() string {
	var out string
	for _, f := range []string{"parental.json", "client-limits.json", "rate.conf", "mac-acl.json", "quota.json", "wifi-blocks.json"} {
		out += f + "\n" + e.read(e.conf, f) + "\n"
	}
	return out
}

func (e *suspendEnv) clearLogs() {
	for _, tool := range []string{"nft", "tc", "wifi"} {
		_ = os.Remove(filepath.Join(e.dir, tool+".log"))
	}
}

// changes is what was run that alters nft, tc or the radios.
func (e *suspendEnv) changes() []string {
	var out []string
	for _, tool := range []string{"nft", "tc", "wifi"} {
		for _, c := range toolLog(e.dir, tool) {
			if !strings.Contains(c, "show") && !strings.Contains(c, "list ") {
				out = append(out, tool+" "+c)
			}
		}
	}
	return out
}

func (e *suspendEnv) wantLifted() {
	e.t.Helper()
	for _, table := range []string{"inet.netgrip", "inet.netgrip_quota", "netdev.netgrip_acl", "bridge.netgrip_acl"} {
		if e.has(table) {
			e.t.Errorf("table %s is loaded", table)
		}
	}
	if got := e.read(e.dir, "tc.br-lan"); strings.Contains(got, "htb") || strings.Contains(got, "ingress") {
		e.t.Errorf("the bridge still has:\n%s", got)
	}
	if got := e.read(e.dir, "tc.lan1"); strings.Contains(got, "tbf") {
		e.t.Errorf("lan1 still has:\n%s", got)
	}
	if got := e.read(e.conf, "wireless"); strings.Contains(got, panelMAC) || strings.Contains(got, parentalMAC) {
		e.t.Errorf("wifi still denies our clients:\n%s", got)
	}
	for _, s := range []string{"netgrip_block_001122334455", "netgrip_block_001122334455_fwd", "netgrip_parental_001122334455"} {
		if !strings.Contains(e.firewall(), "firewall."+s+".enabled='0'\n") {
			e.t.Errorf("%s is still on:\n%s", s, e.firewall())
		}
	}
}

func noFailures(t *testing.T, items []RestrictionItem) {
	t.Helper()
	for _, i := range items {
		if i.Status == "failed" {
			t.Errorf("%s %s failed: %s", i.Kind, i.Target, i.Detail)
		}
	}
}

func kinds(items []RestrictionItem, status string) map[string]int {
	out := map[string]int{}
	for _, i := range items {
		if i.Status == status {
			out[i.Kind]++
		}
	}
	return out
}

func TestSuspendLiftsOnlyWhatIsOurs(t *testing.T) {
	e := newSuspendEnv(t)
	saved := e.saved()

	items := SuspendRestrictions()

	noFailures(t, items)
	e.wantLifted()
	if !RestrictionsSuspended() {
		t.Error("there is no marker")
	}
	got := kinds(items, "lifted")
	for _, k := range []string{"parental", "quota", "client_limit", "port_rate", "mac_acl", "client_block"} {
		if got[k] == 0 {
			t.Errorf("nothing reported for %s: %+v", k, items)
		}
	}
	if e.saved() != saved {
		t.Errorf("the saved configuration changed:\n%s\nwas:\n%s", e.saved(), saved)
	}
	// Not ours.
	if !e.has("inet.fw4") {
		t.Error("the firewall table is gone")
	}
	if !strings.Contains(e.read(e.conf, "wireless"), luciMAC) || kinds(items, "kept")["client_block"] != 1 {
		t.Errorf("a wifi block without a record has to stay and be reported: %+v", items)
	}
	if !strings.Contains(e.firewall(), wiredOtherRule) || strings.Contains(e.firewall(), "firewall.other.enabled") {
		t.Errorf("an unrelated rule changed:\n%s", e.firewall())
	}
	if got := e.read(e.dir, "filters.lan1"); !strings.Contains(got, "pref 1 ") || strings.Contains(got, "pref 20 ") {
		t.Errorf("lan1 filters: %q, want only the storm one", got)
	}
	// The traffic only the dropped table knew about is kept.
	if used := loadQuotaState()[panelMAC].Used; used != 112 {
		t.Errorf("quota usage = %d, want 112", used)
	}
}

func TestSuspendLeavesForeignQueues(t *testing.T) {
	e := newSuspendEnv(t)
	foreign := map[string]string{
		"tc.br-lan":      "qdisc cake 1: root refcnt 2 bandwidth 100Mbit\nqdisc ingress ffff: parent ffff:fff1\n",
		"filters.br-lan": "filter protocol ip pref 5 u32 chain 0\n",
		"tc.lan1":        "qdisc htb 1: root refcnt 2 r2q 10 default 0x10\n",
		"filters.lan1":   "filter protocol all pref 10 matchall\n",
	}
	for f, body := range foreign {
		writeToolFile(t, e.dir, f, body)
	}
	noFailures(t, SuspendRestrictions())
	for f, body := range foreign {
		if got := e.read(e.dir, f); got != body {
			t.Errorf("%s = %q, want it untouched", f, got)
		}
	}
	for show, want := range map[string]bool{
		tcBridgeOurs: true,
		"qdisc htb 1: root refcnt 2 r2q 10 default 9999": true,
		"qdisc htb 1: root refcnt 2 r2q 10 default 0x10": false,
		"qdisc htb 8001: root refcnt 2 default 0x9999":   false,
		"qdisc fq_codel 0: parent 1:9999 limit 10240p":   false,
		"qdisc noqueue 0: root refcnt 2":                 false,
	} {
		if got := ourClientLimitRoot(show); got != want {
			t.Errorf("ourClientLimitRoot(%q) = %v", show, got)
		}
	}
}

func TestSuspendTwiceAndResumeRestoresExactly(t *testing.T) {
	e := newSuspendEnv(t)
	parentalTick() // settled: the pauses are on over wifi and cable
	firewall, wireless, saved := e.firewall(), e.read(e.conf, "wireless"), e.saved()

	noFailures(t, SuspendRestrictions())
	lifted := e.read(e.conf, "lifted-blocks.json")
	e.clearLogs()
	second := SuspendRestrictions()
	noFailures(t, second)
	if got := kinds(second, "lifted"); len(got) != 0 {
		t.Errorf("a second unlock lifted something again: %+v", second)
	}
	if got := e.changes(); len(got) != 0 {
		t.Errorf("a second unlock ran %q", got)
	}
	if got := e.read(e.conf, "lifted-blocks.json"); got != lifted {
		t.Errorf("a second unlock changed the record:\n%s\nwas:\n%s", got, lifted)
	}

	e.clearLogs()
	items := ResumeRestrictions()
	noFailures(t, items)
	if RestrictionsSuspended() {
		t.Error("the marker is still there")
	}
	if got := e.firewall(); got != firewall {
		t.Errorf("firewall:\n%s\nwas:\n%s", got, firewall)
	}
	if got := e.read(e.conf, "wireless"); got != wireless {
		t.Errorf("wireless:\n%s\nwas:\n%s", got, wireless)
	}
	for _, table := range []string{"inet.netgrip", "inet.netgrip_quota", "netdev.netgrip_acl"} {
		if !e.has(table) {
			t.Errorf("table %s did not come back", table)
		}
	}
	tc := strings.Join(toolLog(e.dir, "tc"), "\n")
	for _, want := range []string{"qdisc add dev br-lan root handle 1: htb", "qdisc add dev lan1 root handle 1: tbf", "dev lan1 ingress prio 20"} {
		if !strings.Contains(tc, want) {
			t.Errorf("tc did not run %q:\n%s", want, tc)
		}
	}
	if e.saved() != saved {
		t.Errorf("the saved configuration changed:\n%s\nwas:\n%s", e.saved(), saved)
	}
	if _, err := os.Stat(liftedBlocksPath); !os.IsNotExist(err) {
		t.Errorf("the record of lifted blocks is still there: %v", err)
	}
}

// Every path that applies a restriction, run while they are suspended: the
// configuration is saved where there is one, and nothing reaches the router.
func TestSuspendedPathsApplyNothing(t *testing.T) {
	const mac = "aa:aa:aa:aa:aa:09"
	for name, tc := range map[string]struct {
		run   func() error
		saved string // file that has to change, if any
	}{
		"parental tick": {run: func() error { parentalTick(); return nil }},
		"quota tick":    {run: func() error { quotaTick(); return nil }},
		"limits tick":   {run: func() error { clientLimitsTick(); return nil }},
		"quota at boot": {run: func() error { ApplyQuotaAtBoot(); return nil }},
		"limits at boot": {run: func() error {
			ApplyClientLimitsAtBoot()
			return nil
		}},
		"set parental": {saved: "parental.json", run: func() error {
			_, err := SetParentalRule(ParentalRule{MAC: mac, Paused: true, Days: []int{1}, Start: "21:00", End: "07:00"})
			return err
		}},
		"set quota": {saved: "quota.json", run: func() error {
			_, err := SetQuota(Quota{MAC: mac, IP: "192.168.1.60", Period: "daily", Limit: 5, Action: "notify"})
			return err
		}},
		"remove quota": {saved: "quota.json", run: func() error { _, err := RemoveQuota(panelMAC); return err }},
		"set limits": {saved: "client-limits.json", run: func() error {
			_, _, err := ApplyClientLimits([]clientLimit{{MAC: mac, IP: "192.168.1.60", Down: 3}})
			return err
		}},
		"acl at boot": {run: RestoreMACACL},
		"set acl": {saved: "mac-acl.json", run: func() error {
			return SetMACACL(MACACLSetRequest{Port: "lan3", Mode: "deny", MACs: []string{mac}})
		}},
		"set port rate": {saved: "rate.conf", run: func() error {
			return SetRateLimit(RateSetRequest{Port: "lan3", Ingress: 10, Egress: 10})
		}},
		"remove port rate": {saved: "rate.conf", run: func() error { return SetRateLimit(RateSetRequest{Port: "lan1"}) }},
		"block wifi": {saved: "wifi-blocks.json", run: func() error {
			_, _, err := SetClientBlocked(mac, "wifi", "", true)
			return err
		}},
		"resync after a restore": {run: func() error { EnforceSuspension(); return nil }},
	} {
		t.Run(name, func(t *testing.T) {
			e := newSuspendEnv(t)
			if !hasWan() || !hasUplink() || !tcInstalled() {
				t.Fatal("not a gateway: the paths under test would return early")
			}
			noFailures(t, SuspendRestrictions())
			before := map[string]string{}
			for _, f := range []string{"parental.json", "quota.json", "client-limits.json", "rate.conf", "mac-acl.json", "wifi-blocks.json"} {
				before[f] = e.read(e.conf, f)
			}
			firewall, wireless := e.firewall(), e.read(e.conf, "wireless")
			e.clearLogs()

			if err := tc.run(); err != nil {
				t.Fatal(err)
			}

			if got := e.changes(); len(got) != 0 {
				t.Errorf("applied while suspended: %q", got)
			}
			if e.firewall() != firewall || e.read(e.conf, "wireless") != wireless {
				t.Errorf("uci changed while suspended:\n%s\n%s", e.firewall(), e.read(e.conf, "wireless"))
			}
			for f, old := range before {
				if changed := e.read(e.conf, f) != old; changed != (f == tc.saved) {
					t.Errorf("%s changed = %v", f, changed)
				}
			}
		})
	}
}

func TestSuspendedBlocksArriveWithTheResume(t *testing.T) {
	const mac = "aa:aa:aa:aa:aa:09"
	e := newSuspendEnv(t)
	noFailures(t, SuspendRestrictions())
	for _, typ := range []string{"wifi", "cable"} {
		if _, _, err := SetClientBlocked(mac, typ, "", true); err != nil {
			t.Fatalf("%s: %v", typ, err)
		}
	}
	// And one removed meanwhile, which must not come back.
	if _, _, err := SetClientBlocked(panelMAC, "wifi", "", false); err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(e.firewall(), "firewall.netgrip_block_aaaaaaaaaa09"); got == 0 {
		t.Error("the wired block was not saved")
	}
	if !strings.Contains(e.firewall(), "firewall.netgrip_block_aaaaaaaaaa09_fwd.enabled='0'") {
		t.Errorf("the wired block is on:\n%s", e.firewall())
	}
	listed := false
	for _, b := range BlockedClients() {
		listed = listed || b.MAC == mac
	}
	if !listed {
		t.Error("a block saved while suspended is not listed, so it cannot be removed")
	}

	noFailures(t, ResumeRestrictions())
	wireless := e.read(e.conf, "wireless")
	if !strings.Contains(wireless, mac) || strings.Contains(wireless, panelMAC) {
		t.Errorf("after the resume:\n%s", wireless)
	}
	if strings.Contains(e.firewall(), ".enabled=") {
		t.Errorf("a wired block is still off:\n%s", e.firewall())
	}
}

func TestSuspendPartialFailure(t *testing.T) {
	e := newSuspendEnv(t)
	writeToolFile(t, e.dir, "fail", "nft delete table inet netgrip_quota\n")

	items := SuspendRestrictions()

	if got := kinds(items, "failed"); !RestrictionsFailed(items) || len(got) != 1 || got["quota"] != 1 {
		t.Fatalf("failed items: %+v", items)
	}
	if e.has("inet.netgrip") || e.has("netdev.netgrip_acl") {
		t.Error("one failure stopped the rest")
	}
	_ = os.Remove(filepath.Join(e.dir, "fail"))
	noFailures(t, SuspendRestrictions())
	e.wantLifted()
}

func TestSuspendWithoutAMarkerIsAFailure(t *testing.T) {
	e := newSuspendEnv(t)
	writeToolFile(t, e.conf, "plain", "")
	suspendMarkerPath = filepath.Join(e.conf, "plain", "suspended")
	if items := SuspendRestrictions(); kinds(items, "failed")["state"] != 1 {
		t.Errorf("a marker that could not be written was not reported: %+v", items)
	}
}

// A failed resume keeps the record, so the next one can finish.
func TestResumePartialFailureCanBeRetried(t *testing.T) {
	e := newSuspendEnv(t)
	noFailures(t, SuspendRestrictions())
	writeToolFile(t, e.dir, "fail", "wifi reconf radio0\n")

	if items := ResumeRestrictions(); kinds(items, "failed")["client_block"] == 0 {
		t.Fatalf("the failure was not reported: %+v", items)
	}
	if !e.has("netdev.netgrip_acl") {
		t.Error("one failure stopped the rest")
	}
	_ = os.Remove(filepath.Join(e.dir, "fail"))
	noFailures(t, ResumeRestrictions())
	if got := e.read(e.conf, "wireless"); !strings.Contains(got, panelMAC) {
		t.Errorf("the wifi block was lost:\n%s", got)
	}
}

// An older boot service or a restored configuration brings rules back.
func TestEnforceSuspension(t *testing.T) {
	e := newSuspendEnv(t)
	EnforceSuspension()
	if !e.has("inet.netgrip") {
		t.Fatal("it lifted restrictions nobody suspended")
	}
	noFailures(t, SuspendRestrictions())
	writeToolFile(t, e.dir, "table.inet.netgrip", "")
	writeToolFile(t, e.conf, "wireless", suspendWireless)
	EnforceSuspension()
	e.wantLifted()
}

// The unlock runs in another process than the scheduler: it has to wait for a
// tick that had already decided to apply.
func TestSuspendWaitsForARunningTick(t *testing.T) {
	newSuspendEnv(t)
	release, suspended := beginRestriction()
	if suspended {
		t.Fatal("suspended from the start")
	}
	done := make(chan struct{})
	go func() { SuspendRestrictions(); close(done) }()
	select {
	case <-done:
		t.Fatal("it did not wait for the running tick")
	case <-time.After(300 * time.Millisecond):
	}
	if !RestrictionsSuspended() {
		t.Error("the marker has to be there while it waits")
	}
	release()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("it never finished")
	}
}

func TestSuspendReportsALockItCouldNotGet(t *testing.T) {
	newSuspendEnv(t)
	suspendLockWait = 100 * time.Millisecond
	release, ok := lockRestrictions(syscall.LOCK_SH)
	if !ok {
		t.Fatal("no lock")
	}
	defer release()
	if items := SuspendRestrictions(); kinds(items, "failed")["state"] != 1 {
		t.Errorf("items: %+v", items)
	}
}

// A block made in the panel is noted as ours, one that was there is not.
func TestWifiBlockOwnership(t *testing.T) {
	e := newSuspendEnv(t)
	const mac = "aa:aa:aa:aa:aa:09"
	for _, m := range []string{mac, luciMAC} {
		if _, _, err := SetClientBlocked(m, "wifi", "", true); err != nil {
			t.Fatal(err)
		}
	}
	owned := map[string][]string{}
	if err := json.Unmarshal([]byte(e.read(e.conf, "wifi-blocks.json")), &owned); err != nil {
		t.Fatal(err)
	}
	if !ownsWifiBlock(owned, "wifi0", mac) || ownsWifiBlock(owned, "wifi0", luciMAC) {
		t.Errorf("record: %v", owned)
	}
	if _, _, err := SetClientBlocked(mac, "wifi", "", false); err != nil {
		t.Fatal(err)
	}
	if ownsWifiBlock(loadWifiBlocks(), "wifi0", mac) {
		t.Error("an unblocked client is still noted")
	}
}

// The boot script runs before the panel, so it checks the marker by itself.
func TestRestoreRulesScriptHonoursTheMarker(t *testing.T) {
	script, err := os.ReadFile("selfupdate_helpers/netgrip-restore-rules")
	if err != nil {
		t.Fatal(err)
	}
	for _, suspended := range []bool{false, true} {
		e := newSuspendEnv(t)
		e.clearLogs()
		body := strings.ReplaceAll(string(script), "/etc/netgrip/restrictions-suspended", suspendMarkerPath)
		body = strings.ReplaceAll(body, "/etc/netgrip/", e.conf+"/")
		// Stands for the binary, which has its own tests for what it applies.
		writeToolFile(t, e.dir, "netgrip", "#!/bin/sh\necho \"$*\" >> '"+e.dir+"/netgrip.log'\n")
		if err := os.Chmod(filepath.Join(e.dir, "netgrip"), 0o755); err != nil {
			t.Fatal(err)
		}
		body = strings.ReplaceAll(body, "/usr/sbin/netgrip", filepath.Join(e.dir, "netgrip"))
		if suspended {
			writeToolFile(t, e.conf, "suspended", "")
		}
		out, err := exec.Command("sh", "-c", body).CombinedOutput()
		tc := strings.Join(toolLog(e.dir, "tc"), "\n")
		if applied := strings.Contains(tc, "tbf"); applied == suspended {
			t.Errorf("suspended=%v: port rate applied=%v (%v)\n%s\n%s", suspended, applied, err, tc, out)
		}
		calls := strings.Join(toolLog(e.dir, "netgrip"), "\n")
		for _, flag := range []string{"-restore-mac-acl", "-restore-client-limits"} {
			if applied := strings.Contains(calls, flag); applied == suspended {
				t.Errorf("suspended=%v: %s run=%v\n%s", suspended, flag, applied, out)
			}
		}
	}
}

// With the table still loaded (the unlock could not delete it) the quota tick
// has counters to read and a client over its limit: it must not throttle it.
func TestSuspendedQuotaTickDoesNotThrottle(t *testing.T) {
	e := newSuspendEnv(t)
	noFailures(t, SuspendRestrictions())
	writeToolFile(t, e.dir, "table.inet.netgrip_quota", "")
	e.clearLogs()
	quotaTick()
	if got := e.changes(); len(got) != 0 {
		t.Errorf("applied while suspended: %q", got)
	}
	if loadQuotaState()[panelMAC].Throttled {
		t.Error("the client was marked as throttled")
	}
}
