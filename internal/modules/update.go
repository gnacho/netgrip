package modules

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// UpdateCheck is the parsed result of `owut check`.
type UpdateCheck struct {
	Available         bool     `json:"available"`
	SameVersion       bool     `json:"same_version"`
	OwutPresent       bool     `json:"owut_present"`
	VersionFrom       string   `json:"version_from"`
	VersionTo         string   `json:"version_to"`
	OutOfDatePkgs     int      `json:"out_of_date_packages"`
	Warnings          []string `json:"warnings"`
	SafeToProceed     bool     `json:"safe_to_proceed"`
	MissingPackages   []string `json:"missing_packages"`
	SafeWithReinstall bool     `json:"safe_with_reinstall"`
	IgnoredDefaults   []string `json:"ignored_defaults"`
	UpgradeStarted    bool     `json:"upgrade_started"`
	UpgradeError      string   `json:"upgrade_error,omitempty"`
}

var (
	reVersionFrom  = regexp.MustCompile(`(?m)^Version-from\s+(.+)$`)
	reVersionTo    = regexp.MustCompile(`(?m)^Version-to\s+(.+)$`)
	reOutOfDate    = regexp.MustCompile(`(?m)^(\d+) packages are out-of-date$`)
	reSafe         = regexp.MustCompile(`(?m)^It is safe to proceed`)
	reMissingPkg   = regexp.MustCompile(`(?m)^\s*(\S+)\s+\S+\s+missing to-version$`)
	reMissingCount = regexp.MustCompile(`(?m)^(\d+) packages missing in target version`)
)

// CheckUpdate runs `owut check -v` (read-only) and parses the report.
// The verbose variant also lists the packages missing in the target
// version, which is what lets us detect the "only netgrip is missing"
// case (locally installed package, unknown to the ASU server).
func CheckUpdate() *UpdateCheck {
	// An owut upgrade owns /tmp/owut-* while it runs and talking to the ASU
	// is slow: never run a second owut check on top of it. The panel only
	// needs to know the upgrade is in flight and which versions it moves.
	if st := ProbeUpgrade(); st.UpgradeStarted {
		rec, _ := readUpgradeState()
		same := rec.VersionFrom != "" && coreVersion(rec.VersionFrom) == coreVersion(rec.VersionTo)
		return &UpdateCheck{
			Warnings:        []string{},
			MissingPackages: []string{},
			IgnoredDefaults: []string{},
			OwutPresent:     true,
			UpgradeStarted:  true,
			VersionFrom:     rec.VersionFrom,
			VersionTo:       rec.VersionTo,
			SameVersion:     same,
			Available:       rec.VersionFrom != "" && !same,
		}
	}
	out, err := deadlineCombined(deadlineAction, "owut", "check", "-v")
	if err != nil && len(out) == 0 {
		return &UpdateCheck{OwutPresent: false, Warnings: []string{}, MissingPackages: []string{}, IgnoredDefaults: []string{}}
	}
	text := string(out)
	// Default packages the user replaced (e.g. wpad-openssl instead of
	// wpad-basic-mbedtls) show up as "not installed" in the default analysis
	// and make owut report errors. Re-run with them explicitly ignored so the
	// check answers with reality instead of staying unsafe forever.
	if missing, _ := parseDefaultAnalysis(text); len(missing) > 0 {
		args := append([]string{"check", "-v"}, ignoredDefaultsFlags(missing)...)
		if out2, _ := deadlineCombined(deadlineAction, "owut", args...); len(out2) > 0 && reVersionFrom.Match(out2) {
			text = string(out2)
		}
	}
	check := parseOwutCheck(text)
	st := ProbeUpgrade()
	check.UpgradeStarted = st.UpgradeStarted
	check.UpgradeError = st.UpgradeError
	return check
}

