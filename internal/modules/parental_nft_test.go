package modules

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

func rule(mac string, days []int, start, end string) ParentalRule {
	return ParentalRule{MAC: mac, Enabled: true, Days: days, Start: start, End: end}
}

// The generator's job is to say the same thing the Go scheduler says, in a
// language the kernel evaluates. These cases are the ones where the two can
// disagree, so each is pinned to the rule shape it must produce.
func TestRenderParentalNftWindows(t *testing.T) {
	cases := []struct {
		name string
		rule ParentalRule
		want []string
	}{
		{
			name: "same-day window",
			rule: rule("AA:BB:CC:DD:EE:01", []int{1, 2, 3, 4, 5}, "16:00", "20:00"),
			want: []string{`meta day { 1, 2, 3, 4, 5 } meta hour "16:00"-"20:00" ether saddr aa:bb:cc:dd:ee:01 counter reject`},
		},
		{
			name: "overnight window splits in two, morning moves to the next day",
			rule: rule("AA:BB:CC:DD:EE:02", []int{5}, "22:00", "06:30"),
			want: []string{
				`meta day { 5 } meta hour "22:00"-"23:59:59" ether saddr aa:bb:cc:dd:ee:02 counter reject`,
				`meta day { 6 } meta hour "00:00"-"06:30" ether saddr aa:bb:cc:dd:ee:02 counter reject`,
			},
		},
		{
			name: "saturday evening wraps to sunday",
			rule: rule("AA:BB:CC:DD:EE:03", []int{6}, "23:00", "07:00"),
			want: []string{
				`meta day { 6 } meta hour "23:00"-"23:59:59" ether saddr aa:bb:cc:dd:ee:03 counter reject`,
				`meta day { 0 } meta hour "00:00"-"07:00" ether saddr aa:bb:cc:dd:ee:03 counter reject`,
			},
		},
		{
			name: "degenerate window blocks the whole selected day",
			rule: rule("AA:BB:CC:DD:EE:04", []int{0, 6}, "00:00", "00:00"),
			want: []string{`meta day { 0, 6 } ether saddr aa:bb:cc:dd:ee:04 counter reject`},
		},
		{
			name: "no days selected blocks nothing",
			rule: rule("AA:BB:CC:DD:EE:05", nil, "22:00", "06:00"),
			want: nil,
		},
		{
			name: "paused is a state, not a window",
			rule: ParentalRule{MAC: "AA:BB:CC:DD:EE:06", Enabled: true, Paused: true, Days: []int{1}, Start: "22:00", End: "06:00"},
			want: nil,
		},
		{
			name: "disabled is not scheduled either",
			rule: ParentalRule{MAC: "AA:BB:CC:DD:EE:07", Enabled: false, Days: []int{1}, Start: "22:00", End: "06:00"},
			want: nil,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := parentalNftRules(tc.rule)
			if len(got) != len(tc.want) {
				t.Fatalf("got %d rules, want %d:\n%v", len(got), len(tc.want), got)
			}
			for i := range tc.want {
				if got[i] != tc.want[i] {
					t.Errorf("rule %d:\n got %q\nwant %q", i, got[i], tc.want[i])
				}
			}
		})
	}
}

// The file only changes when the rules do: otherwise every scheduler tick
// would reload nftables.
func TestRenderParentalNftIsStableAndSorted(t *testing.T) {
	a := []ParentalRule{
		rule("CC:CC:CC:CC:CC:CC", []int{1}, "10:00", "11:00"),
		rule("AA:AA:AA:AA:AA:AA", []int{2}, "10:00", "11:00"),
	}
	b := []ParentalRule{a[1], a[0]} // same rules, read in another order

	if RenderParentalNft(a) != RenderParentalNft(b) {
		t.Error("output depends on input order; it would rewrite the file on every tick")
	}
	first := strings.Index(RenderParentalNft(a), "aa:aa:aa")
	second := strings.Index(RenderParentalNft(a), "cc:cc:cc")
	if first < 0 || second < 0 || first > second {
		t.Errorf("rules are not sorted by MAC:\n%s", RenderParentalNft(a))
	}
}

func TestRenderParentalNftEmptyIsValid(t *testing.T) {
	out := RenderParentalNft(nil)
	if !strings.Contains(out, "table inet netgrip") {
		t.Errorf("no table in:\n%s", out)
	}
	if strings.Contains(out, "ether saddr") {
		t.Errorf("empty rules should produce no matches:\n%s", out)
	}
}

