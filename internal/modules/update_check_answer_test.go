package modules

import (
	"testing"
	"time"
)

// A check that cannot get an answer out of owut is not a router that is up to
// date (#1801). CheckUpdate never returns nil and fills SameVersion from an
// empty VersionFrom, so the scheduler used to write "up-to-date" for a check
// that knew nothing and then sit out the whole interval - a week by default -
// instead of using the hourly retry it already has.
//
// The three ways owut gives no answer, as seen on a real router: the package is
// not installed, it exits with an error and prints nothing, and it exits with a
// message that has no version lines in it.
func TestFirmwareCheckWithoutAnAnswerIsAnError(t *testing.T) {
	cases := []struct {
		name  string
		setup func(r *updateSchedRig)
	}{
		{"owut is not installed", func(r *updateSchedRig) { r.removeOwut() }},
		{"owut fails with no output", func(r *updateSchedRig) { r.owut("exit 1\n") }},
		{"owut fails with a message and no versions", func(r *updateSchedRig) {
			r.owut("echo 'ERROR: Response status 500 while downloading' >&2\nexit 1\n")
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := newUpdateSchedRig(t, "firmware", 168)
			tc.setup(r)

			// Before the tick, not after: the jitter moves the rig's clock
			// forward five minutes, and retryAt is counted from the moment the
			// tick started, so r.now afterwards is already inside the hour.
			startedAt := r.now
			r.tick()

			if res, _ := r.state()["lastResult"].(string); res != "error: check failed" {
				t.Fatalf("lastResult = %q, want \"error: check failed\"", res)
			}
			// The whole point: the hourly retry has to be armed, because a
			// week of silence is what the bug cost.
			if r.runs(startedAt.Add(59 * time.Minute)) {
				t.Fatal("retried before the hour")
			}
			if !r.runs(startedAt.Add(time.Hour)) {
				t.Fatal("no retry after an hour: the check is parked for the whole interval")
			}
		})
	}
}

// And the other half, or the fix would just be "always an error": a check that
// answered with the same version on both sides is a router that is up to date,
// and it waits the whole interval.
func TestFirmwareSameVersionIsStillUpToDate(t *testing.T) {
	r := newUpdateSchedRig(t, "firmware", 168)
	r.setFail(false) // owut answers with the same Version-from and Version-to

	r.tick()

	if res := r.state()["lastResult"]; res != "up-to-date" {
		t.Fatalf("lastResult = %v, want up-to-date", res)
	}
	if _, ok := r.state()["retryAt"]; ok {
		t.Fatal("an answered check armed the hourly retry")
	}
	doneAt := r.now
	if r.runs(doneAt.Add(167 * time.Hour)) {
		t.Fatal("checked again before the interval")
	}
}

// checkAnswered on its own, including the two cases the scheduler tests cannot
// reach: an upgrade in flight, and the router this was measured against, where
// owut reports an unrelated 404 and then answers properly. Using "the output
// mentions an error" as the signal would file an error for that router, which
// is checking perfectly well.
func TestCheckAnsweredReadsTheVersionLinesAndNotTheErrors(t *testing.T) {
	cases := []struct {
		name  string
		check *UpdateCheck
		want  bool
	}{
		{"no owut on the router", &UpdateCheck{OwutPresent: false}, false},
		{"owut ran but printed no versions", &UpdateCheck{OwutPresent: true}, false},
		{
			"owut printed an unrelated error and both versions",
			&UpdateCheck{OwutPresent: true, VersionFrom: "25.12.7 r33553", VersionTo: "25.12.7 r33553"},
			true,
		},
		{
			"an upgrade is in flight, so owut was never asked",
			&UpdateCheck{OwutPresent: true, UpgradeStarted: true},
			true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := checkAnswered(tc.check); got != tc.want {
				t.Fatalf("checkAnswered = %v, want %v", got, tc.want)
			}
			// And the decision the scheduler takes from it.
			action, _ := sysUpdateAction(tc.check)
			if !tc.want && action != "error" {
				t.Fatalf("action = %q for a check with no answer, want error", action)
			}
			if tc.want && action == "error" {
				t.Fatal("action = error for a check that answered")
			}
		})
	}
}

// The parser is where the misleading value comes from, so it is worth pinning:
// text with no version lines yields SameVersion true, which is the trap. The
// fix is not to change that - the API field keeps its meaning - but to stop
// reading it as an answer.
func TestEmptyOwutOutputStillLooksLikeTheSameVersion(t *testing.T) {
	c := parseOwutCheck("ERROR: Response status 500 while downloading\n")
	if !c.SameVersion {
		t.Fatal("parseOwutCheck no longer reports SameVersion for output with no versions; " +
			"checkAnswered exists because it did, so one of the two is now wrong")
	}
	if c.Available {
		t.Fatal("an answerless check reports an update as available")
	}
}
