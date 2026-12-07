package modules

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Processes and startup (#1084). Both read the kernel's files instead of
// forking `ps` or `service`: the panel runs on a router where a menu entry
// that forks on paint is felt.
var (
	procDir  = "/proc"
	rcdDir   = "/etc/rc.d"
	initdDir = "/etc/init.d"
)

// ProcessEntry is one live process.
type ProcessEntry struct {
	PID      int    `json:"pid"`
	PPID     int    `json:"ppid"`
	Name     string `json:"name"`
	State    string `json:"state"`
	RSSKB    int64  `json:"rss_kb"`
	CPUTicks uint64 `json:"cpu_ticks"`
	Cmdline  string `json:"cmdline,omitempty"`
	// Kernel is true for threads with no command line: telling them apart
	// keeps the list readable on a router with dozens of kworker rows.
	Kernel bool `json:"kernel"`
}

type ProcessesProbe struct {
	Processes []ProcessEntry `json:"processes"`
	// Total is every process read, before the cap; Truncated says whether
	// the list below is shorter than that.
	Total     int    `json:"total"`
	Truncated bool   `json:"truncated"`
	Load1     string `json:"load1,omitempty"`
}

// ProbeProcesses reads /proc in one pass, sorts by RSS and caps the list.
func ProbeProcesses(limit int) ProcessesProbe {
	probe := ProcessesProbe{Processes: []ProcessEntry{}}
	entries, err := os.ReadDir(procDir)
	if err != nil {
		return probe
	}
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid <= 0 {
			continue
		}
		data, err := os.ReadFile(filepath.Join(procDir, e.Name(), "stat"))
		if err != nil {
			continue // the process went away between readdir and read
		}
		p, ok := parseProcessStat(string(data))
		if !ok {
			continue
		}
		if cmdline, err := os.ReadFile(filepath.Join(procDir, e.Name(), "cmdline")); err == nil {
			p.Cmdline = parseProcCmdline(string(cmdline))
		}
		p.Kernel = p.Cmdline == ""
		probe.Processes = append(probe.Processes, p)
	}
	probe.Total = len(probe.Processes)
	sort.Slice(probe.Processes, func(i, j int) bool {
		if probe.Processes[i].RSSKB != probe.Processes[j].RSSKB {
			return probe.Processes[i].RSSKB > probe.Processes[j].RSSKB
		}
		return probe.Processes[i].PID < probe.Processes[j].PID
	})
	if limit > 0 && len(probe.Processes) > limit {
		probe.Processes = probe.Processes[:limit]
		probe.Truncated = true
	}
	return probe
}

// parseProcessStat reads the fields of /proc/<pid>/stat that matter here. The
// comm field is in parentheses and may contain spaces or a closing paren, so
// the parse starts after the LAST ')' rather than splitting the whole line.
func parseProcessStat(content string) (ProcessEntry, bool) {
	open := strings.Index(content, "(")
	close := strings.LastIndex(content, ")")
	if open < 0 || close <= open {
		return ProcessEntry{}, false
	}
	pid, err := strconv.Atoi(strings.TrimSpace(content[:open]))
	if err != nil {
		return ProcessEntry{}, false
	}
	p := ProcessEntry{PID: pid, Name: content[open+1 : close]}
	fields := strings.Fields(content[close+1:])
	// fields[0] is the state, fields[1] the ppid, utime/stime are 11 and 12
	// after it, and rss is 21 after it (field numbers 3, 4, 14, 15 and 24 of
	// the stat line).
	if len(fields) < 22 {
		return ProcessEntry{}, false
	}
	p.State = fields[0]
	if ppid, err := strconv.Atoi(fields[1]); err == nil {
		p.PPID = ppid
	}
	utime, _ := strconv.ParseUint(fields[11], 10, 64)
	stime, _ := strconv.ParseUint(fields[12], 10, 64)
	p.CPUTicks = utime + stime
	if rss, err := strconv.ParseInt(fields[21], 10, 64); err == nil && rss > 0 {
		p.RSSKB = rss * 4 // st_rss is in pages, 4 KiB each on every target
	}
	return p, true
}

