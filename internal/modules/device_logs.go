package modules

import (
	"bufio"
	"regexp"
	"strings"
)

// DeviceLogEntry is one line of the system log, parsed.
type DeviceLogEntry struct {
	Timestamp string `json:"ts"`
	Facility  string `json:"facility"`
	Level     string `json:"level"`
	Tag       string `json:"tag"`
	Message   string `json:"message"`
}

// DeviceLogs is the read-only view of the ring buffer, newest last, the way
// logread prints it.
type DeviceLogs struct {
	Entries []DeviceLogEntry `json:"entries"`
	Total   int              `json:"total"`
	Error   string           `json:"error,omitempty"`
}

// `Thu Nov 26 17:33:14 2026 daemon.err netgrip[24843]: 2026/11/26 16:33:14 ok`
// The timestamp is free text so a kernel line without the usual prefix still
// yields a message instead of being dropped.
var reLogLine = regexp.MustCompile(`^([A-Z][a-z]{2} [A-Z][a-z]{2} +\d+ \d{2}:\d{2}:\d{2} \d{4})\s+(\w+)\.(\w+)\s+([^:]+):\s?(.*)$`)

// parseDeviceLog parses logread output. Lines that do not match are returned
// with the whole text as the message, so nothing is silently lost.
func parseDeviceLog(out string) []DeviceLogEntry {
	entries := []DeviceLogEntry{}
	sc := bufio.NewScanner(strings.NewReader(out))
	sc.Buffer(make([]byte, 0, 64*1024), 256*1024)
	for sc.Scan() {
		line := sc.Text()
		if strings.TrimSpace(line) == "" {
			continue
		}
		m := reLogLine.FindStringSubmatch(line)
		if m == nil {
			entries = append(entries, DeviceLogEntry{Level: "unknown", Message: line})
			continue
		}
		entries = append(entries, DeviceLogEntry{
			Timestamp: m[1],
			Facility:  m[2],
			Level:     m[3],
			Tag:       strings.TrimSpace(m[4]),
			Message:   m[5],
		})
	}
	return entries
}

// filterDeviceLog keeps the entries whose tag or message contains the term,
// case-insensitively. It runs in Go on purpose: logread -e takes a regex, and
// whatever the caller types must not be one.
func filterDeviceLog(entries []DeviceLogEntry, term string) []DeviceLogEntry {
	term = strings.ToLower(strings.TrimSpace(term))
	if term == "" {
		return entries
	}
	out := []DeviceLogEntry{}
	for _, e := range entries {
		if strings.Contains(strings.ToLower(e.Tag), term) ||
			strings.Contains(strings.ToLower(e.Message), term) {
			out = append(out, e)
		}
	}
	return out
}

// tailDeviceLog keeps the last n entries.
func tailDeviceLog(entries []DeviceLogEntry, n int) []DeviceLogEntry {
	if n <= 0 || n >= len(entries) {
		return entries
	}
	return entries[len(entries)-n:]
}

// ProbeDeviceLogs reads the ring buffer and returns the last `lines` entries
// that match `filter`. Read-only: nothing is rotated or cleared from here.
func ProbeDeviceLogs(lines int, filter string) *DeviceLogs {
	if lines <= 0 {
		lines = 200
	}
	if lines > 1000 {
		lines = 1000
	}
	out, err := deadlineOutput("logread")
	if err != nil {
		return &DeviceLogs{Entries: []DeviceLogEntry{}, Error: "logread failed: " + err.Error()}
	}
	entries := parseDeviceLog(string(out))
	total := len(entries)
	entries = filterDeviceLog(entries, filter)
	entries = tailDeviceLog(entries, lines)
	return &DeviceLogs{Entries: entries, Total: total}
}

// syslogLevels maps the syslog severity names to their numeric value (0 is
// the most severe), so the UI can ask for "this level or worse". unparsed
// lines get "unknown" and always pass a level filter, so nothing is hidden by
// a filter the operator did not aim at them.
var syslogLevels = map[string]int{
	"emerg": 0, "alert": 1, "crit": 2, "err": 3, "warning": 4,
	"notice": 5, "info": 6, "debug": 7,
}

// KernelLogLevel is the level a dmesg line is tagged with: the kernel has no
// syslog severity, but a single filter over both logs has to treat it evenly.
const KernelLogLevel = "kernel"

// parseKernelLog turns `dmesg` output into entries. The leading "[ 123.45]"
// timestamp is kept as the timestamp since boot; there is no facility, tag or
// level, so the tag is "kernel" and the message is the rest of the line.
func parseKernelLog(out string) []DeviceLogEntry {
	entries := []DeviceLogEntry{}
	sc := bufio.NewScanner(strings.NewReader(out))
	sc.Buffer(make([]byte, 0, 64*1024), 256*1024)
	for sc.Scan() {
		line := sc.Text()
		if strings.TrimSpace(line) == "" {
			continue
		}
		ts, msg := "", line
		if strings.HasPrefix(line, "[") {
			if end := strings.Index(line, "]"); end > 0 {
				ts = strings.TrimSpace(line[1:end])
				msg = strings.TrimSpace(line[end+1:])
			}
		}
		entries = append(entries, DeviceLogEntry{Timestamp: ts, Tag: "kernel", Level: KernelLogLevel, Message: msg})
	}
	return entries
}

// filterByLevel keeps entries at or above the given severity name (e.g. "err"
// keeps emerg..err). An empty or unknown level keeps everything.
func filterByLevel(entries []DeviceLogEntry, level string) []DeviceLogEntry {
	max, ok := syslogLevels[strings.ToLower(strings.TrimSpace(level))]
	if !ok {
		return entries
	}
	out := []DeviceLogEntry{}
	for _, e := range entries {
		if n, ok := syslogLevels[e.Level]; ok && n <= max {
			out = append(out, e)
		}
	}
	return out
}

// ProbeDeviceLogsKind reads either the syslog ring buffer or the kernel log,
// applies the text filter and the minimum level, and returns the last `lines`.
// Read-only: nothing is rotated or cleared from here.
func ProbeDeviceLogsKind(kind string, lines int, filter, minLevel string) *DeviceLogs {
	if lines <= 0 {
		lines = 200
	}
	if lines > 1000 {
		lines = 1000
	}
	var raw string
	if kind == "kernel" {
		out, err := deadlineOutput("dmesg")
		if err != nil {
			return &DeviceLogs{Entries: []DeviceLogEntry{}, Error: "dmesg failed: " + err.Error()}
		}
		raw = string(out)
	} else {
		out, err := deadlineOutput("logread")
		if err != nil {
			return &DeviceLogs{Entries: []DeviceLogEntry{}, Error: "logread failed: " + err.Error()}
		}
		raw = string(out)
	}

	var entries []DeviceLogEntry
	if kind == "kernel" {
		entries = parseKernelLog(raw)
	} else {
		entries = parseDeviceLog(raw)
	}
	total := len(entries)
	entries = filterDeviceLog(entries, filter)
	entries = filterByLevel(entries, minLevel)
	entries = tailDeviceLog(entries, lines)
	return &DeviceLogs{Entries: entries, Total: total}
}
