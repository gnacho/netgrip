package modules

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

const owutUpgradeReady = `Version-from  25.12.0 r1
Version-to    25.12.1 r2
It is safe to proceed
`

const owutSameVersion = `Version-from  25.12.1 r2
Version-to    25.12.1 r2
It is safe to proceed
`

// updateSchedRig runs the real ticks of one scheduler against a fake clock.
// The jitter moves that clock instead of sleeping.
type updateSchedRig struct {
	t         *testing.T
	now       time.Time
	statePath string
	tick      func()
	setFail   func(bool)
	// owut replaces the fake owut with an arbitrary script, for the checks
	// that have to fail in a particular way (#1801). Only the firmware rig
	// has one.
	owut func(body string)
	// removeOwut takes it off the PATH entirely, which is the case of a
	// router where the package is simply not installed.
	removeOwut func()
}

func (r *updateSchedRig) state() map[string]any {
	r.t.Helper()
	data, err := os.ReadFile(r.statePath)
	if err != nil {
		r.t.Fatalf("read the state: %v", err)
	}
	out := map[string]any{}
	if err := json.Unmarshal(data, &out); err != nil {
		r.t.Fatal(err)
	}
	return out
}

func (r *updateSchedRig) unix(key string) int64 {
	r.t.Helper()
	v, _ := r.state()[key].(float64)
	return int64(v)
}

func (r *updateSchedRig) seed(state string) {
	r.t.Helper()
	if err := os.WriteFile(r.statePath, []byte(state), 0o600); err != nil {
		r.t.Fatal(err)
	}
	selfUpdateSchedCache = nil
}

// runs reports whether a tick at that moment gets as far as a check.
func (r *updateSchedRig) runs(at time.Time) bool {
	r.t.Helper()
	before, _ := os.ReadFile(r.statePath)
	r.now = at
	r.tick()
	after, _ := os.ReadFile(r.statePath)
	return string(before) != string(after)
}

func newUpdateSchedRig(t *testing.T, kind string, intervalH int) *updateSchedRig {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	if err := os.Mkdir(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	script := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	script("uci", `case "$3" in
*.enabled) echo 1 ;;
*.interval) echo `+strconv.Itoa(intervalH)+` ;;
*.window_start) echo 0 ;;
*.window_end) echo 24 ;;
esac
`)
	script("date", "echo 04\n")
	// No setsid here, so a firmware upgrade never starts.
	t.Setenv("PATH", bin)

	r := &updateSchedRig{t: t, now: time.Unix(1_800_000_000, 0), statePath: filepath.Join(dir, "state.json")}
	oldNow, oldSleep := updateSchedNow, updateSchedSleep
	oldSelf, oldSys, oldCache := selfUpdateStatePath, sysUpdateStatePath, selfUpdateSchedCache
	updateSchedNow = func() time.Time { return r.now }
	updateSchedSleep = func(time.Duration) { r.now = r.now.Add(5 * time.Minute) }
	selfUpdateSchedCache = nil
	t.Cleanup(func() {
		updateSchedNow, updateSchedSleep = oldNow, oldSleep
		selfUpdateStatePath, sysUpdateStatePath, selfUpdateSchedCache = oldSelf, oldSys, oldCache
	})

	switch kind {
	case "netgrip":
		selfUpdateStatePath = r.statePath
		resetUpdateState(t)
		fail := true
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			if fail {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			_, _ = w.Write([]byte(`{"tag_name":"v0.62.0"}`))
		}))
		t.Cleanup(srv.Close)
		oldAPI, oldPages := githubAPIURL, githubPagesReleaseURL
		githubAPIURL, githubPagesReleaseURL = srv.URL, srv.URL
		t.Cleanup(func() { githubAPIURL, githubPagesReleaseURL = oldAPI, oldPages })
		r.setFail = func(f bool) { fail = f }
		r.tick = func() { scheduledSelfUpdateTick("0.62.0") }
	case "firmware":
		sysUpdateStatePath = r.statePath
		oldState, oldLog := upgradeStatePath, upgradeLogPath
		upgradeStatePath = filepath.Join(dir, "upgrade.json")
		upgradeLogPath = filepath.Join(dir, "upgrade.log")
		t.Cleanup(func() { upgradeStatePath, upgradeLogPath = oldState, oldLog })
		r.setFail = func(f bool) {
			out := owutSameVersion
			if f {
				out = owutUpgradeReady
			}
			script("owut", "echo '"+out+"'\n")
		}
		r.setFail(true)
		r.owut = func(body string) { script("owut", body) }
		r.removeOwut = func() {
			t.Helper()
			if err := os.Remove(filepath.Join(bin, "owut")); err != nil {
				t.Fatal(err)
			}
		}
		r.tick = scheduledSysUpdateTick
	}
	return r
}

