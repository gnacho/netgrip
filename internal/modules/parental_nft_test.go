package modules

import (
	"os"
	"os/exec"
	"path/filepath"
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
				`meta day { 5 } meta hour "22:00"-"23:59" ether saddr aa:bb:cc:dd:ee:02 counter reject`,
				`meta day { 6 } meta hour "00:00"-"06:30" ether saddr aa:bb:cc:dd:ee:02 counter reject`,
			},
		},
		{
			name: "saturday evening wraps to sunday",
			rule: rule("AA:BB:CC:DD:EE:03", []int{6}, "23:00", "07:00"),
			want: []string{
				`meta day { 6 } meta hour "23:00"-"23:59" ether saddr aa:bb:cc:dd:ee:03 counter reject`,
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
	if !strings.Contains(rendered, `meta day { 5 } meta hour "22:00"-"23:59"`) {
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
