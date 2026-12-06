package modules

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// AdGuard Home holds two copies of the filter data while it updates a list:
// it downloads the new one, parses it and swaps it with the old one. Memory
// use spikes 3 to 4 times during that window, and a list with millions of
// rules needs gigabytes the router does not have. The card shows the peak so
// the first sign is not an OOM crash.
const (
	adGuardMemoryWarnPercent = 60
	adGuardRulesWarnLimit    = 500_000
)

// Paths as variables so tests can point them at fixtures; production keeps
// the real locations.
var (
	procRoot    = "/proc"
	meminfoPath = "/proc/meminfo"
)

// adGuardProbeMemory is what /proc/<pid>/status says about one process.
type adGuardProbeMemory struct {
	RSSKB     int
	PeakRSSKB int
}

// adGuardProbeFilters is the size of the enabled blocklists.
type adGuardProbeFilters struct {
	Rules int
	Lists int
}

// adGuardProcessMemory finds the AdGuardHome process and reads its current
// and peak RSS. Reading /proc avoids pidof, which is another binary to trust.
func adGuardProcessMemory() adGuardProbeMemory {
	entries, err := os.ReadDir(procRoot)
	if err != nil {
		return adGuardProbeMemory{}
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if _, err := strconv.Atoi(e.Name()); err != nil {
			continue
		}
		comm, err := os.ReadFile(filepath.Join(procRoot, e.Name(), "comm"))
		if err != nil || strings.TrimSpace(string(comm)) != "AdGuardHome" {
			continue
		}
		status, err := os.ReadFile(filepath.Join(procRoot, e.Name(), "status"))
		if err != nil {
			continue
		}
		return parseProcStatus(string(status))
	}
	return adGuardProbeMemory{}
}

// parseProcStatus reads VmRSS and VmHWM (peak) from /proc/<pid>/status.
func parseProcStatus(status string) adGuardProbeMemory {
	var p adGuardProbeMemory
	for _, line := range strings.Split(status, "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		v, err := strconv.Atoi(f[1])
		if err != nil {
			continue
		}
		switch f[0] {
		case "VmRSS:":
			p.RSSKB = v
		case "VmHWM:":
			p.PeakRSSKB = v
		}
	}
	return p
}

// systemMemoryKB reads total and available memory from /proc/meminfo.
func systemMemoryKB() (totalKB, availableKB int) {
	raw, err := os.ReadFile(meminfoPath)
	if err != nil {
		return 0, 0
	}
	return parseMeminfo(string(raw))
}

func parseMeminfo(meminfo string) (totalKB, availableKB int) {
	for _, line := range strings.Split(meminfo, "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		v, err := strconv.Atoi(f[1])
		if err != nil {
			continue
		}
		switch f[0] {
		case "MemTotal:":
			totalKB = v
		case "MemAvailable:":
			availableKB = v
		}
	}
	return totalKB, availableKB
}

// adGuardFilterStatsNow counts the enabled lists and their rules. The block
// is read from AdGuard's own YAML and each list from its downloaded file, so
// the number matches what the resolver is really loading.
func adGuardFilterStatsNow() (adGuardProbeFilters, error) {
	return adGuardFilterStatsFrom(adGuardConfigPathNow())
}

func adGuardFilterStatsFrom(cfgPath string) (adGuardProbeFilters, error) {
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		return adGuardProbeFilters{}, err
	}
	ids := parseAdGuardFilters(string(raw))
	if len(ids) == 0 {
		return adGuardProbeFilters{}, nil
	}
	dir := adGuardFiltersDir(cfgPath)
	var f adGuardProbeFilters
	f.Lists = len(ids)
	for _, id := range ids {
		n, err := countFilterRules(filepath.Join(dir, fmt.Sprintf("%d.txt", id)))
		if err != nil {
			// A list that has not been downloaded yet counts as empty, not
			// as a failure of the whole probe.
			continue
		}
		f.Rules += n
	}
	return f, nil
}

// adGuardFiltersDir is where the downloaded lists live. The first candidate
// is the 25.12 layout (data next to the config), the others cover 24.10.
func adGuardFiltersDir(cfgPath string) string {
	candidates := []string{
		filepath.Join(filepath.Dir(cfgPath), "data", "filters"),
		"/etc/adguardhome/data/filters",
		"/var/lib/adguardhome/data/filters",
	}
	for _, dir := range candidates {
		if fi, err := os.Stat(dir); err == nil && fi.IsDir() {
			return dir
		}
	}
	return candidates[0]
}

// parseAdGuardFilters returns the ids of the enabled filters in the YAML
// block. It is a deliberately small parser: the block is a list of maps with
// a known shape, and pulling a YAML dependency for four keys is not worth it.
func parseAdGuardFilters(yaml string) []int {
	var ids []int
	inFilters := false
	enabled := false
	id := 0
	flush := func() {
		if enabled && id > 0 {
			ids = append(ids, id)
		}
		enabled = false
		id = 0
	}
	for _, line := range strings.Split(yaml, "\n") {
		if !inFilters {
			if strings.HasPrefix(line, "filters:") {
				inFilters = true
			}
			continue
		}
		if line == "" {
			continue
		}
		// A key at column zero closes the block.
		if !strings.HasPrefix(line, " ") && !strings.HasPrefix(line, "\t") {
			flush()
			break
		}
		t := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(t, "- enabled:"):
			flush()
			enabled = strings.EqualFold(strings.TrimSpace(strings.TrimPrefix(t, "- enabled:")), "true")
		case strings.HasPrefix(t, "id:"):
			if v, err := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(t, "id:"))); err == nil {
				id = v
			}
		}
	}
	if inFilters {
		flush()
	}
	return ids
}

// countFilterRules counts non-empty lines that are not comments. AdGuard uses
// ! for comments and also writes blank lines between sections.
func countFilterRules(path string) (int, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	n := 0
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "!") || strings.HasPrefix(line, "#") {
			continue
		}
		n++
	}
	return n, sc.Err()
}

func adGuardMemoryWarning(peakKB, totalKB int) bool {
	return totalKB > 0 && peakKB > 0 && peakKB*100 > totalKB*adGuardMemoryWarnPercent
}

func adGuardRulesWarning(rules int) bool {
	return rules > adGuardRulesWarnLimit
}

// adGuardMemoryAndFilters fills the AdGuard part of the DNS probe. The rule
// count reads several megabytes and is cached like the other package reads.
func adGuardMemoryAndFilters(c *DNSConfig) {
	mem := adGuardProcessMemory()
	c.AdGuardRSSKB = mem.RSSKB
	c.AdGuardPeakRSSKB = mem.PeakRSSKB
	c.AdGuardMemTotalKB, c.AdGuardMemAvailableKB = systemMemoryKB()
	if f, err := CachedRead("adguard-filters", time.Minute, adGuardFilterStatsNow); err == nil {
		c.AdGuardRules = f.Rules
		c.AdGuardLists = f.Lists
	}
	c.AdGuardMemoryWarning = adGuardMemoryWarning(c.AdGuardPeakRSSKB, c.AdGuardMemTotalKB)
	c.AdGuardRulesWarning = adGuardRulesWarning(c.AdGuardRules)
}
