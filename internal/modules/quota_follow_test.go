package modules

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	quotaIPA = "192.168.1.50" // the daily quota of setupQuotaTick
	quotaIPB = "192.168.1.60" // the monthly one
	quotaIPC = "192.168.1.70"
	heirMAC  = "aa:bb:cc:dd:ee:09"
)

// quotaCountersByIP is `nft -j list table inet netgrip_quota` with the upload
// and download bytes of each address.
func quotaCountersByIP(counters map[string][2]int64) string {
	var rules []string
	for ip, c := range counters {
		rules = append(rules,
			fmt.Sprintf(`{"rule":{"chain":"upload","expr":[{"match":{"left":{"payload":{"field":"saddr"}},"right":%q}},{"counter":{"bytes":%d}}]}}`, ip, c[0]),
			fmt.Sprintf(`{"rule":{"chain":"download","expr":[{"match":{"left":{"payload":{"field":"daddr"}},"right":%q}},{"counter":{"bytes":%d}}]}}`, ip, c[1]))
	}
	return `{"nftables":[` + strings.Join(rules, ",") + "]}\n"
}

// quotaFollowEnv is setupQuotaTick with a lease file and a rules file. Both
// quotas start with counters at 1000 up and 2000 down, already folded.
type quotaFollowEnv struct {
	t   *testing.T
	dir string
}

func newQuotaFollowEnv(t *testing.T) *quotaFollowEnv {
	t.Helper()
	dir, clock := setupQuotaTick(t, "2027-08-10", "2027-08")
	clock.now, clock.ok = time.Date(2027, 8, 10, 12, 0, 0, 0, time.UTC), true
	setForTest(t, &quotaRulesFile, filepath.Join(dir, "quota.nft"))
	setForTest(t, &leasesFilePath, filepath.Join(dir, "dhcp.leases"))
	return &quotaFollowEnv{t: t, dir: dir}
}

// leases writes the lease file from "expiry mac ip" rows.
func (e *quotaFollowEnv) leases(rows ...string) {
	e.t.Helper()
	var b strings.Builder
	for _, r := range rows {
		b.WriteString(r + " device *\n")
	}
	writeToolFile(e.t, e.dir, "dhcp.leases", b.String())
}

func (e *quotaFollowEnv) counters(c map[string][2]int64) {
	e.t.Helper()
	writeToolFile(e.t, e.dir, "nft.json", quotaCountersByIP(c))
}

// tick runs one cycle and reports whether it loaded the table again.
func (e *quotaFollowEnv) tick() (reloaded bool) {
	e.t.Helper()
	clearToolLogs(e.dir)
	quotaTick()
	return strings.Contains(strings.Join(toolLog(e.dir, "nft"), "\n"), "-f ")
}

func (e *quotaFollowEnv) rules() string {
	b, _ := os.ReadFile(quotaRulesFile)
	return string(b)
}

func (e *quotaFollowEnv) wantUsed(when string, daily, monthly int64) {
	e.t.Helper()
	checkQuotaState(e.t, when, "2027-08-10", "2027-08", daily, monthly)
}

func lease(expiry int, mac, ip string) string { return fmt.Sprintf("%d %s %s", expiry, mac, ip) }

// The device gets another address: the traffic up to the change is kept, the
// rules count the new address, and the change is saved for the next boot.
func TestQuotaFollowsTheLease(t *testing.T) {
	e := newQuotaFollowEnv(t)
	e.leases(lease(2000, quotaDailyMAC, quotaIPC), lease(2000, heirMAC, quotaIPA))
	e.counters(map[string][2]int64{quotaIPA: {1100, 2200}, quotaIPB: {1000, 2000}})
	if !e.tick() {
		t.Error("the table was not loaded with the new address")
	}
	e.wantUsed("after the change", 5_000_300, 9_000_000)
	if r := e.rules(); !strings.Contains(r, "ip saddr "+quotaIPC+" counter") || strings.Contains(r, quotaIPA+" ") {
		t.Errorf("rules must count %s and not %s:\n%s", quotaIPC, quotaIPA, r)
	}
	if ip := loadQuotaConfig()[quotaDailyMAC].IP; ip != quotaIPC {
		t.Errorf("saved address = %q, want %s", ip, quotaIPC)
	}

	e.counters(map[string][2]int64{quotaIPC: {10, 20}, quotaIPB: {0, 0}})
	if e.tick() {
		t.Error("the table was loaded again with no lease change")
	}
	e.wantUsed("counting the new address", 5_000_330, 9_000_000)
}

