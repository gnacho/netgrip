package modules

import (
	"context"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

// DFS radar events (#1052). A 5 GHz radio in a DFS channel stops transmitting
// when the driver hears a radar pulse and moves to another channel, and until
// now nothing in the panel showed it: the AP just "went quiet" and came back
// elsewhere. The drivers log the detection with different words, so the parser
// accepts every shape seen in the field and keeps the raw line for the rest.

// RadarEvent is one detection, newest first in a RadarReport.
type RadarEvent struct {
	Time    string `json:"time,omitempty"`
	Device  string `json:"device,omitempty"`
	Channel int    `json:"channel,omitempty"`
	FreqMHz int    `json:"freq_mhz,omitempty"`
	Line    string `json:"line"`
}

type RadarReport struct {
	Events []RadarEvent `json:"events"`
	// LogRead is false when the system log could not be read at all, so the
	// UI can say "unavailable" instead of "no detections".
	LogRead bool `json:"log_read"`
}

var (
	reRadarLine = regexp.MustCompile(`(?i)radar.*detect|dfs-radar-detected`)
	reRadarFreq = regexp.MustCompile(`(?i)(?:on\s+|freq[=: ]+)([0-9]{4,5})\s*(?:mhz)?`)
	reRadarChan = regexp.MustCompile(`(?i)(?:channel\s+|chan[=: ]+)([0-9]{1,3})\b`)
	reRadarDev  = regexp.MustCompile(`(wlan[0-9]+|phy[0-9]+|[a-z0-9_.-]+wifi)`)
	reSyslogTS  = regexp.MustCompile(`^([A-Z][a-z]{2} [A-Z][a-z]{2} +[0-9]+ [0-9]{2}:[0-9]{2}:[0-9]{2} [0-9]{4})`)
)

// parseRadarLog finds radar detections in syslog or dmesg text, newest first,
// capped at limit.
func parseRadarLog(out string, limit int) []RadarEvent {
	events := []RadarEvent{}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || !reRadarLine.MatchString(line) {
			continue
		}
		e := RadarEvent{Line: line}
		if m := reSyslogTS.FindStringSubmatch(line); m != nil {
			e.Time = m[1]
		}
		if m := reRadarChan.FindStringSubmatch(line); m != nil {
			e.Channel = atoiSafe(m[1])
		}
		if m := reRadarFreq.FindStringSubmatch(line); m != nil {
			e.FreqMHz = atoiSafe(m[1])
		}
		if m := reRadarDev.FindStringSubmatch(line); m != nil {
			e.Device = strings.TrimSuffix(m[1], ".wifi")
		}
		events = append(events, e)
	}
	// Syslog keeps its own order (oldest first) and so does dmesg, so reverse
	// it: the card shows the newest detection first.
	for i, j := 0, len(events)-1; i < j; i, j = i+1, j-1 {
		events[i], events[j] = events[j], events[i]
	}
	if limit > 0 && len(events) > limit {
		events = events[:limit]
	}
	return events
}

func atoiSafe(s string) int {
	n := 0
	for _, r := range s {
		if r < '0' || r > '9' {
			return n
		}
		n = n*10 + int(r-'0')
	}
	return n
}

// ProbeRadarEvents reads the system log and reports its radar detections. The
// command runs under the probe deadline, so a wedged logread cannot hold the
// request (#1046).
func ProbeRadarEvents(limit int) RadarReport {
	// 10 s, the same bound the rest of the probes use (#1046).
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "logread").Output()
	if err != nil && len(out) == 0 {
		// busybox logread may not exist in a stripped image: report it.
		return RadarReport{Events: []RadarEvent{}, LogRead: false}
	}
	return RadarReport{Events: parseRadarLog(string(out), limit), LogRead: true}
}

// radarLimit is how many detections the card shows. A radio that bounces
// between channels can log a burst, and the card is not a log viewer.
const radarLimit = 10

// RadarEventsForPanel is the entry point the HTTP handler uses.
func RadarEventsForPanel() RadarReport {
	return ProbeRadarEvents(radarLimit)
}