// parseOwutCheck turns the text of `owut check -v` into the API view.
func parseOwutCheck(text string) *UpdateCheck {
	check := &UpdateCheck{Warnings: []string{}, MissingPackages: []string{}, IgnoredDefaults: []string{}}
	check.OwutPresent = true
	if m := reVersionFrom.FindStringSubmatch(text); m != nil {
		check.VersionFrom = strings.TrimSpace(m[1])
	}
	if m := reVersionTo.FindStringSubmatch(text); m != nil {
		check.VersionTo = strings.TrimSpace(m[1])
	}
	if m := reOutOfDate.FindStringSubmatch(text); m != nil {
		check.OutOfDatePkgs, _ = strconv.Atoi(m[1])
	}
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(line, "WARNING:") {
			check.Warnings = append(check.Warnings, strings.TrimSpace(strings.TrimPrefix(line, "WARNING:")))
		}
	}
	for _, m := range reMissingPkg.FindAllStringSubmatch(text, -1) {
		check.MissingPackages = append(check.MissingPackages, m[1])
	}
	_, ignored := parseDefaultAnalysis(text)
	check.IgnoredDefaults = ignored
	check.SafeToProceed = reSafe.MatchString(text)
	// Safe with reinstall: the ONLY packages unknown to the ASU server are
	// netgrip itself. Those can be excluded from the image build
	// (owut -r netgrip) and reinstalled on first boot by the rc.local hook.
	check.SafeWithReinstall = !check.SafeToProceed && len(check.MissingPackages) > 0 && onlyNetgrip(check.MissingPackages)
	check.SameVersion = check.VersionFrom == "" || check.VersionTo == "" || coreVersion(check.VersionFrom) == coreVersion(check.VersionTo)
	// #1177: solo una release nueva de OpenWrt cuenta como actualización. Los
	// paquetes desactualizados se ignoran a propósito: el panel anuncia
	// únicamente firmware oficial, no el churn de paquetes.
	check.Available = !check.SameVersion
	return check
}

// parseDefaultAnalysis reads the "Default package analysis" table printed by
// `owut check -v` and returns the default packages that are not installed and
// the ones the user already ignored.
func parseDefaultAnalysis(text string) (missing, ignored []string) {
	missing, ignored = []string{}, []string{}
	inSection := false
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimRight(raw, "\r")
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "Default package analysis:") {
			inSection = true
			continue
		}
		if !inSection {
			continue
		}
		if trimmed == "" {
			inSection = false
			continue
		}
		if line == trimmed { // next section starts at column 0
			inSection = false
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 || fields[0] == "Default" {
			continue
		}
		switch strings.Join(fields[1:], " ") {
		case "not installed":
			missing = append(missing, fields[0])
		case "user ignored":
			ignored = append(ignored, fields[0])
		}
	}
	return missing, ignored
}

// ignoredDefaultsFlags builds the owut flag for the explicitly ignored
// default packages. owut accepts a comma or space separated list.
func ignoredDefaultsFlags(packages []string) []string {
	if len(packages) == 0 {
		return nil
	}
	return []string{"--ignored-defaults", strings.Join(packages, ",")}
}

// owutUpgradeArgs is the full command line for the detached upgrade.
func owutUpgradeArgs(withReinstall bool, ignoredDefaults []string) []string {
	// Deliberately not -q. owut's verbosity starts at zero and -q decrements
	// it, which dropped every level-0 line: the ASU queue position, the
	// imagebuilder phase and the queue/build time split. Those are the only
	// way to tell "queued behind two hundred builds" from "wedged" (#1430),
	// and they cost about two short lines every two seconds in the log.
	args := []string{"owut", "upgrade"}
	if withReinstall {
		args = append(args, "-r", "netgrip")
	}
	return append(args, ignoredDefaultsFlags(ignoredDefaults)...)
}

func onlyNetgrip(pkgs []string) bool {
	if len(pkgs) == 0 {
		return false
	}
	for _, p := range pkgs {
		if p != "netgrip" {
			return false
		}
	}
	return true
}

// coreVersion strips the trailing metadata (" (kernel ...)") so two
// revisions of the same release compare equal.
func coreVersion(v string) string {
	if i := strings.Index(v, " ("); i >= 0 {
		return strings.TrimSpace(v[:i])
	}
	return strings.TrimSpace(v)
}

// ErrUpgradeRunning is returned when an attended sysupgrade is already in
// flight: a second owut upgrade would only queue a duplicate build.
var ErrUpgradeRunning = errors.New("an upgrade is already in progress")

// UpgradeStatus is the cheap answer the panel polls while an upgrade runs.
// It never shells out: the full check costs an owut round trip to the ASU.
type UpgradeStatus struct {
	UpgradeStarted bool   `json:"upgrade_started"`
	UpgradeError   string `json:"upgrade_error,omitempty"`
	// Progress is where owut actually is while it runs (#1430): queued on
	// the ASU server and how far back, building, downloading or flashing.
	// Absent once the upgrade is no longer running.
	Progress *UpgradeProgress `json:"progress,omitempty"`
}

// upgradeState is the persisted record of the last attended sysupgrade. It
// lives in /tmp on purpose: the reboot that ends a successful upgrade clears
// it, and a failure stays readable until the next attempt or reboot.
type upgradeState struct {
	PID         int    `json:"pid,omitempty"`
	StartedAt   int64  `json:"started_at,omitempty"`
	FinishedAt  int64  `json:"finished_at,omitempty"`
	VersionFrom string `json:"version_from,omitempty"`
	VersionTo   string `json:"version_to,omitempty"`
	Error       string `json:"error,omitempty"`
}

var (
	upgradeStatePath = "/tmp/netgrip.upgrade.json"
	upgradeLogPath   = "/tmp/netgrip.upgrade.log"
	upgradeMu        sync.Mutex
)