// parseProcCmdline joins the NUL-separated argv and trims it for the table.
func parseProcCmdline(raw string) string {
	parts := strings.Split(strings.TrimRight(raw, "\x00"), "\x00")
	out := strings.Join(parts, " ")
	out = strings.TrimSpace(out)
	if len(out) > 160 {
		out = out[:160]
	}
	return out
}

// StartupService is one init script with its boot symlinks.
type StartupService struct {
	Name string `json:"name"`
	// Enabled is true when an S* link exists: that is what rcS follows.
	Enabled bool   `json:"enabled"`
	SLink   string `json:"s_link,omitempty"`
	KLink   string `json:"k_link,omitempty"`
	// Script is false for a link whose /etc/init.d file is gone.
	Script bool `json:"script"`
}

type StartupProbe struct {
	Services []StartupService `json:"services"`
}

var reRcdLink = regexp.MustCompile(`^[SK][0-9]{2}(.+)$`)

// ProbeStartup lists the services that have a boot link, plus any init script
// that has none (a service that is installed and disabled).
func ProbeStartup() StartupProbe {
	probe := StartupProbe{Services: []StartupService{}}
	byName := map[string]*StartupService{}
	if entries, err := os.ReadDir(rcdDir); err == nil {
		for _, e := range entries {
			m := reRcdLink.FindStringSubmatch(e.Name())
			if m == nil {
				continue
			}
			svc := byName[m[1]]
			if svc == nil {
				svc = &StartupService{Name: m[1]}
				byName[m[1]] = svc
			}
			if strings.HasPrefix(e.Name(), "S") {
				svc.Enabled = true
				svc.SLink = e.Name()
			} else {
				svc.KLink = e.Name()
			}
		}
	}
	if entries, err := os.ReadDir(initdDir); err == nil {
		for _, e := range entries {
			if e.IsDir() || byName[e.Name()] != nil {
				continue
			}
			byName[e.Name()] = &StartupService{Name: e.Name()}
		}
	}
	for _, svc := range byName {
		if _, err := os.Stat(filepath.Join(initdDir, svc.Name)); err == nil {
			svc.Script = true
		}
		probe.Services = append(probe.Services, *svc)
	}
	sort.Slice(probe.Services, func(i, j int) bool { return probe.Services[i].Name < probe.Services[j].Name })
	return probe
}

var (
	reServiceName = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)
	// startupToggle runs the init script. A var so tests do not touch the
	// host's /etc/init.d.
	startupToggle = func(script, action string) error {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, script, action)
		cmd.WaitDelay = 5 * time.Second
		out, err := cmd.CombinedOutput()
		if err != nil {
			return fmt.Errorf("%s %s: %w (%s)", script, action, err, strings.TrimSpace(string(out)))
		}
		return nil
	}
)

// SetStartupEnabled enables or disables a service's boot link through its own
// init script, which is how rc.common writes the S*/K* pair. The result is
// verified by re-reading rc.d, and the inverse is run if it did not hold.
func SetStartupEnabled(name string, enabled bool) (StartupProbe, bool, error) {
	name = strings.TrimSpace(name)
	if !reServiceName.MatchString(name) {
		return ProbeStartup(), false, fmt.Errorf("invalid service name %q", name)
	}
	script := filepath.Join(initdDir, name)
	if _, err := os.Stat(script); err != nil {
		return ProbeStartup(), false, fmt.Errorf("no init script for %q", name)
	}
	action, undo := "disable", "enable"
	if enabled {
		action, undo = "enable", "disable"
	}
	if err := startupToggle(script, action); err != nil {
		return ProbeStartup(), false, err
	}
	probe := ProbeStartup()
	for _, svc := range probe.Services {
		if svc.Name != name {
			continue
		}
		if svc.Enabled == enabled {
			return probe, false, nil
		}
		if err := startupToggle(script, undo); err != nil {
			return probe, true, fmt.Errorf("%s stayed %v and the inverse failed: %w", name, !enabled, err)
		}
		return ProbeStartup(), true, fmt.Errorf("%s did not change state, reverted", name)
	}
	return probe, false, fmt.Errorf("%s has no startup state after %s", name, action)
}
