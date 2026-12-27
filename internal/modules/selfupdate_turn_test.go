package modules

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"
	"time"
)

type updateOutcome struct {
	ok  bool
	msg string
}

func outcomeTo(ch chan updateOutcome) func(bool, string) {
	return func(ok bool, msg string) { ch <- updateOutcome{ok, msg} }
}

func wantOutcome(t *testing.T, ch chan updateOutcome, want updateOutcome) {
	t.Helper()
	select {
	case got := <-ch:
		if got != want {
			t.Errorf("outcome = %+v, want %+v", got, want)
		}
	case <-time.After(2 * time.Second):
		t.Errorf("no outcome, want %+v", want)
	}
}

func inPhase(t *testing.T, phase string) {
	t.Helper()
	setSelfUpdateOutcomeHook(nil)
	setUpdateStatus(phase, 0, "")
	t.Cleanup(func() {
		setSelfUpdateOutcomeHook(nil)
		resetUpdateState(t)
	})
}

// In every phase up to the restart there is one update, not two.
func TestSelfUpdateKeepsTheTurnUntilTheRestart(t *testing.T) {
	stub := stubUpdater(t)
	for _, phase := range []string{"downloading", "installing", "restarting"} {
		t.Run(phase, func(t *testing.T) {
			inPhase(t, phase)
			if err := StartSelfUpdate("0.62.0"); !errors.Is(err, errUpdateRunning) {
				t.Errorf("err = %v, want errUpdateRunning", err)
			}
			if got := GetSelfUpdateStatus().Phase; got != phase {
				t.Errorf("phase = %q, want it left at %q", got, phase)
			}
		})
	}
	if stub.called() {
		t.Error("a second update was launched")
	}
}

// Whoever asked first keeps the result.
func TestSecondStartLeavesTheFirstOneItsResult(t *testing.T) {
	inPhase(t, "installing")
	first, second := make(chan updateOutcome, 1), make(chan updateOutcome, 1)
	setSelfUpdateOutcomeHook(outcomeTo(first))
	if err := startSelfUpdate("0.62.0", outcomeTo(second)); !errors.Is(err, errUpdateRunning) {
		t.Fatalf("err = %v, want errUpdateRunning", err)
	}
	reportSelfUpdateOutcome(true, "")
	wantOutcome(t, first, updateOutcome{ok: true})
	if len(second) != 0 {
		t.Errorf("the second one was told %+v", <-second)
	}
}

// An update started from the panel reports to nobody, so the one who asks
// while it runs gets its result.
func TestSecondStartGetsTheResultNobodyWasWaitingFor(t *testing.T) {
	inPhase(t, "downloading")
	ch := make(chan updateOutcome, 1)
	_ = startSelfUpdate("0.62.0", outcomeTo(ch))
	reportSelfUpdateOutcome(false, "no space")
	wantOutcome(t, ch, updateOutcome{msg: "no space"})

	setUpdateStatus("restarting", 100, "")
	_ = startSelfUpdate("0.62.0", outcomeTo(ch))
	wantOutcome(t, ch, updateOutcome{ok: true})
}

func TestStartedUpdateReportsToWhoStartedIt(t *testing.T) {
	withAPI(t, releaseWithAsset)
	inPhase(t, "idle")
	stubUpdater(t)
	ch := make(chan updateOutcome, 1)
	if err := startSelfUpdate("0.62.0", outcomeTo(ch)); err != nil {
		t.Fatal(err)
	}
	reportSelfUpdateOutcome(true, "")
	wantOutcome(t, ch, updateOutcome{ok: true})
}

// NetPulse asking twice used to be told that the upgrade had failed.
func TestNetPulseAskingTwiceIsNotAFailure(t *testing.T) {
	inPhase(t, "installing")
	posts := make(chan string, 8)
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { posts <- r.URL.Path }))
	t.Cleanup(srv.Close)
	first := make(chan updateOutcome, 1)
	setSelfUpdateOutcomeHook(outcomeTo(first))

	upgradeForNetPulse(NetPulseConfig{Server: srv.URL, Slug: "rt", Token: "tok"}, "v9")
	if len(posts) != 0 {
		t.Errorf("NetPulse was told something about an upgrade that goes on: %s", <-posts)
	}
	reportSelfUpdateOutcome(true, "")
	wantOutcome(t, first, updateOutcome{ok: true})
}

// A restart that does nothing must not leave the panel unable to update.
func TestFailedRestartGivesTheTurnBack(t *testing.T) {
	inPhase(t, "restarting")
	old := updateRestartGrace
	updateRestartGrace = 0
	t.Cleanup(func() { updateRestartGrace = old })
	restartIntoUpdate(exec.Command("false"))
	st := GetSelfUpdateStatus()
	if st.Phase != "error" || !strings.Contains(st.Message, "did not restart") {
		t.Errorf("status = %+v, want an error that says it did not restart", st)
	}
}