func readUpgradeState() (upgradeState, bool) {
	data, err := os.ReadFile(upgradeStatePath)
	if err != nil {
		return upgradeState{}, false
	}
	var st upgradeState
	if err := json.Unmarshal(data, &st); err != nil {
		return upgradeState{}, false
	}
	return st, true
}

// upgradeProcessAlive checks both that the PID exists and that it is still
// owut: a stale marker whose PID got reused by anything else must not read as
// a running upgrade. Var so tests can pin the answer.
var upgradeProcessAlive = func(pid int) bool {
	if pid <= 0 {
		return false
	}
	proc, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	if err := proc.Signal(syscall.Signal(0)); err != nil {
		return false
	}
	comm, err := os.ReadFile(fmt.Sprintf("/proc/%d/comm", pid))
	return err == nil && strings.TrimSpace(string(comm)) == "owut"
}

// ProbeUpgrade reports whether owut is still working and, when it is not,
// the error recorded for the last failed attempt.
func ProbeUpgrade() UpgradeStatus {
	st, ok := readUpgradeState()
	if !ok {
		return UpgradeStatus{}
	}
	if st.PID > 0 {
		if upgradeProcessAlive(st.PID) {
			prog := parseUpgradeProgress(upgradeLogTail(upgradeProgressTail))
			return UpgradeStatus{UpgradeStarted: true, Progress: &prog}
		}
		// The process is gone and no reaper wrote a result: the panel was
		// restarted while owut ran, or the child was killed. Never claim the
		// upgrade is running when its PID is gone.
		if st.FinishedAt == 0 {
			return UpgradeStatus{UpgradeError: "the upgrade process exited before reporting a result"}
		}
	}
	return UpgradeStatus{UpgradeError: st.Error}
}

// upgradeProgressTail is how much of the log the progress parser needs: the
// phase and the timings live in the last few lines, and owut appends about
// 75 bytes every two seconds.
const upgradeProgressTail = 4096

func upgradeLogTail(max int) string {
	return tailFile(upgradeLogPath, max)
}

func reapUpgrade(cmd *exec.Cmd, startedAt int64, from, to string) {
	err := cmd.Wait()
	st := upgradeState{StartedAt: startedAt, FinishedAt: time.Now().Unix(), VersionFrom: from, VersionTo: to}
	if err != nil {
		// Compacted: without -q the tail is mostly repeated queue lines,
		// and the line that says what broke would be pushed out of view.
		detail := compactUpgradeLog(upgradeLogTail(upgradeProgressTail))
		if len(detail) > 400 {
			detail = strings.TrimSpace(detail[len(detail)-400:])
		}
		if detail != "" {
			st.Error = fmt.Sprintf("owut: %v: %s", err, detail)
		} else {
			st.Error = fmt.Sprintf("owut: %v", err)
		}
		log.Printf("netgrip: system upgrade failed: %s", st.Error)
	}
	if werr := writeJSONFile(upgradeStatePath, st); werr != nil {
		log.Printf("netgrip: system upgrade: cannot record the result: %v", werr)
	}
}

// StartUpgrade launches `owut upgrade -q` detached. When the only blocker
// is the locally installed netgrip package (unknown to the ASU server),
// it is excluded from the build with -r netgrip and restored from the
// files preserved by sysupgrade (see EnsureSurvival).
//
// unattended says whether the scheduler started this with nobody watching.
// It only travels as far as the preflight snapshot, which is where it
// matters: the post-boot check reports it so a failure at 04:00 reads as
// what it is (#1437).
func StartUpgrade(withReinstall bool, versionFrom, versionTo string, ignoredDefaults []string, unattended bool) error {
	upgradeMu.Lock()
	defer upgradeMu.Unlock()
	if ProbeUpgrade().UpgradeStarted {
		return ErrUpgradeRunning
	}
	if withReinstall {
		if err := EnsureSurvival(); err != nil {
			return fmt.Errorf("ensure survival: %w", err)
		}
	}
	args := owutUpgradeArgs(withReinstall, ignoredDefaults)
	logFile, err := os.OpenFile(upgradeLogPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("open owut log: %w", err)
	}
	// Deliberately no deadline: this starts the detached owut upgrade and
	// returns, so a CommandContext would kill the sysupgrade (#1046).
	cmd := exec.Command("setsid", args...)
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	err = cmd.Start()
	logFile.Close()
	if err != nil {
		return fmt.Errorf("start owut upgrade: %w", err)
	}
	startedAt := time.Now().Unix()
	st := upgradeState{PID: cmd.Process.Pid, StartedAt: startedAt, VersionFrom: versionFrom, VersionTo: versionTo}
	if err := writeJSONFile(upgradeStatePath, st); err != nil {
		// Not fatal: the upgrade still runs. Without the marker the panel
		// cannot tell it is in flight, so say so in the log.
		log.Printf("netgrip: system upgrade: cannot record the running upgrade: %v", err)
	}
	// Snapshot of the router as it is now, for the post-boot check to
	// compare against (#1437). Once the image is replaced there is no other
	// record of what used to be installed, so it has to happen here, and it
	// must never stop an upgrade the user asked for: a snapshot that cannot
	// be written only costs the verification, not the update.
	if err := WriteSysUpdatePreflight(versionFrom, versionTo, unattended); err != nil {
		log.Printf("netgrip: system upgrade: cannot record the preflight snapshot: %v", err)
	}
	// Reap the child so it does not stay as a zombie if it exits without
	// rebooting (an ASU error, a failed sysupgrade); the result is recorded
	// so the panel can stop claiming the upgrade is still running.
	go reapUpgrade(cmd, startedAt, versionFrom, versionTo)
	return nil
}