// The real gate: the kernel's own parser. nft -c needs CAP_NET_ADMIN, so the
// check runs inside a user+network namespace; where that is not available the
// test says so and skips instead of pretending it passed.
func TestRenderedParentalNftParses(t *testing.T) {
	nft, err := exec.LookPath("nft")
	if err != nil {
		t.Skip("nft not installed")
	}
	if _, err := exec.LookPath("unshare"); err != nil {
		t.Skip("unshare not installed")
	}

	rules := []ParentalRule{
		rule("AA:BB:CC:DD:EE:01", []int{1, 2, 3, 4, 5}, "16:00", "20:00"),
		rule("AA:BB:CC:DD:EE:02", []int{5}, "22:00", "06:30"),
		rule("AA:BB:CC:DD:EE:03", []int{0, 6}, "00:00", "00:00"),
		rule("AA:BB:CC:DD:EE:04", []int{3}, "00:00", "23:59"),
	}
	path := filepath.Join(t.TempDir(), "parental.nft")
	if err := os.WriteFile(path, []byte(RenderParentalNft(rules)), 0o644); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command("unshare", "-rn", nft, "-c", "-f", path)
	out, err := cmd.CombinedOutput()
	if err != nil {
		if strings.Contains(string(out), "Operation not permitted") {
			t.Skipf("cannot enter a network namespace here: %s", strings.TrimSpace(string(out)))
		}
		t.Fatalf("nft rejected the generated rules: %v\n%s\n--- file ---\n%s",
			err, out, mustRead(t, path))
	}
}

func mustRead(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return string(b)
}

// The generator must agree with the Go scheduler on the same instant: that
// equivalence is the whole point, and it is cheap to check at boundaries.
func TestNftWindowMatchesParentalBlocksAt(t *testing.T) {
	// 2026-12-04 is a Friday, so time.Weekday() = 5 and the rule selects it.
	base := time.Date(2026, 12, 4, 0, 0, 0, 0, time.Local)
	if base.Weekday() != time.Friday {
		t.Fatalf("test date is %v, expected Friday: the case below assumes it", base.Weekday())
	}
	at := func(daysAhead, hh, mm int) time.Time {
		return base.AddDate(0, 0, daysAhead).Add(time.Duration(hh)*time.Hour + time.Duration(mm)*time.Minute)
	}

	r := rule("AA:BB:CC:DD:EE:02", []int{5}, "22:00", "06:30")
	rendered := RenderParentalNft([]ParentalRule{r})
	// Friday evening (day 5) and Saturday morning (day 6): the morning half of
	// an overnight window belongs to the day after a selected one.
	if !strings.Contains(rendered, `meta day { 5 } meta hour "22:00"-"23:59:59"`) {
		t.Fatalf("no Friday evening rule:\n%s", rendered)
	}
	if !strings.Contains(rendered, `meta day { 6 } meta hour "00:00"-"06:30"`) {
		t.Fatalf("no Saturday morning rule:\n%s", rendered)
	}

	for _, tc := range []struct {
		when  time.Time
		label string
	}{
		{at(-1, 23, 0), "Thursday 23:00"},
		{at(0, 21, 59), "Friday 21:59"},
		{at(0, 22, 0), "Friday 22:00"},
		{at(0, 23, 59), "Friday 23:59"},
		{at(1, 0, 0), "Saturday 00:00"},
		{at(1, 6, 29), "Saturday 06:29"},
		{at(1, 6, 30), "Saturday 06:30"},
		{at(2, 23, 0), "Sunday 23:00"},
	} {
		goBlocks := parentalBlocksAt(tc.when, r)
		// What the two nft rules cover at that instant.
		fridayEvening := tc.when.Weekday() == time.Friday && minutesOf(tc.when) >= 22*60
		saturdayMorning := tc.when.Weekday() == time.Saturday && minutesOf(tc.when) < 6*60+30
		if goBlocks != (fridayEvening || saturdayMorning) {
			t.Errorf("%s: parentalBlocksAt=%v, nft split says %v", tc.label, goBlocks, fridayEvening || saturdayMorning)
		}
	}
}

func minutesOf(t time.Time) int { return t.Hour()*60 + t.Minute() }

