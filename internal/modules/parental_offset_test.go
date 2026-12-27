package modules

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// setupParentalOffset is a router with the given rules saved, their file
// written and the table loaded, whose zone offset is read from the file
// "zone". hwclock logs into nft.log, so that one log has the order of both.
func setupParentalOffset(t *testing.T, rules ...ParentalRule) string {
	t.Helper()
	dir := fakeRouterTools(t)
	for name, script := range map[string]string{
		"date": `[ "$1" = +%z ] && [ -f "$d/zone" ] || exit 1
read -r z < "$d/zone"; echo "$z"
`,
		"hwclock": `echo "hwclock $*" >> "$d/nft.log"
[ ! -f "$d/hwclock.fail" ]
`,
		"nft": `echo "nft $*" >> "$d/nft.log"
[ "$1 $2" != "-f $d/parental.nft" ] || [ ! -f "$d/load.fail" ]
`,
	} {
		script = "#!/bin/sh\nd='" + dir + "'\n" + script
		if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	SetClientsSeamsForTest(t, ClientsSeams{
		RouterClock:         func() (time.Time, bool) { return time.Date(2027, 8, 2, 12, 0, 0, 0, time.Local), true },
		ParentalPath:        filepath.Join(dir, "parental.json"),
		ParentalAppliedPath: filepath.Join(dir, "parental-applied.json"),
	})
	setForTest(t, &suspendMarkerPath, filepath.Join(dir, "suspended"))
	setForTest(t, &suspendLockPath, filepath.Join(dir, "lock"))
	t.Cleanup(SetParentalNftPathForTest(filepath.Join(dir, "parental.nft")))
	saveParentalForTest(t, rules...)
	writeToolFile(t, dir, "parental.nft", RenderParentalNft(rules))
	return dir
}

func saveParentalForTest(t *testing.T, rules ...ParentalRule) {
	t.Helper()
	saved := map[string]ParentalRule{}
	for _, r := range rules {
		saved[r.MAC] = r
	}
	if err := saveParentalRules(saved); err != nil {
		t.Fatal(err)
	}
}

// offsetTick runs one scheduler tick and returns what it did to the kernel:
// the hwclock and nft calls, without the read that looks for the table.
func offsetTick(dir string) string {
	clearToolLogs(dir)
	parentalTick()
	var out []string
	for _, c := range toolLog(dir, "nft") {
		if c != "nft list table inet netgrip" {
			out = append(out, strings.ReplaceAll(c, dir+"/", ""))
		}
	}
	return strings.Join(out, "\n")
}

const (
	offsetZone   = "hwclock -u --systz"
	offsetReload = "nft delete table inet netgrip\nnft -f parental.nft"
	offsetFixed  = offsetZone + "\n" + offsetReload
)

func wantOffsetTick(t *testing.T, dir, when, want string) {
	t.Helper()
	if got := offsetTick(dir); got != want {
		t.Errorf("%s: ran\n%s\nwant\n%s", when, got, want)
	}
}

var overnightFriday = rule("aa:bb:cc:dd:ee:02", []int{5}, "22:00", "06:30")

// nft turns the hours into UTC when it loads the table and the kernel takes
// the weekday from its own zone, so a new offset needs both, in that order and
// once (#1714).
func TestParentalTickFollowsTheZoneOffset(t *testing.T) {
	wholeDay := rule("aa:bb:cc:dd:ee:05", []int{0, 6}, "00:00", "00:00")
	for _, tc := range []struct {
		name string
		rule ParentalRule
		from string
		to   string
	}{
		{"clocks forward", overnightFriday, "+0100", "+0200"},
		{"clocks back", overnightFriday, "+0200", "+0100"},
		{"west of UTC", overnightFriday, "-0500", "-0400"},
		{"another zone, half an hour", overnightFriday, "+0100", "+0530"},
		{"a whole day has no hours but has a weekday", wholeDay, "+0100", "+0200"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := setupParentalOffset(t, tc.rule)
			writeToolFile(t, dir, "zone", tc.from+"\n")
			// Nobody knows which offset a table loaded before the panel has.
			wantOffsetTick(t, dir, "panel start", offsetFixed)
			wantOffsetTick(t, dir, "same offset", "")
			writeToolFile(t, dir, "zone", tc.to+"\n")
			wantOffsetTick(t, dir, "offset changed", offsetFixed)
			for i := 0; i < 3; i++ {
				wantOffsetTick(t, dir, "after the change", "")
			}
		})
	}
}