// sysupgradeConf is a variable so tests can point it at a temp file.
var sysupgradeConf = "/etc/sysupgrade.conf"

// survivalBinaryFiles keep the panel itself across a sysupgrade, so it comes
// back on first boot even though the apk package registry does not survive:
// the binary, the init script and the autostart symlink. Fully local: no
// download, no feed, works regardless of repo visibility.
//
// Only for installs whose new image does not bring NetGrip: on a feed
// install the preserved old binary would overwrite the one in the image.
var survivalBinaryFiles = []string{
	"/usr/sbin/netgrip",
	"/etc/init.d/netgrip",
	"/etc/rc.d/S99netgrip",
}

// survivalStateFiles are the state files outside /etc/config (#1929):
// without the tokens every paired phone gets a 401 and asks for the admin
// password again, the secret and the epoch keep the sessions valid, and the
// LAN state is the address an AP router needs to go back. They are data, so
// keeping them is right for every install type (#1937).
var survivalStateFiles = []string{
	"/etc/netgrip.tokens",
	"/etc/netgrip.secret",
	"/etc/netgrip.epoch",
	"/etc/netgrip-lan.json",
}

// survivalFiles is everything EnsureSurvival keeps.
var survivalFiles = append(slices.Clone(survivalBinaryFiles), survivalStateFiles...)

// EnsureSurvival lists the netgrip files in /etc/sysupgrade.conf so a
// sysupgrade (manual or via owut/ASU) preserves them and procd starts the
// panel on first boot. Idempotent; safe to call any time. The apk package
// registry itself does not survive, so a later `apk add` of a newer
// release reinstalls cleanly on top.
func EnsureSurvival() error {
	for _, f := range survivalFiles {
		if err := ensureLine(sysupgradeConf, f, ""); err != nil {
			return fmt.Errorf("sysupgrade.conf: %w", err)
		}
	}
	return nil
}

// EnsureStateSurvivalAtBoot lists the state files in /etc/sysupgrade.conf on
// every start. The postinst scripts only run when a package is installed, and
// EnsureSurvival only before a firmware upgrade the panel starts with a
// reinstall, so an opkg router that updates by replacing its binary, or a
// feed install, never got them and lost its paired phones on the next
// firmware upgrade (#1937). Only the state set: the binary set would make a
// feed install keep its old binary over the new image's. Off a router (dev
// machine, demo) there is no sysupgrade and nothing is written.
func EnsureStateSurvivalAtBoot() {
	if _, err := os.Stat(openwrtReleasePath); err != nil {
		return
	}
	for _, f := range survivalStateFiles {
		if err := ensureLine(sysupgradeConf, f, ""); err != nil {
			log.Printf("netgrip: sysupgrade.conf: %v", err)
			return
		}
	}
}

// ensureLine appends a line to a file when not already present. When
// beforeMarker is set and found, the line is inserted before it (rc.local
// ends with "exit 0" and the hook must run before that).
func ensureLine(path, line, beforeMarker string) error {
	data, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	content := string(data)
	for _, l := range strings.Split(content, "\n") {
		if strings.TrimSpace(l) == line {
			return nil
		}
	}
	var b strings.Builder
	inserted := false
	for _, l := range strings.Split(strings.TrimRight(content, "\n"), "\n") {
		if beforeMarker != "" && !inserted && strings.TrimSpace(l) == beforeMarker {
			b.WriteString(line + "\n")
			inserted = true
		}
		if l != "" || inserted {
			b.WriteString(l + "\n")
		}
	}
	if !inserted {
		b.WriteString(line + "\n")
		if beforeMarker != "" {
			b.WriteString(beforeMarker + "\n")
		}
	}
	return os.WriteFile(path, []byte(b.String()), 0o644)
}
