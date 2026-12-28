package modules

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode"
)

// Cron tasks for the panel's Services tab (#1209). It reads the root crontab
// at /etc/crontabs/root and lets the operator add and remove their own lines.
//
// What it never does: touch a line the panel did not create. A crontab on a
// router is full of package-managed jobs (banIP, DDNS, acme...) whose ordering
// and format matter; a line is editable from here only when it carries the
// panel's marker ("# netgrip-cron-<id>"). Everything else is listed read-only,
// flagged as managed by the system.
//
// A schedule is exactly five fields (busybox cron has no @reboot-style
// shortcuts in a portable way); the command is the rest of the line. Writes go
// through a temp file and a rename, and cron is restarted after, which is what
// poe.go already does for its own schedule.

// Vars so tests can point them at a temp dir.
var (
	cronRootPath = "/etc/crontabs/root"
	cronInitPath = "/etc/init.d/cron"
)

var cronMarkerPrefix = "# netgrip-cron-"

// poeInternalMarkerPrefix is the marker line poe.go writes above each of its
// tasks. It is bookkeeping, not a description somebody wrote (#1681).
const poeInternalMarkerPrefix = "netgrip-netgrip-poe-"

// CronTask is one line of the crontab, split into its parts.
type CronTask struct {
	// ID is the panel marker for a line this panel created; empty means the
	// line belongs to the system and is read-only here.
	ID          string `json:"id,omitempty"`
	Schedule    string `json:"schedule"`
	Command     string `json:"command"`
	Managed     bool   `json:"managed"`
	Raw         string `json:"raw"`
	Description string `json:"description,omitempty"` // the comment above it, if any
}

// CronProbe is the API view: the tasks and whether cron itself is installed.
type CronProbe struct {
	Applicable bool       `json:"applicable"`
	Tasks      []CronTask `json:"tasks"`
}

// cronScheduleField is the allowed shape of each of the five fields: digits,
// "*", ranges and step lists. It refuses a field with a shell metacharacter,
// which is how a bad schedule could become an injection.
var cronScheduleField = regexp.MustCompile(`^[0-9*/,\-]+$`)

// validCronSchedule checks five whitespace-separated fields.
func validCronSchedule(sched string) error {
	fields := strings.Fields(sched)
	if len(fields) != 5 {
		return fmt.Errorf("a schedule needs exactly 5 fields, like '0 4 * * *'")
	}
	for _, f := range fields {
		if !cronScheduleField.MatchString(f) {
			return fmt.Errorf("field %q is not a valid cron field", f)
		}
	}
	return nil
}

// parseCrontab reads the raw crontab text into tasks. A line keeps the last
// comment above it as its description; a variable assignment (SHELL=,
// PATH=...) is skipped since it is not a task. A task this panel created is
// flagged with its id from the marker line above it.
func parseCrontab(data string) []CronTask {
	tasks := []CronTask{}
	sc := bufio.NewScanner(strings.NewReader(data))
	sc.Buffer(make([]byte, 0, 64*1024), 256*1024)
	lastComment := ""
	pendingID := ""
	for sc.Scan() {
		line := sc.Text()
		trimmed := strings.TrimSpace(line)
		switch {
		case trimmed == "":
			lastComment = ""
		case strings.HasPrefix(trimmed, "#"):
			switch {
			case strings.HasPrefix(trimmed, cronMarkerPrefix):
				pendingID = strings.TrimPrefix(trimmed, cronMarkerPrefix)
			case strings.HasPrefix(trimmed, "# "+poeInternalMarkerPrefix):
				// A PoE schedule line owns a command like any other; its
				// marker is not what the user wrote as a description.
			default:
				lastComment = strings.TrimPrefix(trimmed, "#")
			}
		case strings.Contains(trimmed, "=") && !strings.Contains(trimmed, " ") && !strings.HasPrefix(trimmed, "*"):
			// SHELL=/bin/sh, PATH=...: environment, not a task.
		default:
			// A real task has the 5 schedule fields plus a command. Fields
			// tolerates tabs, but the command keeps its internal spaces, so it
			// is the raw line minus the first five fields.
			fs := strings.Fields(trimmed)
			if len(fs) < 6 {
				lastComment, pendingID = "", ""
				continue
			}
			schedule := strings.Join(fs[:5], " ")
			command := strings.TrimSpace(strings.Join(fs[5:], " "))
			t := CronTask{
				Schedule:    schedule,
				Command:     command,
				Raw:         trimmed,
				Description: strings.TrimSpace(lastComment),
				Managed:     pendingID != "",
				ID:          pendingID,
			}
			tasks = append(tasks, t)
			lastComment, pendingID = "", ""
		}
	}
	return tasks
}

// hasCron reports whether this router has cron at all. The service script says
// so, not the crontab: a fresh install ships the script and no crontab.
func hasCron() bool {
	_, err := os.Stat(cronInitPath)
	return err == nil
}

// readCronRoot returns the crontab. A missing file is an empty crontab; any
// other read error is returned, so a write never replaces a file that could
// not be read.
func readCronRoot() (string, error) {
	data, err := os.ReadFile(cronRootPath)
	if err != nil && !os.IsNotExist(err) {
		return "", err
	}
	return string(data), nil
}