func TestParentalTickOffsetWithoutAnswerOrWindows(t *testing.T) {
	paused := overnightFriday
	paused.Paused = true

	t.Run("no windows", func(t *testing.T) {
		dir := setupParentalOffset(t, paused)
		// The pause itself needs a radio or a firewall, and there is none.
		writeToolFile(t, dir, "zone", "+0100\n")
		wantOffsetTick(t, dir, "nothing scheduled", "")
	})
	t.Run("unreadable offset", func(t *testing.T) {
		dir := setupParentalOffset(t, overnightFriday)
		writeToolFile(t, dir, "zone", "+0100\n")
		offsetTick(dir)
		for _, bad := range []string{"", "%z\n", "CEST\n"} {
			writeToolFile(t, dir, "zone", bad)
			wantOffsetTick(t, dir, "date answered "+bad, "")
		}
		writeToolFile(t, dir, "zone", "+0100\n")
		wantOffsetTick(t, dir, "same offset again", "")
	})
}

// While restrictions are suspended nothing is loaded, and the offset that
// changed meanwhile is dealt with after the resume.
func TestParentalTickOffsetWhileSuspended(t *testing.T) {
	dir := setupParentalOffset(t, overnightFriday)
	writeToolFile(t, dir, "zone", "+0100\n")
	offsetTick(dir)
	writeToolFile(t, dir, "suspended", "")
	writeToolFile(t, dir, "zone", "+0200\n")
	wantOffsetTick(t, dir, "suspended", "")
	if err := os.Remove(filepath.Join(dir, "suspended")); err != nil {
		t.Fatal(err)
	}
	wantOffsetTick(t, dir, "resumed", offsetFixed)
}

// A rule edited at the same time as the offset changes is still one load.
func TestParentalTickOffsetAndRulesChangeTogether(t *testing.T) {
	dir := setupParentalOffset(t, overnightFriday)
	writeToolFile(t, dir, "zone", "+0100\n")
	offsetTick(dir)
	edited := overnightFriday
	edited.End = "07:00"
	saveParentalForTest(t, edited)
	writeToolFile(t, dir, "zone", "+0200\n")
	wantOffsetTick(t, dir, "both", offsetZone+"\nnft -c -f parental.nft.tmp\n"+offsetReload)
	wantOffsetTick(t, dir, "settled", "")
}

func TestParentalTickOffsetFailures(t *testing.T) {
	t.Run("a load that fails is tried again", func(t *testing.T) {
		dir := setupParentalOffset(t, overnightFriday)
		writeToolFile(t, dir, "zone", "+0200\n")
		writeToolFile(t, dir, "load.fail", "")
		wantOffsetTick(t, dir, "failing", offsetFixed)
		if err := os.Remove(filepath.Join(dir, "load.fail")); err != nil {
			t.Fatal(err)
		}
		wantOffsetTick(t, dir, "working", offsetFixed)
		wantOffsetTick(t, dir, "settled", "")
	})
	// In a container the kernel zone belongs to the host. The hours can still
	// be put right, and once.
	t.Run("the kernel zone cannot be set", func(t *testing.T) {
		dir := setupParentalOffset(t, overnightFriday)
		writeToolFile(t, dir, "zone", "+0200\n")
		writeToolFile(t, dir, "hwclock.fail", "")
		wantOffsetTick(t, dir, "failing", offsetFixed)
		wantOffsetTick(t, dir, "settled", "")
	})
}