var reNftHourRange = regexp.MustCompile(`meta hour "(\d\d):(\d\d)(?::(\d\d))?"-"(\d\d):(\d\d)(?::(\d\d))?"`)

// nftHourRange reads the hour match of a rendered rule as the seconds of the
// day it covers. nft ranges include both ends, and "HH:MM" is HH:MM:00.
func nftHourRange(t *testing.T, rule string) (from, to int) {
	t.Helper()
	m := reNftHourRange.FindStringSubmatch(rule)
	if m == nil {
		t.Fatalf("no hour range in %q", rule)
	}
	n := func(s string) int { v, _ := strconv.Atoi(s); return v }
	return n(m[1])*3600 + n(m[2])*60 + n(m[3]), n(m[4])*3600 + n(m[5])*60 + n(m[6])
}

// An overnight window is two rules, and nothing may pass between them: the
// evening one has to hold until the last second of the day, because the
// morning one starts at 00:00:00. Ending it at "23:59" stopped at 23:59:00
// and left the rest of that minute unblocked (#1611).
func TestParentalNftOvernightWindowReachesMidnight(t *testing.T) {
	const mac = "aa:bb:cc:dd:ee:02"
	for _, tc := range []struct {
		name       string
		start, end string
		want       []string
	}{
		{
			name: "22:00 to 07:00", start: "22:00", end: "07:00",
			want: []string{
				`meta day { 5 } meta hour "22:00"-"23:59:59" ether saddr aa:bb:cc:dd:ee:02 counter reject`,
				`meta day { 6 } meta hour "00:00"-"07:00" ether saddr aa:bb:cc:dd:ee:02 counter reject`,
			},
		},
		{
			name: "two minutes around midnight", start: "23:59", end: "00:01",
			want: []string{
				`meta day { 5 } meta hour "23:59"-"23:59:59" ether saddr aa:bb:cc:dd:ee:02 counter reject`,
				`meta day { 6 } meta hour "00:00"-"00:01" ether saddr aa:bb:cc:dd:ee:02 counter reject`,
			},
		},
		{
			name: "ends exactly at midnight", start: "22:00", end: "00:00",
			want: []string{
				`meta day { 5 } meta hour "22:00"-"23:59:59" ether saddr aa:bb:cc:dd:ee:02 counter reject`,
				`meta day { 6 } meta hour "00:00"-"00:00" ether saddr aa:bb:cc:dd:ee:02 counter reject`,
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := parentalNftRules(rule(mac, []int{5}, tc.start, tc.end))
			if len(got) != 2 {
				t.Fatalf("an overnight window is two rules, got %d: %q", len(got), got)
			}
			_, eveningEnd := nftHourRange(t, got[0])
			morningStart, _ := nftHourRange(t, got[1])
			if eveningEnd != 24*3600-1 || morningStart != 0 {
				t.Errorf("the evening rule ends at second %d of the day and the morning one starts at %d: %d seconds pass unblocked",
					eveningEnd, morningStart, 24*3600-1-eveningEnd+morningStart)
			}
			if strings.Join(got, "\n") != strings.Join(tc.want, "\n") {
				t.Errorf("rules:\n got %s\nwant %s", strings.Join(got, "\n     "), strings.Join(tc.want, "\n     "))
			}
		})
	}
}

// Only the end the generator invents changes. A window inside one day is
// written with the times the user gave, so its file is the same byte for byte
// and a router without overnight rules does not reload anything on upgrade.
const parentalNftSameDayFile = `# Generated by NetGrip from the parental rules. Do not edit.
# Times and days are evaluated by the kernel (meta day / meta hour), so these
# blocks hold even when the panel is not running.
table inet netgrip {
	chain parental {
		type filter hook forward priority filter; policy accept;
		meta day { 1, 2, 3, 4, 5 } meta hour "16:00"-"20:00" ether saddr aa:bb:cc:dd:ee:01 counter reject
		meta day { 3 } meta hour "00:00"-"23:59" ether saddr aa:bb:cc:dd:ee:03 counter reject
		meta day { 1 } meta hour "00:00"-"07:00" ether saddr aa:bb:cc:dd:ee:04 counter reject
		meta day { 0, 6 } ether saddr aa:bb:cc:dd:ee:05 counter reject
	}
}
`