// Two devices swap addresses: each keeps its own numbers, before and after.
func TestQuotaSwappedAddressesKeepTheirUsage(t *testing.T) {
	e := newQuotaFollowEnv(t)
	e.leases(lease(2000, quotaDailyMAC, quotaIPB), lease(2000, quotaMonthlyMAC, quotaIPA))
	e.counters(map[string][2]int64{quotaIPA: {1001, 2000}, quotaIPB: {1000, 2500}})
	if !e.tick() {
		t.Error("the table was not loaded with the new addresses")
	}
	e.wantUsed("after the swap", 5_000_001, 9_000_500)

	e.counters(map[string][2]int64{quotaIPA: {7, 0}, quotaIPB: {40, 0}})
	e.tick()
	e.wantUsed("counting after the swap", 5_000_041, 9_000_507)
}

// Saving a quota again from the panel already brings the new address: what the
// old one had pending is still the device's, not whatever the new one shows.
func TestSetQuotaWithAnotherAddressKeepsUsage(t *testing.T) {
	e := newQuotaFollowEnv(t)
	e.leases(lease(2000, quotaDailyMAC, quotaIPB), lease(2000, quotaMonthlyMAC, quotaIPA))
	e.counters(map[string][2]int64{quotaIPA: {1001, 2000}, quotaIPB: {9000, 9000}})
	if _, err := SetQuota(Quota{MAC: quotaDailyMAC, IP: quotaIPB, Period: "daily", Limit: 1 << 40, Action: "notify"}); err != nil {
		t.Fatal(err)
	}
	if used := loadQuotaState()[quotaDailyMAC].Used; used != 5_000_001 {
		t.Errorf("used = %d, want 5000001", used)
	}
}

// No lease for the device, or no lease file at all (a reboot empties it): the
// last known address stays and nothing is loaded again.
func TestQuotaWithoutLeaseKeepsTheAddress(t *testing.T) {
	for name, rows := range map[string][]string{
		"no lease of its own": {lease(2000, heirMAC, quotaIPC)},
		"same address":        {lease(2000, strings.ToUpper(quotaDailyMAC), quotaIPA)},
		"no file":             nil,
	} {
		t.Run(name, func(t *testing.T) {
			e := newQuotaFollowEnv(t)
			if rows != nil {
				e.leases(rows...)
			}
			e.counters(map[string][2]int64{quotaIPA: {1100, 2000}, quotaIPB: {1000, 2000}})
			before, _ := os.ReadFile(quotaConfigFile)
			if e.tick() {
				t.Error("the table was loaded again with no lease change")
			}
			e.wantUsed("after the tick", 5_000_100, 9_000_000)
			if after, _ := os.ReadFile(quotaConfigFile); string(after) != string(before) {
				t.Errorf("the configuration was rewritten:\n%s", after)
			}
		})
	}
}

// The device is away and somebody else holds its old address: the newcomer is
// neither counted nor slowed down, also after a reboot with no leases yet. The
// quota comes back with its usage when the device does.
func TestQuotaDoesNotApplyToTheNextHolder(t *testing.T) {
	e := newQuotaFollowEnv(t)
	quotas, state := loadQuotaConfig(), loadQuotaState()
	q := quotas[quotaDailyMAC]
	q.Action, q.ThrottleKbps, q.Limit = "throttle", 512, 1000
	quotas[quotaDailyMAC] = q
	state[quotaDailyMAC].Throttled = true
	if err := saveQuotaConfig(quotas); err != nil {
		t.Fatal(err)
	}
	if err := saveQuotaState(state); err != nil {
		t.Fatal(err)
	}

	e.leases(lease(2000, heirMAC, quotaIPA))
	e.tick()
	if r := e.rules(); r == "" || strings.Contains(r, quotaIPA+" ") || strings.Contains(r, "addr  ") {
		t.Errorf("the rules still hold the address of another device:\n%s", r)
	}
	e.counters(map[string][2]int64{quotaIPB: {0, 0}})
	if e.tick() {
		t.Error("the table was loaded again with no lease change")
	}
	e.wantUsed("while away", 5_000_000, 9_000_000)

	e.leases()
	writeToolFile(t, e.dir, "quota.nft", "")
	ApplyQuotaAtBoot()
	if r := e.rules(); r == "" || strings.Contains(r, quotaIPA+" ") {
		t.Errorf("the rules after a reboot hold the address of another device:\n%s", r)
	}
	if e.tick() {
		t.Error("the first tick after a reboot loaded the table again")
	}

	e.leases(lease(2000, quotaDailyMAC, quotaIPC), lease(2000, heirMAC, quotaIPA))
	e.tick()
	if r := e.rules(); !strings.Contains(r, "ip saddr "+quotaIPC+" limit rate") || strings.Contains(r, quotaIPA+" ") {
		t.Errorf("the quota did not come back with the device:\n%s", r)
	}
	e.wantUsed("back", 5_000_000, 9_000_000)
}

