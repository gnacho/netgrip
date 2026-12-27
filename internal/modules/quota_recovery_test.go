package modules

import (
	"os"
	"path/filepath"
	"testing"
)

// The nft of fakeRouterTools answers every non `-j` call with success and
// prints the counters whether or not a table was ever loaded, so a failed load
// is invisible to everything that comes after it. This one keeps the table in a
// file: deleting it clears the flag, loading sets it, and listing the counters
// fails without it, which is what a router does. Only shell builtins, because
// PATH holds nothing but these fakes - hence a file read with `read` and a
// flag written with `echo` instead of touch and rm.
//
// What it does not model: loading a table does not zero the counters it serves,
// because those come from nft.json and it does not know which addresses are in
// the ruleset. A test that loads a table has to write the counters the new one
// starts with itself.
func faithfulNft(t *testing.T, dir string) {
	t.Helper()
	script := "#!/bin/sh\nd='" + dir + `'
echo "$*" >> "$d/nft.log"
loaded=0
[ -f "$d/table" ] && read -r loaded < "$d/table"
case "$1" in
-j)
	[ "$loaded" = 1 ] || { echo "Error: No such file or directory" >&2; exit 1; }
	while IFS= read -r l; do printf '%s\n' "$l"; done < "$d/nft.json"
	exit 0 ;;
-f)
	[ -f "$d/loadfails" ] && exit 1
	echo 1 > "$d/table"
	exit 0 ;;
list)
	[ "$loaded" = 1 ] || exit 1
	exit 0 ;;
delete)
	echo 0 > "$d/table"
	exit 0 ;;
esac
exit 0
`
	if err := os.WriteFile(filepath.Join(dir, "nft"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
}

/** Whether the fake router currently holds the accounting table. */
func tableLoaded(t *testing.T, dir string) bool {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "table"))
	if err != nil {
		return false
	}
	return len(b) > 0 && b[0] == '1'
}

func setTableLoaded(t *testing.T, dir string, on bool) {
	t.Helper()
	v := "0\n"
	if on {
		v = "1\n"
	}
	writeToolFile(t, dir, "table", v)
}

// applyQuotaTable deletes the old table before loading the new one, so a load
// that fails leaves the router with no table at all: nothing counted and
// nothing throttled, while the panel still shows the quotas as set. The next
// tick used to die on the counter read - the table it wanted to read is the
// one that is missing - and return before it could put the table back, so the
// gap lasted until a quota or a lease changed, which may be never (#1783).
func TestQuotaTickReloadsATableThatIsGone(t *testing.T) {
	e := newQuotaFollowEnv(t)
	faithfulNft(t, e.dir)
	setTableLoaded(t, e.dir, true)
	e.counters(map[string][2]int64{quotaIPA: {1000, 2000}, quotaIPB: {1000, 2000}})

	// A lease change is what makes the first tick load the table, and the
	// load fails.
	writeToolFile(t, e.dir, "loadfails", "")
	e.leases(lease(2000, quotaDailyMAC, quotaIPC))
	e.tick()
	if tableLoaded(t, e.dir) {
		t.Fatal("the premise is gone: the failed load left a table behind")
	}

	// Whatever was wrong with the load is over, and nothing else changes.
	if err := os.Remove(filepath.Join(e.dir, "loadfails")); err != nil {
		t.Fatal(err)
	}
	if !e.tick() {
		t.Error("the tick left the router with no quota table and did not try to load one")
	}
	if !tableLoaded(t, e.dir) {
		t.Error("the table is still missing after a tick that could have loaded it")
	}
	if r := e.rules(); !containsAll(r, "ip saddr "+quotaIPC+" counter") {
		t.Errorf("the reloaded table does not count the current address:\n%s", r)
	}
}

// And a transient read error - nft there, table there, unreadable answer - must
// not reload anything: a reload restarts every counter, losing the traffic
// since the last fold for a problem that may be over by the next tick.
func TestQuotaTickDoesNotReloadOnAReadError(t *testing.T) {
	e := newQuotaFollowEnv(t)
	faithfulNft(t, e.dir)
	setTableLoaded(t, e.dir, true)
	e.counters(map[string][2]int64{quotaIPA: {1000, 2000}, quotaIPB: {1000, 2000}})
	writeToolFile(t, e.dir, "nft.json", "{ not json\n")

	if e.tick() {
		t.Error("an unreadable answer threw the table away and loaded a new one")
	}
	e.wantUsed("after the read error", 5_000_000, 9_000_000)
}

// After a reboot the counters start at zero and the saved baselines belong to
// a table that no longer exists. Leaving them there relied on the fold noticing
// a counter that went backwards, which only holds while the new traffic stays
// under the old baseline: past that, the fold subtracts a baseline from a dead
// table and the difference is never counted (#1783). Note this is the opposite
// of what the issue said: with no traffic in the first cycle nothing is lost.
func TestQuotaKeepsTheTrafficOfTheFirstCycleAfterAReboot(t *testing.T) {
	e := newQuotaFollowEnv(t)
	faithfulNft(t, e.dir)
	// A real reboot: no table, so the counters cannot even be read.
	setTableLoaded(t, e.dir, false)
	e.leases(lease(2000, quotaDailyMAC, quotaIPA), lease(2000, quotaMonthlyMAC, quotaIPB))

	ApplyQuotaAtBoot()
	if !tableLoaded(t, e.dir) {
		t.Fatal("the boot apply did not load a table")
	}

	// 1500 up and 2500 down since the boot, both above the saved baselines of
	// 1000 and 2000. All 4000 bytes are new. The other device moved nothing,
	// which in a table loaded moments ago means zero, not the figure it had
	// before the reboot.
	e.counters(map[string][2]int64{quotaIPA: {1500, 2500}, quotaIPB: {0, 0}})
	e.tick()
	e.wantUsed("after the first cycle", 5_004_000, 9_000_000)
}

// A restart without a reboot is the other side of it: the counters are still
// in the kernel, and the table has to be deleted to be rebuilt. What they hold
// since the last fold is banked first instead of being deleted with them.
func TestQuotaBanksTheCountersOnARestartWithoutAReboot(t *testing.T) {
	e := newQuotaFollowEnv(t)
	faithfulNft(t, e.dir)
	setTableLoaded(t, e.dir, true)
	e.leases(lease(2000, quotaDailyMAC, quotaIPA), lease(2000, quotaMonthlyMAC, quotaIPB))
	// 2000 up and 2000 down more than the saved baselines.
	e.counters(map[string][2]int64{quotaIPA: {3000, 4000}, quotaIPB: {1000, 2000}})

	ApplyQuotaAtBoot()
	e.wantUsed("after the restart", 5_004_000, 9_000_000)

	// And the baselines went with the new table, so the next read counts whole.
	e.counters(map[string][2]int64{quotaIPA: {100, 200}, quotaIPB: {0, 0}})
	e.tick()
	e.wantUsed("after the next cycle", 5_004_300, 9_000_000)
}

func containsAll(s string, parts ...string) bool {
	for _, p := range parts {
		found := false
		for i := 0; i+len(p) <= len(s); i++ {
			if s[i:i+len(p)] == p {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}