var parentalSameDayRules = []ParentalRule{
	rule("aa:bb:cc:dd:ee:01", []int{1, 2, 3, 4, 5}, "16:00", "20:00"),
	rule("aa:bb:cc:dd:ee:03", []int{3}, "00:00", "23:59"),
	rule("aa:bb:cc:dd:ee:04", []int{1}, "00:00", "07:00"),
	rule("aa:bb:cc:dd:ee:05", []int{0, 6}, "00:00", "00:00"),
}

func TestRenderParentalNftSameDayWindowsAreUnchanged(t *testing.T) {
	if got := RenderParentalNft(parentalSameDayRules); got != parentalNftSameDayFile {
		t.Errorf("the file for windows that do not cross midnight changed:\n got:\n%s\nwant:\n%s", got, parentalNftSameDayFile)
	}
}

// parentalNftOvernightFileBefore is the file the previous version wrote for
// parentalOvernightRules, with the evening rule ending at "23:59".
const parentalNftOvernightFileBefore = `# Generated by NetGrip from the parental rules. Do not edit.
# Times and days are evaluated by the kernel (meta day / meta hour), so these
# blocks hold even when the panel is not running.
table inet netgrip {
	chain parental {
		type filter hook forward priority filter; policy accept;
		meta day { 1, 2, 3, 4, 5 } meta hour "16:00"-"20:00" ether saddr aa:bb:cc:dd:ee:01 counter reject
		meta day { 5 } meta hour "22:00"-"23:59" ether saddr aa:bb:cc:dd:ee:02 counter reject
		meta day { 6 } meta hour "00:00"-"07:00" ether saddr aa:bb:cc:dd:ee:02 counter reject
	}
}
`

var parentalOvernightRules = []ParentalRule{
	rule("aa:bb:cc:dd:ee:01", []int{1, 2, 3, 4, 5}, "16:00", "20:00"),
	rule("aa:bb:cc:dd:ee:02", []int{5}, "22:00", "07:00"),
}

// The scheduler reloads the table when the file it would write differs from
// the one on disk. After an upgrade that is true once, for a router that has
// an overnight rule: the first tick rewrites the file and reloads, and from
// then on a tick only checks that the table is there.
func TestParentalTickReloadsOnceAfterUpgrade(t *testing.T) {
	for _, tc := range []struct {
		name    string
		rules   []ParentalRule
		before  string
		reloads int
	}{
		{"with an overnight rule", parentalOvernightRules, parentalNftOvernightFileBefore, 1},
		{"without one", parentalSameDayRules, parentalNftSameDayFile, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := fakeRouterTools(t)
			state := t.TempDir()
			SetClientsSeamsForTest(t, ClientsSeams{
				RouterClock:         func() (time.Time, bool) { return time.Date(2027, 8, 2, 12, 0, 0, 0, time.Local), true },
				ParentalPath:        filepath.Join(state, "parental.json"),
				ParentalAppliedPath: filepath.Join(state, "parental-applied.json"),
			})
			path := filepath.Join(state, "parental.nft")
			t.Cleanup(SetParentalNftPathForTest(path))
			if err := os.WriteFile(path, []byte(tc.before), 0o644); err != nil {
				t.Fatal(err)
			}
			saved := map[string]ParentalRule{}
			for _, r := range tc.rules {
				saved[r.MAC] = r
			}
			if err := saveParentalRules(saved); err != nil {
				t.Fatal(err)
			}

			parentalTick()
			want := []string{"list table inet netgrip"}
			if tc.reloads == 1 {
				want = []string{"-c -f " + path + ".tmp", "-f " + path + ".tmp"}
			}
			if got := toolLog(dir, "nft"); strings.Join(got, "\n") != strings.Join(want, "\n") {
				t.Fatalf("the first tick after the upgrade ran nft %q, want %q", got, want)
			}
			after := mustRead(t, path)
			if after != RenderParentalNft(tc.rules) {
				t.Errorf("the file on disk is not the one this version renders:\n%s", after)
			}
			if tc.reloads == 0 && after != tc.before {
				t.Errorf("a file without overnight rules was rewritten:\n%s", after)
			}
			if tc.reloads == 1 && (!strings.Contains(after, `"22:00"-"23:59:59"`) || strings.Contains(after, `"23:59" `)) {
				t.Errorf("the rewritten file still ends the evening at 23:59:00:\n%s", after)
			}

			clearToolLogs(dir)
			for i := 0; i < 5; i++ {
				parentalTick()
			}
			for _, got := range toolLog(dir, "nft") {
				if got != "list table inet netgrip" {
					t.Errorf("a tick with the same rules ran nft %q", got)
				}
			}
		})
	}
}