func forEachUpdateScheduler(t *testing.T, intervalH int, f func(t *testing.T, r *updateSchedRig)) {
	t.Helper()
	for _, kind := range []string{"netgrip", "firmware"} {
		t.Run(kind, func(t *testing.T) { f(t, newUpdateSchedRig(t, kind, intervalH)) })
	}
}

// The panel and the app show lastCheck as the time of the last check, so a
// failed run must store when it ran, not a moment picked to retry sooner.
func TestFailedUpdateRunKeepsTheRealTime(t *testing.T) {
	forEachUpdateScheduler(t, 168, func(t *testing.T, r *updateSchedRig) {
		r.tick()
		if res, _ := r.state()["lastResult"].(string); !strings.HasPrefix(res, "error") {
			t.Fatalf("lastResult = %q, want an error", res)
		}
		if got, want := r.unix("lastCheck"), r.now.Unix(); got != want {
			t.Fatalf("lastCheck is %d s before the attempt", want-got)
		}
	})
}

// The retry still comes an hour later, also after a restart of the panel, and
// a run that ends well goes back to the whole interval.
func TestFailedUpdateRunRetriesInAnHour(t *testing.T) {
	forEachUpdateScheduler(t, 168, func(t *testing.T, r *updateSchedRig) {
		r.tick()
		failedAt := r.now
		selfUpdateSchedCache = nil

		if r.runs(failedAt.Add(50 * time.Minute)) {
			t.Fatal("retried before the hour")
		}
		r.setFail(false)
		if !r.runs(failedAt.Add(time.Hour)) {
			t.Fatal("no retry after an hour")
		}
		if res := r.state()["lastResult"]; res != "up-to-date" {
			t.Fatalf("lastResult = %v, want up-to-date", res)
		}
		if _, ok := r.state()["retryAt"]; ok {
			t.Fatal("retryAt outlived the failure")
		}
		if got, want := r.unix("lastCheck"), r.now.Unix(); got != want {
			t.Fatalf("lastCheck = %d, want %d", got, want)
		}
		doneAt := r.now
		if r.runs(doneAt.Add(167 * time.Hour)) {
			t.Fatal("checked again before the interval")
		}
		if !r.runs(doneAt.Add(168 * time.Hour)) {
			t.Fatal("no check after the interval")
		}
	})
}

// State files written before retryAt existed keep their pace, the backdated
// lastCheck of a failed run included.
func TestUpdateStateWithoutRetryAt(t *testing.T) {
	forEachUpdateScheduler(t, 168, func(t *testing.T, r *updateSchedRig) {
		base := r.now
		backdated := base.Unix() - 167*3600
		r.seed(`{"lastCheck":` + strconv.FormatInt(backdated, 10) + `,"lastResult":"error: check failed","lastApply":7,"lastVersion":"v0.61.0"}`)
		if r.runs(base.Add(59 * time.Minute)) {
			t.Fatal("retried before the hour")
		}
		if !r.runs(base.Add(time.Hour)) {
			t.Fatal("no retry after an hour")
		}
		if st := r.state(); r.unix("lastApply") != 7 || st["lastVersion"] != "v0.61.0" {
			t.Fatalf("the rest of the state was lost: %v", st)
		}
	})
}
