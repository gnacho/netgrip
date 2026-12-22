package modules

import (
	"os"
	"regexp"
	"strconv"
	"strings"
)

// Where is the firmware update, really? (#1430)
//
// `owut upgrade` does not flash anything for the first several minutes: it
// asks the ASU server to build an image for this exact package set, and that
// request waits in a global queue shared by every OpenWrt user. The wait is
// one minute or thirty, and the panel used to say the same indefinite
// sentence either way, so "queued behind two hundred builds" and "wedged"
// looked identical.
//
// The information was there the whole time. owut prints the queue position
// the ASU server returns in the x-queue-position header, the imagebuilder
// phase once the build starts, and a running split of time spent queueing
// versus building. NetGrip just could not see it, for two reasons that both
// had to be fixed:
//
//   - it ran `owut upgrade -q`, and -q decrements a verbosity that starts at
//     zero, so every one of those lines (all emitted at level 0) was dropped
//     before it reached the log.
//   - owut's own /tmp/owut-build-status.json is zero bytes while queued,
//     because the position travels in a response header and the 202 body is
//     empty, so polling that file instead would have shown nothing at all.
//
// With -q gone, owut's stdout already lands in /tmp/netgrip.upgrade.log,
// which the panel captures. Parsing it costs nothing and needs no second
// request to anyone. Two details make the output safe to parse: when stdout
// is not a terminal owut emits no colour and no cursor movement (it checks
// stdout_is_pipe), and download progress is off unless --progress-size is
// given, so the log grows by about two short lines every two seconds and
// nothing else.
type upgradePhase = string

// The phases, in the order they happen. Reported as keys, not sentences:
// the panel owns the wording and the translations.
const (
	phaseQueued      upgradePhase = "queued"
	phaseBuilding    upgradePhase = "building"
	phaseBuilt       upgradePhase = "built"
	phaseDownloaded  upgradePhase = "downloaded"
	phaseInstalling  upgradePhase = "installing"
	phaseBuildFailed upgradePhase = "build-failed"
)

// UpgradeProgress is what the card shows instead of an indefinite message.
type UpgradeProgress struct {
	// Phase is one of the constants above, empty when the log says nothing
	// recognisable yet (owut still resolving the package set, for example).
	Phase upgradePhase `json:"phase,omitempty"`
	// QueueAhead is how many builds are in front of this one. Negative means
	// "not known": the ASU server does not always send the header, and the
	// card then falls back to saying only that the build is queued. Zero is
	// a real answer and means next in line.
	QueueAhead int `json:"queue_ahead"`
	// BuilderStatus is the imagebuilder's own phase word ("setup"...), shown
	// verbatim because it comes from a server the panel does not model.
	BuilderStatus string `json:"builder_status,omitempty"`
	// The split owut reports: a build that spent 20 minutes queued and 30
	// seconds building is a busy server, not a slow one.
	TotalSeconds int `json:"total_seconds"`
	QueueSeconds int `json:"queue_seconds"`
	BuildSeconds int `json:"build_seconds"`
}

// Waiting reports whether the phase is one where there is genuinely nothing
// to do but wait on somebody else's server.
func (p UpgradeProgress) Waiting() bool {
	return p.Phase == phaseQueued || p.Phase == phaseBuilding
}

var (
	// "Status:   queued - 7 ahead of you". The count is optional on purpose:
	// without the x-queue-position header owut still prints the status, and
	// a missing number must degrade to "queued" rather than claim zero.
	reUpStatusQueued  = regexp.MustCompile(`^Status:\s+queued\b`)
	reUpQueueAhead    = regexp.MustCompile(`\b(\d+) ahead of you`)
	reUpStatusStarted = regexp.MustCompile(`^Status:\s+started\b(?:\s*-\s*(\S+))?`)
	// "Progress:  12s total =  12s in queue +   0s in build"
	reUpProgress = regexp.MustCompile(`^Progress:\s+(\d+)s total =\s+(\d+)s in queue \+\s+(\d+)s in build`)
	// "Build succeeded in  42s total =  12s in queue +  30s to build:"
	reUpBuildDone  = regexp.MustCompile(`^Build (succeeded|failed) in\s+(\d+)s total =\s+(\d+)s in queue \+\s+(\d+)s to build`)
	reUpImageSaved = regexp.MustCompile(`^Image saved\s*:`)
	reUpInstalling = regexp.MustCompile(`^Installing .* and rebooting`)
)