// With the file already right the table still has to be loaded: a self-update
// can replace the binary and not the init script that loads it.
func TestSyncParentalNftLoadsAMissingTable(t *testing.T) {
	windows := []ParentalRule{rule(panelMAC, []int{1}, "16:00", "20:00")}
	paused := []ParentalRule{{MAC: panelMAC, Enabled: true, Paused: true, Days: []int{1}}}
	const list = "list table inet netgrip"
	for _, tc := range []struct {
		name      string
		rules     []ParentalRule
		loaded    bool
		suspended bool
		fail      string
		want      []string
		after     bool
	}{
		{name: "missing", rules: windows, want: []string{list, "-c -f FILE.tmp", "-f FILE.tmp"}, after: true},
		{name: "loaded", rules: windows, loaded: true, want: []string{list}, after: true},
		{name: "nft does not answer", rules: windows, loaded: true, fail: "nft " + list, after: true},
		{name: "no windows", rules: paused},
		{name: "suspended", rules: windows, suspended: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newSuspendEnv(t)
			writeToolFile(t, e.conf, "parental.nft", RenderParentalNft(tc.rules))
			if !tc.loaded {
				if err := os.Remove(filepath.Join(e.dir, "table.inet.netgrip")); err != nil {
					t.Fatal(err)
				}
			}
			if tc.suspended {
				writeToolFile(t, e.conf, "suspended", "")
			}
			if tc.fail != "" {
				writeToolFile(t, e.dir, "fail", tc.fail+"\n")
			}
			e.clearLogs()
			if err := SyncParentalNft(tc.rules); err != nil {
				t.Fatal(err)
			}
			got := strings.ReplaceAll(strings.Join(toolLog(e.dir, "nft"), "\n"), parentalNftPath, "FILE")
			if want := strings.Join(tc.want, "\n"); got != want {
				t.Errorf("ran nft:\n%s\nwant:\n%s", got, want)
			}
			if e.has("inet.netgrip") != tc.after {
				t.Errorf("table loaded = %v, want %v", !tc.after, tc.after)
			}
		})
	}
}

