package modules

import (
	"encoding/json"
	"errors"
	"log"
	"math/rand"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Actualización del sistema programada (#640): el firmware (owut/ASU) se
// comprueba y se aplica solo dentro de una ventana, igual que el self-update
// de NetGrip pero con dos diferencias que mandan:
//
//   - Un upgrade de firmware REINICIA el router. Por eso la ventana por
//     defecto es de madrugada y el intervalo semanal.
//   - Nunca se aplica a ciegas: si owut dice que hay paquetes que se
//     perderían y no hay forma de conservarlos (safe_with_reinstall), se
//     salta y se deja anotado el motivo. NetGrip sobrevive porque sus
//     ficheros van en /etc/sysupgrade.conf (EnsureSurvival).
//
// La configuración vive en UCI (netgrip.sysupdate.*) y el estado en
// /etc/netgrip/sysupdate-state.json.

var sysUpdateStatePath = "/etc/netgrip/sysupdate-state.json"

// Clock and jitter of both update schedulers, stubbed in tests.
var (
	updateSchedNow   = time.Now
	updateSchedSleep = time.Sleep
)

// SysUpdateConfig is the user-facing schedule for the firmware update.
type SysUpdateConfig struct {
	Enabled     bool `json:"enabled"`
	IntervalH   int  `json:"intervalHours"`
	WindowStart int  `json:"windowStart"`
	WindowEnd   int  `json:"windowEnd"`
}

// SysUpdateState is what the scheduler remembers between runs.
type SysUpdateState struct {
	LastCheck   int64  `json:"lastCheck"`
	LastResult  string `json:"lastResult"` // up-to-date | applied <ver> | blocked: ... | error: ...
	LastApply   int64  `json:"lastApply"`
	LastVersion string `json:"lastVersion"`
	RetryAt     int64  `json:"retryAt,omitempty"` // only after a failure
}

// SysUpdateSchedule is the API view.
type SysUpdateSchedule struct {
	Config SysUpdateConfig `json:"config"`
	State  SysUpdateState  `json:"state"`
	// Health is the verdict of the last post-upgrade check (#1437), absent
	// until this router has been upgraded by the panel at least once.
	Health *SysUpdateHealth `json:"health,omitempty"`
}

func (c SysUpdateConfig) normalized() SysUpdateConfig {
	if c.IntervalH <= 0 {
		c.IntervalH = 168
	}
	if c.IntervalH > 24*30 {
		c.IntervalH = 24 * 30
	}
	if c.WindowStart < 0 || c.WindowStart > 23 {
		c.WindowStart = 3
	}
	if c.WindowEnd < 0 || c.WindowEnd > 24 || c.WindowEnd == c.WindowStart {
		c.WindowEnd = c.WindowStart + 2
		if c.WindowEnd > 24 {
			c.WindowEnd -= 24
		}
	}
	return c
}

func (c SysUpdateConfig) inWindow(hour int) bool {
	if c.WindowStart == c.WindowEnd {
		return true
	}
	if c.WindowStart < c.WindowEnd {
		return hour >= c.WindowStart && hour < c.WindowEnd
	}
	return hour >= c.WindowStart || hour < c.WindowEnd
}

func sysUpdateUCIGet(opt string) string {
	out, err := deadlineOutput("uci", "-q", "get", "netgrip.sysupdate."+opt)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// ReadSysUpdateConfig loads the schedule with safe defaults: disabled until
// the user asks for it, weekly, 03:00-05:00 local.
func ReadSysUpdateConfig() SysUpdateConfig {
	c := SysUpdateConfig{Enabled: false, IntervalH: 168, WindowStart: 3, WindowEnd: 5}
	if v := sysUpdateUCIGet("enabled"); v != "" {
		c.Enabled = v == "1"
	}
	if n, err := strconv.Atoi(sysUpdateUCIGet("interval")); err == nil && n > 0 {
		c.IntervalH = n
	}
	if n, err := strconv.Atoi(sysUpdateUCIGet("window_start")); err == nil {
		c.WindowStart = n
	}
	if n, err := strconv.Atoi(sysUpdateUCIGet("window_end")); err == nil {
		c.WindowEnd = n
	}
	return c.normalized()
}

// WriteSysUpdateConfig persists the schedule in UCI.
func WriteSysUpdateConfig(c SysUpdateConfig) (SysUpdateConfig, error) {
	c = c.normalized()
	sets := []string{
		"netgrip.sysupdate=sysupdate",
		"netgrip.sysupdate.enabled=" + map[bool]string{true: "1", false: "0"}[c.Enabled],
		"netgrip.sysupdate.interval=" + strconv.Itoa(c.IntervalH),
		"netgrip.sysupdate.window_start=" + strconv.Itoa(c.WindowStart),
		"netgrip.sysupdate.window_end=" + strconv.Itoa(c.WindowEnd),
	}
	for _, s := range sets {
		if out, err := deadlineCombined(deadlineAction, "uci", "set", s); err != nil {
			return c, errors.New("uci set " + s + ": " + strings.TrimSpace(string(out)))
		}
	}
	if out, err := deadlineCombined(deadlineAction, "uci", "commit", "netgrip"); err != nil {
		return c, errors.New("uci commit netgrip: " + strings.TrimSpace(string(out)))
	}
	return c, nil
}

var sysUpdateMu sync.Mutex

func sysUpdateSchedState() SysUpdateState {
	sysUpdateMu.Lock()
	defer sysUpdateMu.Unlock()
	var st SysUpdateState
	if data, err := os.ReadFile(sysUpdateStatePath); err == nil {
		_ = json.Unmarshal(data, &st)
	}
	return st
}

// saveSysUpdateState writes the scheduler state atomically-ish (small file,
// tmpfs or overlay; a partial write is only a lost "last check").
func saveSysUpdateState(st SysUpdateState) {
	sysUpdateMu.Lock()
	defer sysUpdateMu.Unlock()
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return
	}
	tmp := sysUpdateStatePath + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return
	}
	_ = os.Rename(tmp, sysUpdateStatePath)
}

// checkAnswered reports whether owut actually answered, which is not the same
// question as whether it found an upgrade (#1801).
//
// CheckUpdate never returns nil, and a check that could not run comes back with
// Available false and SameVersion true - SameVersion is set from an empty
// VersionFrom - so the scheduler used to file "up-to-date" for a check that
// knew nothing, and then waited the whole interval, a week by default. The
// hourly retry, which already exists, never started.
//
// The signal is the absence of the version lines, NOT an error in the output.
// owut prints Version-from and Version-to on every successful check, including
// one that finds the same version on both sides, and it prints them after
// reporting unrelated errors: on the router this was measured against, owut
// exits 0 and reports a 404 on a package feed before listing both versions.
// Treating any "ERROR:" as a failed check would file an error for a router that
// is checking perfectly well.
//
// An upgrade in flight is answered by definition: CheckUpdate returns early
// with the state of that upgrade and never runs owut, so its empty version
// fields mean "not asked", not "no answer".
func checkAnswered(c *UpdateCheck) bool {
	if c.UpgradeStarted {
		return true
	}
	if !c.OwutPresent {
		return false
	}
	return c.VersionFrom != ""
}

// sysUpdateAction decides what to do with a check result. A firmware upgrade
// reboots the router, so the scheduler only applies it when owut says it is
// safe, or when the only blocker is packages that can be preserved with -r
// (netgrip among them). Anything else is reported, never forced.
func sysUpdateAction(c *UpdateCheck) (action string, withReinstall bool) {
	if c == nil || !checkAnswered(c) {
		return "error", false
	}
	if !c.Available || c.SameVersion {
		return "up-to-date", false
	}
	if c.SafeToProceed {
		return "apply", false
	}
	if c.SafeWithReinstall {
		return "apply", true
	}
	return "blocked", false
}

// SysUpdateScheduleOf returns config + state for the API.
func SysUpdateScheduleOf() SysUpdateSchedule {
	return SysUpdateSchedule{Config: ReadSysUpdateConfig(), State: sysUpdateSchedState(), Health: SysUpdateHealthOf()}
}

// StartSysUpdateScheduler runs the loop: every 20 minutes it checks whether
// the window is open and the interval elapsed, then checks for a firmware
// update and applies it when it is safe.
func StartSysUpdateScheduler() {
	log.Printf("netgrip: scheduled system update started")
	go func() {
		for {
			scheduledSysUpdateTick()
			time.Sleep(20 * time.Minute)
		}
	}()
}

// retryAfterFailure is how long a failed scheduled run waits before trying
// again. Without it, one transient failure would push the next attempt a
// whole interval away (a week, on the default).
const retryAfterFailure = int64(3600)

// updateRetryAt returns when a run that failed at now is tried again, or 0
// when it did not fail.
func updateRetryAt(now int64, failed bool) int64 {
	if !failed {
		return 0
	}
	return now + retryAfterFailure
}

// updateCheckDue reports whether a scheduled run is due: at retryAt after a
// failure, one interval after the last check otherwise. State files older than
// retryAt carry a backdated lastCheck after a failure, which still works here.
func updateCheckDue(now, lastCheck, retryAt int64, intervalH int) bool {
	if retryAt > 0 {
		return now >= retryAt
	}
	return lastCheck <= 0 || now-lastCheck >= int64(intervalH)*3600
}

func scheduledSysUpdateTick() {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("netgrip: scheduled system update recovered: %v", r)
		}
	}()
	cfg := ReadSysUpdateConfig()
	if !cfg.Enabled || !cfg.inWindow(routerLocalHour()) {
		return
	}
	st := sysUpdateSchedState()
	now := updateSchedNow().Unix()
	if !updateCheckDue(now, st.LastCheck, st.RetryAt, cfg.IntervalH) {
		return
	}

	// Jitter para que una flota no pida imagen a la vez.
	updateSchedSleep(time.Duration(rand.Intn(8*60)) * time.Second)

	st.LastCheck = updateSchedNow().Unix()
	check := CheckUpdate()
	action, withReinstall := sysUpdateAction(check)
	failed := false
	switch action {
	case "error":
		st.LastResult = "error: check failed"
		failed = true
	case "up-to-date":
		st.LastResult = "up-to-date"
	case "blocked":
		// Faltan paquetes que no se pueden conservar: un upgrade dejaría el
		// router sin algo que el usuario instaló. Se avisa y no se toca.
		st.LastResult = "blocked: missing packages"
	case "apply":
		// withReinstall solo cuando hace falta conservar paquetes propios
		// (netgrip entre ellos): EnsureSurvival deja sus ficheros en
		// /etc/sysupgrade.conf, así que el panel vuelve tras el reinicio.
		if err := StartUpgrade(withReinstall, check.VersionFrom, check.VersionTo, check.IgnoredDefaults, true); err != nil {
			st.LastResult = "error: " + err.Error()
			failed = true
		} else {
			st.LastResult = "applied " + strings.TrimPrefix(check.VersionTo, "v")
			st.LastApply = updateSchedNow().Unix()
			st.LastVersion = check.VersionTo
			log.Printf("netgrip: scheduled system update to %s started (reboot follows)", check.VersionTo)
		}
	}
	st.RetryAt = updateRetryAt(now, failed)
	saveSysUpdateState(st)
}