// parseUpgradeProgress reads owut's log and answers where the upgrade is.
//
// The log is append-only and chronological, so the phase is found by walking
// backwards and stopping at the first marker: the newest one is the current
// one. Timings are taken from the newest line that carries them, which may
// sit above the phase marker (the "Build succeeded" line is followed by the
// download), hence the two passes.
func parseUpgradeProgress(logText string) UpgradeProgress {
	p := UpgradeProgress{QueueAhead: -1}
	if strings.TrimSpace(logText) == "" {
		return p
	}
	lines := strings.Split(logText, "\n")

	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimRight(lines[i], " \t\r")
		switch {
		case reUpInstalling.MatchString(line):
			p.Phase = phaseInstalling
		case reUpImageSaved.MatchString(line):
			p.Phase = phaseDownloaded
		case reUpStatusQueued.MatchString(line):
			p.Phase = phaseQueued
			if m := reUpQueueAhead.FindStringSubmatch(line); m != nil {
				p.QueueAhead, _ = strconv.Atoi(m[1])
			}
		case reUpStatusStarted.MatchString(line):
			p.Phase = phaseBuilding
			if m := reUpStatusStarted.FindStringSubmatch(line); m != nil && m[1] != "" {
				p.BuilderStatus = m[1]
			}
		default:
			if m := reUpBuildDone.FindStringSubmatch(line); m != nil {
				if m[1] == "failed" {
					p.Phase = phaseBuildFailed
				} else {
					p.Phase = phaseBuilt
				}
			} else {
				continue
			}
		}
		break
	}

	// Timings: newest line that has them, wherever it sits.
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimRight(lines[i], " \t\r")
		if m := reUpProgress.FindStringSubmatch(line); m != nil {
			p.TotalSeconds, _ = strconv.Atoi(m[1])
			p.QueueSeconds, _ = strconv.Atoi(m[2])
			p.BuildSeconds, _ = strconv.Atoi(m[3])
			break
		}
		if m := reUpBuildDone.FindStringSubmatch(line); m != nil {
			p.TotalSeconds, _ = strconv.Atoi(m[2])
			p.QueueSeconds, _ = strconv.Atoi(m[3])
			p.BuildSeconds, _ = strconv.Atoi(m[4])
			break
		}
	}
	return p
}

// tailFile returns the last max bytes of a file without reading the rest.
// The upgrade log is polled every couple of seconds while owut works and it
// keeps growing, so reading it whole on every poll would mean re-reading
// minutes of history to look at the last two lines.
func tailFile(path string, max int) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return ""
	}
	size := info.Size()
	if size > int64(max) {
		if _, err := f.Seek(size-int64(max), 0); err != nil {
			return ""
		}
	}
	buf := make([]byte, max)
	n, _ := f.Read(buf)
	if n <= 0 {
		return ""
	}
	s := string(buf[:n])
	// A seek lands mid-line; drop the partial one so no parser sees half a
	// number. Only when something was actually cut off.
	if size > int64(max) {
		if i := strings.IndexByte(s, '\n'); i >= 0 {
			s = s[i+1:]
		}
	}
	return strings.TrimSpace(s)
}

// compactUpgradeLog collapses the repeated status/progress pairs owut prints
// while it waits, keeping only the last of each. Used for the failure detail:
// without it, a few hundred bytes of tail are all "queued, 7 ahead of you"
// and the line that actually says what broke is pushed out of view.
func compactUpgradeLog(logText string) string {
	lines := strings.Split(logText, "\n")
	var out []string
	var lastStatus, lastProgress string
	for _, line := range lines {
		trimmed := strings.TrimRight(line, " \t\r")
		switch {
		case strings.HasPrefix(trimmed, "Status:"):
			lastStatus = trimmed
		case reUpProgress.MatchString(trimmed):
			lastProgress = trimmed
		case strings.TrimSpace(trimmed) == "" || strings.TrimSpace(trimmed) == "--":
			// owut's own separators: noise in a one-line error detail.
		default:
			out = append(out, trimmed)
		}
	}
	if lastStatus != "" {
		out = append(out, lastStatus)
	}
	if lastProgress != "" {
		out = append(out, lastProgress)
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}