// The premise, asked of nft itself: "23:59" is second 86340 of the day and
// "23:59:59" is 86399, the last one. Run in UTC so the bytecode carries the
// times as written; like the parse test, it needs a namespace to run in.
func TestParentalNftOvernightEndInNftBytecode(t *testing.T) {
	nft, err := exec.LookPath("nft")
	if err != nil {
		t.Skip("nft not installed")
	}
	if _, err := exec.LookPath("unshare"); err != nil {
		t.Skip("unshare not installed")
	}
	path := filepath.Join(t.TempDir(), "parental.nft")
	if err := os.WriteFile(path, []byte(RenderParentalNft(parentalOvernightRules)), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("unshare", "-rn", nft, "--debug=netlink", "-c", "-f", path)
	cmd.Env = append(os.Environ(), "TZ=UTC")
	raw, err := cmd.CombinedOutput()
	out := string(raw)
	if err != nil {
		if strings.Contains(out, "Operation not permitted") {
			t.Skipf("cannot enter a network namespace here: %s", strings.TrimSpace(out))
		}
		t.Fatalf("nft rejected the generated rules: %v\n%s", err, out)
	}
	const start, lastSecond, lastMinute = "0x00013560", "0x0001517f", "0x00015144"
	if !strings.Contains(out, start) {
		t.Skipf("this nft does not print the hour as a host-order word, cannot read the range:\n%s", out)
	}
	if !strings.Contains(out, lastSecond) || strings.Contains(out, lastMinute) {
		t.Errorf("the evening rule must end at 23:59:59 (%s), not at 23:59:00 (%s):\n%s", lastSecond, lastMinute, out)
	}
}

// fakeNftForParental writes an nft stub that logs its arguments and leaves
// only its directory on PATH, so no other tool is reached. It returns that
// directory.
func fakeNftForParental(t *testing.T, script string) string {
	t.Helper()
	dir := t.TempDir()
	body := "#!/bin/sh\nd='" + dir + "'\necho \"$*\" >> \"$d/nft.log\"\n" + script
	if err := os.WriteFile(filepath.Join(dir, "nft"), []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	return dir
}

// The panel loaded the table as `nft delete table` and then `nft -f`: if the
// second failed, the router had no table at all until the next tick. It loads
// the same single transaction as the boot service now: declare, delete and
// define in one file, checked with `nft -c` before it is used (#1731, #1702).
func TestParentalNftIsLoadedAsOneCheckedTransaction(t *testing.T) {
	dir := fakeNftForParental(t, `copy() { while IFS= read -r l; do printf '%s\n' "$l"; done < "$1"; }
case "$1" in
  -c) copy "$3" > "$d/checked.nft" ;;
  -f) copy "$2" > "$d/loaded.nft" ;;
esac
exit 0
`)
	state := t.TempDir()
	path := filepath.Join(state, "parental.nft")
	t.Cleanup(SetParentalNftPathForTest(path))
	rules := parentalSameDayRules
	if err := syncParentalNft(rules); err != nil {
		t.Fatal(err)
	}
	calls := toolLog(dir, "nft")
	if len(calls) != 2 || !strings.HasPrefix(calls[0], "-c -f ") || !strings.HasPrefix(calls[1], "-f ") {
		t.Fatalf("nft ran %q, want one check and then one load of the same file", calls)
	}
	tx := "table inet netgrip\ndelete table inet netgrip\n" + RenderParentalNft(rules)
	for what, file := range map[string]string{"checked": "checked.nft", "loaded": "loaded.nft"} {
		if got := mustRead(t, filepath.Join(dir, file)); got != tx {
			t.Errorf("the %s file is not the whole transaction:\n got:\n%s\nwant:\n%s", what, got, tx)
		}
	}
	if got := mustRead(t, path); got != RenderParentalNft(rules) {
		t.Errorf("the file left for the boot service is not the plain ruleset:\n%s", got)
	}
}

// A load that fails leaves the old file in place: the next tick sees the
// change still pending and applies it again instead of trusting a file the
// router never loaded (#1731).
func TestParentalNftFailedLoadKeepsTheFileAndTriesAgain(t *testing.T) {
	dir := fakeNftForParental(t, `case "$1" in
  -c) exit 0 ;;
  -f)
    if [ -f "$d/load.fail" ]; then echo "boom" >&2; exit 1; fi
    : > "$d/table" ;;
  list)
    [ -f "$d/table" ] || { echo "Error: No such file or directory" >&2; exit 1; } ;;
esac
exit 0
`)
	state := t.TempDir()
	path := filepath.Join(state, "parental.nft")
	t.Cleanup(SetParentalNftPathForTest(path))
	oldRules := []ParentalRule{rule("AA:BB:CC:DD:EE:01", []int{1}, "16:00", "20:00")}
	newRules := []ParentalRule{rule("AA:BB:CC:DD:EE:02", []int{2}, "17:00", "21:00")}
	if err := os.WriteFile(path, []byte(RenderParentalNft(oldRules)), 0o644); err != nil {
		t.Fatal(err)
	}
	writeToolFile(t, dir, "load.fail", "")
	if err := syncParentalNft(newRules); err == nil {
		t.Fatal("a load that failed reported success")
	}
	if got := mustRead(t, path); got != RenderParentalNft(oldRules) {
		t.Errorf("the file changed although the router never loaded it:\n%s", got)
	}
	if _, err := os.Stat(filepath.Join(dir, "table")); err == nil {
		t.Error("a table exists after a failed load")
	}
	clearToolLogs(dir)
	if err := os.Remove(filepath.Join(dir, "load.fail")); err != nil {
		t.Fatal(err)
	}
	if err := syncParentalNft(newRules); err != nil {
		t.Fatal(err)
	}
	if got := mustRead(t, path); got != RenderParentalNft(newRules) {
		t.Errorf("the file after the retry is not the new ruleset:\n%s", got)
	}
	calls := toolLog(dir, "nft")
	if len(calls) != 2 || !strings.HasPrefix(calls[0], "-c -f ") || !strings.HasPrefix(calls[1], "-f ") {
		t.Fatalf("the retry ran nft %q, want the change applied again", calls)
	}
}