// Saving the quota is the operator saying where the device is: it counts there
// again even if the address had been given up.
func TestSetQuotaTakesTheAddressBack(t *testing.T) {
	e := newQuotaFollowEnv(t)
	e.leases(lease(2000, heirMAC, quotaIPA))
	e.tick()
	e.leases()
	if _, err := SetQuota(Quota{MAC: quotaDailyMAC, IP: quotaIPA, Period: "daily", Limit: 1 << 40, Action: "notify"}); err != nil {
		t.Fatal(err)
	}
	if r := e.rules(); !strings.Contains(r, "ip saddr "+quotaIPA+" counter") {
		t.Errorf("the saved address is not counted:\n%s", r)
	}
}

// One MAC can hold several leases (another client id, a second system on the
// same machine). The one renewed last is where the device is.
func TestQuotaFollowsTheNewestLease(t *testing.T) {
	for name, tc := range map[string]struct {
		rows []string
		want string
	}{
		"newest last":        {[]string{lease(1000, quotaDailyMAC, quotaIPA), lease(2000, quotaDailyMAC, quotaIPC)}, quotaIPC},
		"newest first":       {[]string{lease(2000, quotaDailyMAC, quotaIPC), lease(1000, quotaDailyMAC, quotaIPA)}, quotaIPC},
		"a tie stays":        {[]string{lease(2000, quotaDailyMAC, quotaIPC), lease(2000, quotaDailyMAC, quotaIPA)}, quotaIPA},
		"never expires":      {[]string{lease(0, quotaDailyMAC, quotaIPC), lease(2000, quotaDailyMAC, quotaIPA)}, quotaIPC},
		"IPv6 is not for us": {[]string{lease(3000, quotaDailyMAC, "2001:db8::5"), lease(2000, quotaDailyMAC, quotaIPC)}, quotaIPC},
	} {
		t.Run(name, func(t *testing.T) {
			e := newQuotaFollowEnv(t)
			e.leases(tc.rows...)
			e.tick()
			if ip := loadQuotaConfig()[quotaDailyMAC].IP; ip != tc.want {
				t.Errorf("address = %q, want %s", ip, tc.want)
			}
		})
	}
}

// A load that failed is tried again, and the usage is not charged twice.
func TestQuotaFollowRetriesAFailedLoad(t *testing.T) {
	e := newQuotaFollowEnv(t)
	e.leases(lease(2000, quotaDailyMAC, quotaIPC))
	e.counters(map[string][2]int64{quotaIPA: {1100, 2000}, quotaIPB: {1000, 2000}})
	good := quotaRulesFile
	quotaRulesFile = filepath.Join(e.dir, "missing", "quota.nft")
	e.tick()
	quotaRulesFile = good
	e.wantUsed("after the failure", 5_000_100, 9_000_000)
	if !e.tick() {
		t.Error("the new address was not tried again")
	}
	e.wantUsed("after the retry", 5_000_100, 9_000_000)
	if r := e.rules(); !strings.Contains(r, "ip saddr "+quotaIPC+" counter") {
		t.Errorf("the new address is not counted:\n%s", r)
	}
}

// While the restrictions are suspended a lease change loads nothing.
func TestSuspendedQuotaDoesNotFollow(t *testing.T) {
	e := newQuotaFollowEnv(t)
	setForTest(t, &suspendMarkerPath, filepath.Join(e.dir, "suspended"))
	setForTest(t, &suspendLockPath, filepath.Join(e.dir, "lock"))
	writeToolFile(t, e.dir, "suspended", "")
	e.leases(lease(2000, quotaDailyMAC, quotaIPC))
	if e.tick() || len(toolLog(e.dir, "nft")) != 0 {
		t.Errorf("nft was called while suspended: %q", toolLog(e.dir, "nft"))
	}
}

// A quota saved while suspended takes its address back too, at the resume.
func TestSuspendedSetQuotaTakesTheAddressBack(t *testing.T) {
	e := newQuotaFollowEnv(t)
	setForTest(t, &suspendMarkerPath, filepath.Join(e.dir, "suspended"))
	setForTest(t, &suspendLockPath, filepath.Join(e.dir, "lock"))
	e.leases(lease(2000, heirMAC, quotaIPA))
	e.tick()
	e.leases()
	writeToolFile(t, e.dir, "suspended", "")
	clearToolLogs(e.dir)
	if _, err := SetQuota(Quota{MAC: quotaDailyMAC, IP: quotaIPA, Period: "daily", Limit: 1 << 40, Action: "notify"}); err != nil {
		t.Fatal(err)
	}
	if got := toolLog(e.dir, "nft"); len(got) != 0 {
		t.Errorf("nft was called while suspended: %q", got)
	}
	restoreQuota()
	if r := e.rules(); !strings.Contains(r, "ip saddr "+quotaIPA+" counter") {
		t.Errorf("the saved address is not counted after the resume:\n%s", r)
	}
}