// ProbeCron reads the crontab and reports the tasks.
func ProbeCron() CronProbe {
	if !hasCron() {
		return CronProbe{Applicable: false, Tasks: []CronTask{}}
	}
	data, err := readCronRoot()
	if err != nil {
		return CronProbe{Applicable: false, Tasks: []CronTask{}}
	}
	tasks := parseCrontab(data)
	sort.SliceStable(tasks, func(i, j int) bool {
		// Panel tasks first, then system ones, each in file order otherwise.
		return tasks[i].Managed && !tasks[j].Managed
	})
	return CronProbe{Applicable: true, Tasks: tasks}
}

// AddCronTask appends a task the panel owns, with a marker and an id.
func AddCronTask(schedule, command, description string) (CronProbe, error) {
	if err := validCronSchedule(schedule); err != nil {
		return ProbeCron(), err
	}
	command = strings.TrimSpace(command)
	if command == "" {
		return ProbeCron(), fmt.Errorf("a command is required")
	}
	// A task is one line of the crontab. The rest of a broken one would be a
	// line of its own, which the panel could not remove with the task.
	if strings.ContainsAny(schedule+command, "\r\n") {
		return ProbeCron(), fmt.Errorf("the schedule and the command must be a single line")
	}
	if !hasCron() {
		return ProbeCron(), fmt.Errorf("this router has no cron")
	}
	data, err := readCronRoot()
	if err != nil {
		return ProbeCron(), fmt.Errorf("cannot read the crontab: %w", err)
	}
	id := cronTaskID(schedule, command)
	if id == "" {
		return ProbeCron(), fmt.Errorf("could not build an id for the task")
	}
	var b strings.Builder
	b.WriteString(strings.TrimRight(data, "\n"))
	if b.Len() > 0 {
		// A blank line before the block: parseCrontab drops the pending
		// comment on it, so a description left behind by a removed task is
		// not taken for this one's.
		b.WriteString("\n\n")
	}
	if desc := strings.TrimSpace(description); desc != "" {
		// A description is a plain comment; strip newlines so it stays one.
		b.WriteString("# " + strings.ReplaceAll(desc, "\n", " ") + "\n")
	}
	b.WriteString(cronMarkerPrefix + id + "\n")
	b.WriteString(schedule + " " + command + "\n")
	if err := writeCronRoot(b.String()); err != nil {
		return ProbeCron(), err
	}
	_, _ = deadlineCombined(deadlineAction, cronInitPath, "restart")
	return ProbeCron(), nil
}

// RemoveCronTask removes a task this panel created, by its id. A task without
// an id (a system line) is refused: it is not the panel's to delete.
func RemoveCronTask(id string) (CronProbe, error) {
	if id == "" {
		return ProbeCron(), fmt.Errorf("only tasks created from the panel can be removed here")
	}
	data, err := readCronRoot()
	if err != nil {
		return ProbeCron(), fmt.Errorf("cannot read the crontab: %w", err)
	}
	lines := strings.Split(data, "\n")
	var out []string
	removed := false
	for i := 0; i < len(lines); i++ {
		// Only the first match: two identical tasks share an id, and the
		// operator asked to remove one.
		if !removed && strings.TrimSpace(lines[i]) == cronMarkerPrefix+id {
			removed = true
			// Drop the line under the marker only if it is the task the
			// marker was written for. Anything else there is not the panel's
			// (the task was deleted by hand): only the marker goes.
			if i+1 < len(lines) && cronLineHasID(lines[i+1], id) {
				i++
			}
			continue
		}
		out = append(out, lines[i])
	}
	if !removed {
		return ProbeCron(), fmt.Errorf("that task was not created from the panel")
	}
	if err := writeCronRoot(strings.Join(out, "\n")); err != nil {
		return ProbeCron(), err
	}
	_, _ = deadlineCombined(deadlineAction, cronInitPath, "restart")
	return ProbeCron(), nil
}

// cronTaskID makes a short, stable id out of the schedule and command. The
// same task added twice shares one id: RemoveCronTask takes them one at a
// time.
func cronTaskID(schedule, command string) string {
	sum := sha256.Sum256([]byte(schedule + "|" + command))
	return hex.EncodeToString(sum[:6])
}

// cronLineHasID reports whether line is the task AddCronTask wrote under the
// marker for id. The id was hashed from the schedule and the command as they
// were given, so the line is split back the same way (five fields, one space,
// the command) instead of normalising its spacing.
func cronLineHasID(line, id string) bool {
	rest := line
	for field := 0; field < 5; field++ {
		rest = strings.TrimLeftFunc(rest, unicode.IsSpace)
		end := strings.IndexFunc(rest, unicode.IsSpace)
		if end < 0 {
			return false
		}
		rest = rest[end:]
	}
	tail := strings.TrimLeftFunc(rest, unicode.IsSpace)
	start := len(line) - len(tail)
	command := strings.TrimSpace(tail)
	if command == "" || line[start-1] != ' ' {
		return false
	}
	return cronTaskID(line[:start-1], command) == id
}

func writeCronRoot(content string) error {
	if err := os.MkdirAll(filepath.Dir(cronRootPath), 0o755); err != nil {
		return err
	}
	return writeFileAtomic(cronRootPath, []byte(content))
}
