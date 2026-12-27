package modules

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gnacho/netgrip/internal/ubus"
)

// fakeRouterTools leaves shell fakes of uci, nft, ubus and wifi alone on PATH,
// so a scheduler tick runs end to end without a router. Each fake appends its
// arguments to <tool>.log in the returned directory. uci answers `-q get` from
// uci.db (the last line for a key wins, and `set` appends to it) and `show
// <pkg>` from show.<pkg>; nft prints nft.json for `-j`; ubus prints
// ubus.<object>.json, or an empty object when there is none.
func fakeRouterTools(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	cat := `while IFS= read -r l; do printf '%s\n' "$l"; done < `
	head := "#!/bin/sh\nd='" + dir + "'\n"
	tools := map[string]string{
		"uci": head + `echo "$*" >> "$d/uci.log"
case "$1" in
show)
	[ -f "$d/show.$2" ] || exit 1
	` + cat + `"$d/show.$2"
	exit 0 ;;
export) echo "package $2"; exit 0 ;;
set) echo "$2" >> "$d/uci.db"; exit 0 ;;
esac
[ "$1 $2" = "-q get" ] || exit 0
[ -f "$d/uci.db" ] || exit 1
rc=1
while IFS='=' read -r k v; do
	[ "$k" = "$3" ] && { val=$v; rc=0; }
done < "$d/uci.db"
[ $rc = 0 ] && echo "$val"
exit $rc
`,
		"nft": head + `echo "$*" >> "$d/nft.log"
[ "$1" = -j ] || exit 0
` + cat + `"$d/nft.json"
`,
		"ubus": head + `echo "$*" >> "$d/ubus.log"
[ -f "$d/ubus.$2.json" ] || { echo '{}'; exit 0; }
` + cat + `"$d/ubus.$2.json"
`,
		"wifi": head + `echo "$*" >> "$d/wifi.log"
`,
	}
	for name, script := range tools {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
	t.Setenv("NETGRIP_UBUS_NATIVE", "0")
	return dir
}

func writeToolFile(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// toolLog returns what a fake was called with since the last clearToolLogs.
func toolLog(dir, tool string) []string {
	b, err := os.ReadFile(filepath.Join(dir, tool+".log"))
	if err != nil {
		return nil
	}
	return strings.Split(strings.TrimSpace(string(b)), "\n")
}

func clearToolLogs(dir string) {
	for _, tool := range []string{"uci", "nft", "ubus", "wifi"} {
		_ = os.Remove(filepath.Join(dir, tool+".log"))
	}
}

// testClock is the router clock a test drives through the RouterClock seam. A
// failed read hands back what routerLocalNow does on a router: the process
// clock, which is UTC there, and false.
type testClock struct {
	now time.Time
	ok  bool
}

func (c *testClock) read() (time.Time, bool) { return c.now, c.ok }

// The two instants where the process clock and the router clock disagree on
// the day and on the month: just after local midnight east of UTC, and the
// last evening of the month west of it.
var clockFallbackCases = []struct {
	name    string
	local   time.Time
	utc     time.Time
	daily   string
	monthly string
}{
	{
		name:  "UTC+2, half past midnight on the 1st",
		local: time.Date(2027, 8, 1, 0, 30, 0, 0, time.Local),
		utc:   time.Date(2027, 7, 31, 22, 30, 0, 0, time.UTC),
		daily: "2027-08-01", monthly: "2027-08",
	},
	{
		name:  "UTC-5, evening of the 31st",
		local: time.Date(2027, 7, 31, 20, 30, 0, 0, time.Local),
		utc:   time.Date(2027, 8, 1, 1, 30, 0, 0, time.UTC),
		daily: "2027-07-31", monthly: "2027-07",
	},
}

const (
	quotaDailyMAC   = "aa:bb:cc:dd:ee:01"
	quotaMonthlyMAC = "aa:bb:cc:dd:ee:02"
)

// quotaCountersJSON is `nft -j list table inet netgrip_quota` for the two
// test clients, with the same upload and download bytes on both.
func quotaCountersJSON(upload, download int64) string {
	var rules []string
	for _, ip := range []string{"192.168.1.50", "192.168.1.60"} {
		rules = append(rules,
			fmt.Sprintf(`{"rule":{"chain":"upload","expr":[{"match":{"left":{"payload":{"field":"saddr"}},"right":%q}},{"counter":{"bytes":%d}}]}}`, ip, upload),
			fmt.Sprintf(`{"rule":{"chain":"download","expr":[{"match":{"left":{"payload":{"field":"daddr"}},"right":%q}},{"counter":{"bytes":%d}}]}}`, ip, download))
	}
	return `{"nftables":[` + strings.Join(rules, ",") + "]}\n"
}

// setupQuotaTick prepares a gateway with one daily and one monthly quota whose
// saved usage belongs to the given period keys, and returns the tools dir and
// the clock the tick reads.
func setupQuotaTick(t *testing.T, daily, monthly string) (string, *testClock) {
	t.Helper()
	dir := fakeRouterTools(t)
	writeToolFile(t, dir, "ubus.network.interface.json",
		`{"interface":[{"interface":"wan","up":true,"device":"eth1","l3_device":"eth1"}]}`+"\n")
	writeToolFile(t, dir, "nft.json", quotaCountersJSON(1000, 2000))

	clock := &testClock{}
	state := t.TempDir()
	SetClientsSeamsForTest(t, ClientsSeams{
		RouterClock:     clock.read,
		QuotaConfigFile: filepath.Join(state, "quotas.json"),
		QuotaStateFile:  filepath.Join(state, "quota_state.json"),
	})
	if err := saveQuotaConfig(map[string]Quota{
		quotaDailyMAC:   {MAC: quotaDailyMAC, IP: "192.168.1.50", Period: "daily", Limit: 1 << 40, Action: "notify"},
		quotaMonthlyMAC: {MAC: quotaMonthlyMAC, IP: "192.168.1.60", Period: "monthly", Limit: 1 << 40, Action: "notify"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := saveQuotaState(map[string]*quotaStateEntry{
		quotaDailyMAC:   {Period: "daily", PeriodKey: daily, IP: "192.168.1.50", Used: 5_000_000, LastRx: 1000, LastTx: 2000},
		quotaMonthlyMAC: {Period: "monthly", PeriodKey: monthly, IP: "192.168.1.60", Used: 9_000_000, LastRx: 1000, LastTx: 2000},
	}); err != nil {
		t.Fatal(err)
	}
	if !hasWan() {
		t.Fatal("the fake ubus must make this a gateway, or the quota tick returns before reading the clock")
	}
	return dir, clock
}

func checkQuotaState(t *testing.T, when, daily, monthly string, dailyUsed, monthlyUsed int64) {
	t.Helper()
	state := loadQuotaState()
	for _, want := range []struct {
		mac, key string
		used     int64
	}{{quotaDailyMAC, daily, dailyUsed}, {quotaMonthlyMAC, monthly, monthlyUsed}} {
		e := state[want.mac]
		if e == nil {
			t.Errorf("%s: no saved state for %s", when, want.mac)
			continue
		}
		if e.PeriodKey != want.key || e.Used != want.used {
			t.Errorf("%s: %s saved as period %s with %d bytes used, want period %s with %d",
				when, want.mac, e.PeriodKey, e.Used, want.key, want.used)
		}
	}
}

// A clock read that failed is not a time: the quota tick derives the period
// key from it, and the process clock names another day (and month) near
// midnight, which opens a new period and zeroes the usage twice (#1611).
func TestQuotaTickSkipsWhenClockUnknown(t *testing.T) {
	for _, tc := range clockFallbackCases {
		t.Run(tc.name, func(t *testing.T) {
			dir, clock := setupQuotaTick(t, tc.daily, tc.monthly)

			clock.now, clock.ok = tc.local, true
			quotaTick()
			checkQuotaState(t, "with the clock read", tc.daily, tc.monthly, 5_000_000, 9_000_000)

			// 300 bytes up and 700 down go through while date is failing.
			writeToolFile(t, dir, "nft.json", quotaCountersJSON(1300, 2700))
			before, err := os.ReadFile(quotaStateFile)
			if err != nil {
				t.Fatal(err)
			}
			clearToolLogs(dir)
			clock.now, clock.ok = tc.utc, false
			quotaTick()
			checkQuotaState(t, "after a failed clock read", tc.daily, tc.monthly, 5_000_000, 9_000_000)
			if after, _ := os.ReadFile(quotaStateFile); !bytes.Equal(before, after) {
				t.Errorf("a tick without a clock rewrote %s", filepath.Base(quotaStateFile))
			}
			if calls := toolLog(dir, "nft"); len(calls) != 0 {
				t.Errorf("a tick without a clock must not fold the counters, nft was called: %q", calls)
			}

			// The next tick has a clock again: same period, and the traffic
			// that passed in between is counted once.
			clock.now, clock.ok = tc.local.Add(time.Minute), true
			quotaTick()
			checkQuotaState(t, "after the clock came back", tc.daily, tc.monthly, 5_001_000, 9_001_000)
		})
	}
}

const schedSection = "default_radio0"

// setupWifiSchedTick prepares one network that is switched off every night
// from 22:00 to 07:00. disabled is its current UCI state, and owned says the
// scheduler is the one that disabled it.
func setupWifiSchedTick(t *testing.T, disabled, owned bool) (string, *testClock) {
	t.Helper()
	dir := fakeRouterTools(t)
	writeToolFile(t, dir, "show.wireless", strings.Join([]string{
		"wireless.radio0=wifi-device",
		"wireless.radio0.band='5g'",
		"wireless." + schedSection + "=wifi-iface",
		"wireless." + schedSection + ".device='radio0'",
		"wireless." + schedSection + ".mode='ap'",
		"wireless." + schedSection + ".ssid='home'",
	}, "\n")+"\n")
	flag := "0"
	if disabled {
		flag = "1"
	}
	sched := wifiSchedUCIKey(schedSection)
	writeToolFile(t, dir, "uci.db", strings.Join([]string{
		"wireless." + schedSection + ".device=radio0",
		"wireless." + schedSection + ".disabled=" + flag,
		sched + "=wifisched",
		sched + ".enabled=1",
		sched + ".start=22:00",
		sched + ".end=07:00",
		sched + ".paused=0",
		sched + ".days=0 1 2 3 4 5 6",
	}, "\n")+"\n")

	oldLedger := wifiSchedAppliedPath
	wifiSchedAppliedPath = filepath.Join(t.TempDir(), "wifischedule-applied.json")
	t.Cleanup(func() { wifiSchedAppliedPath = oldLedger })
	if owned {
		if err := os.WriteFile(wifiSchedAppliedPath, []byte(`{"`+schedSection+`":true}`), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	clock := &testClock{}
	SetClientsSeamsForTest(t, ClientsSeams{RouterClock: clock.read})
	return dir, clock
}

// uciWrites keeps the calls that change configuration.
func uciWrites(calls []string) []string {
	var out []string
	for _, c := range calls {
		if strings.HasPrefix(c, "-q get ") || strings.HasPrefix(c, "show ") || strings.HasPrefix(c, "export ") {
			continue
		}
		out = append(out, c)
	}
	return out
}

func contains(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

// With the process clock taken as local time the window is read one or two
// hours off, so a failed read at its edge switches the network off after it
// should be back, or on while it should be off, and the next tick undoes it:
// two radio reconfigurations for nothing (#1611).
func TestWifiScheduleTickSkipsWhenClockUnknown(t *testing.T) {
	read := "-q get wireless." + schedSection + ".disabled"
	cases := []struct {
		name     string
		local    time.Time
		utc      time.Time
		disabled bool
		owned    bool
	}{
		{
			// 08:00 is outside the window, 06:00 is inside it.
			name:  "UTC+2 morning: the process clock is still inside the night window",
			local: time.Date(2027, 8, 2, 8, 0, 0, 0, time.Local),
			utc:   time.Date(2027, 8, 2, 6, 0, 0, 0, time.UTC),
		},
		{
			// 23:00 is inside the window, 21:00 is not yet.
			name:     "UTC+2 night: the process clock is not in the window yet",
			local:    time.Date(2027, 8, 2, 23, 0, 0, 0, time.Local),
			utc:      time.Date(2027, 8, 2, 21, 0, 0, 0, time.UTC),
			disabled: true, owned: true,
		},
		{
			// 18:30 is outside the window, 23:30 is inside it.
			name:  "UTC-5 evening: the process clock is already in the night window",
			local: time.Date(2027, 8, 2, 18, 30, 0, 0, time.Local),
			utc:   time.Date(2027, 8, 2, 23, 30, 0, 0, time.UTC),
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if off := wifiScheduleOffAt(tc.local, WifiSchedule{Enabled: true, Days: []int{0, 1, 2, 3, 4, 5, 6}, Start: "22:00", End: "07:00"}); off != tc.disabled {
				t.Fatalf("the case must start in the state the real time asks for (off=%v), or the first tick would act", off)
			}
			dir, clock := setupWifiSchedTick(t, tc.disabled, tc.owned)

			for _, step := range []struct {
				name string
				now  time.Time
				ok   bool
			}{
				{"with the clock read", tc.local, true},
				{"after a failed clock read", tc.utc, false},
				{"after the clock came back", tc.local.Add(time.Minute), true},
			} {
				clearToolLogs(dir)
				clock.now, clock.ok = step.now, step.ok
				wifiSchedTick()

				calls := toolLog(dir, "uci")
				if w := uciWrites(calls); len(w) != 0 {
					t.Errorf("%s: the network is in the state the schedule asks for, but the tick wrote %q", step.name, w)
				}
				if w := toolLog(dir, "wifi"); len(w) != 0 {
					t.Errorf("%s: the tick reconfigured the radio: wifi %q", step.name, w)
				}
				if step.ok && !contains(calls, read) {
					t.Errorf("%s: a tick with a clock must still reconcile, it never read the interface state: %q", step.name, calls)
				}
				if !step.ok && len(calls) != 0 {
					t.Errorf("%s: a tick without a clock must do nothing, uci was called: %q", step.name, calls)
				}
			}
		})
	}
}

// A router whose date never answers skips every tick. The log must say so,
// once per run of failures and not every 30 seconds.
func TestSchedulersLogAnUnreadableClockOncePerRun(t *testing.T) {
	var buf bytes.Buffer
	old := log.Writer()
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(old) })
	clockLines := func() int {
		n := 0
		for _, line := range strings.Split(buf.String(), "\n") {
			if strings.Contains(line, "clock") {
				n++
			}
		}
		return n
	}

	for _, sched := range []struct {
		name  string
		tick  func()
		setup func(t *testing.T) *testClock
	}{
		{"quota", quotaTick, func(t *testing.T) *testClock {
			_, clock := setupQuotaTick(t, "2027-08-01", "2027-08")
			return clock
		}},
		{"wifi schedule", wifiSchedTick, func(t *testing.T) *testClock {
			_, clock := setupWifiSchedTick(t, false, false)
			return clock
		}},
	} {
		t.Run(sched.name, func(t *testing.T) {
			clock := sched.setup(t)
			local := time.Date(2027, 8, 1, 12, 0, 0, 0, time.Local)

			clock.now, clock.ok = local, true
			sched.tick()
			buf.Reset()

			clock.now, clock.ok = local.UTC(), false
			for i := 0; i < 5; i++ {
				sched.tick()
			}
			if n := clockLines(); n != 1 {
				t.Errorf("5 ticks without a clock logged %d lines about it, want 1:\n%s", n, buf.String())
			}
			if !strings.Contains(buf.String(), sched.name) {
				t.Errorf("the line must name the scheduler that is skipping:\n%s", buf.String())
			}

			// A read that works ends the run; the next failure is news again.
			clock.now, clock.ok = local, true
			sched.tick()
			clock.now, clock.ok = local.UTC(), false
			sched.tick()
			sched.tick()
			if n := clockLines(); n != 2 {
				t.Errorf("a second run of failures logged %d lines in total, want 2:\n%s", n, buf.String())
			}
		})
	}
}

// The parental tick is deliberately not gated on the clock: the windows are
// enforced by nftables, and what is left for the daemon is the pause, which
// means "blocked now" whatever the time is. Skipping the tick would only
// delay it (#1611).
func TestParentalTickStillAppliesAPauseWhenClockUnknown(t *testing.T) {
	const mac = "aa:bb:cc:dd:ee:01"
	dir := fakeRouterTools(t)
	writeToolFile(t, dir, "show.wireless", strings.Join([]string{
		"wireless.radio0=wifi-device",
		"wireless.radio0.band='5g'",
		"wireless." + schedSection + "=wifi-iface",
		"wireless." + schedSection + ".device='radio0'",
		"wireless." + schedSection + ".mode='ap'",
	}, "\n")+"\n")
	writeToolFile(t, dir, "uci.db", "wireless."+schedSection+".device=radio0\n")

	state := t.TempDir()
	clock := &testClock{now: time.Date(2027, 7, 31, 22, 30, 0, 0, time.UTC), ok: false}
	SetClientsSeamsForTest(t, ClientsSeams{
		RouterClock:         clock.read,
		ParentalPath:        filepath.Join(state, "parental.json"),
		ParentalAppliedPath: filepath.Join(state, "parental-applied.json"),
	})
	t.Cleanup(SetParentalNftPathForTest(filepath.Join(state, "parental.nft")))
	ubus.SetBackendForTest(t, &fakeClientsBackend{})
	SetL2ClientsSeamsForTest(t, func() *L2Probe { return &L2Probe{Applicable: true} })
	InvalidateKey("ucishow|wireless")
	t.Cleanup(func() { InvalidateKey("ucishow|wireless") })

	if err := saveParentalRules(map[string]ParentalRule{
		mac: {MAC: mac, Enabled: true, Paused: true, Days: []int{1}, Start: "22:00", End: "07:00"},
	}); err != nil {
		t.Fatal(err)
	}

	parentalTick()

	want := "add_list wireless." + schedSection + ".maclist=" + mac
	if calls := toolLog(dir, "uci"); !contains(calls, want) {
		t.Errorf("the pause was not applied on a tick without a clock, uci never got %q:\n%s", want, strings.Join(calls, "\n"))
	}
	var ledger map[string]bool
	data, _ := os.ReadFile(parentalAppliedPath)
	_ = json.Unmarshal(data, &ledger)
	if !ledger[mac] {
		t.Errorf("the pause was not recorded as applied: ledger = %s", data)
	}
}

// What "the clock could not be read" covers: date missing, failing, hanging
// past the probe deadline, or answering something that is not the six numbers
// asked for. Every one of them is reported as false, never as a time.
func TestRouterLocalNowReportsAFailedDate(t *testing.T) {
	oldProbe := deadlineProbe
	deadlineProbe = 300 * time.Millisecond
	t.Cleanup(func() { deadlineProbe = oldProbe })

	for _, tc := range []struct {
		name   string
		script string
		ok     bool
	}{
		{"date answers", "#!/bin/sh\necho '2027 08 01 00 30 0'\n", true},
		{"date exits with an error", "#!/bin/sh\necho 'date: invalid date' >&2\nexit 1\n", false},
		{"date answers something else", "#!/bin/sh\necho 'Sun Aug  1 00:30:00 CEST 2027'\n", false},
		{"date hangs past the deadline", "#!/bin/sh\nexec /bin/sleep 30\n", false},
		{"no date on PATH", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bin := t.TempDir()
			if tc.script != "" {
				if err := os.WriteFile(filepath.Join(bin, "date"), []byte(tc.script), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			t.Setenv("PATH", bin)

			start := time.Now()
			got, ok := routerLocalNow()
			if ok != tc.ok {
				t.Fatalf("routerLocalNow() = %v, %v: want ok=%v", got, ok, tc.ok)
			}
			if elapsed := time.Since(start); elapsed > 8*time.Second {
				t.Errorf("the read took %s, the deadline did not cut date", elapsed)
			}
			if want := time.Date(2027, 8, 1, 0, 30, 0, 0, time.Local); ok && !got.Equal(want) {
				t.Errorf("routerLocalNow() = %v, want %v", got, want)
			}
		})
	}
}

// Saving a schedule without the router's clock keeps it for the ticker: the
// network is not switched off on UTC time (#1675).
func TestSetWifiScheduleWithoutAClock(t *testing.T) {
	for _, tc := range []struct {
		clockOK, paused, off bool
	}{
		{clockOK: true, off: true},
		{clockOK: false, off: false},
		{clockOK: false, paused: true, off: true}, // a pause needs no clock
	} {
		dir, clock := setupWifiSchedTick(t, false, false)
		clock.now, clock.ok = time.Date(2027, 8, 2, 23, 0, 0, 0, time.UTC), tc.clockOK
		db := filepath.Join(dir, "uci.db")
		f, err := os.OpenFile(db, os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = f.WriteString("wireless." + schedSection + "=wifi-iface\n")
		f.Close()
		_, _, err = SetWifiSchedule(WifiSchedule{Section: schedSection, Enabled: true, Paused: tc.paused,
			Days: []int{0, 1, 2, 3, 4, 5, 6}, Start: "22:00", End: "07:00"})
		if err != nil {
			t.Fatal(err)
		}
		log, _ := os.ReadFile(filepath.Join(dir, "uci.log"))
		if off := strings.Contains(string(log), "set wireless."+schedSection+".disabled=1"); off != tc.off {
			t.Errorf("clock ok=%v paused=%v: switched off=%v, want %v", tc.clockOK, tc.paused, off, tc.off)
		}
	}
}
