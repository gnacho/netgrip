package ubus

import (
	"encoding/json"
	"math"
	"os"
	"strconv"
	"strings"
	"syscall"
)

// SystemInfo mirrors `ubus call system info`. Load values are fixed-point
// (load * 65536), root/tmp are in KiB, memory in bytes.
type SystemInfo struct {
	Uptime int64     `json:"uptime"`
	Load   []float64 `json:"load"` // normalized to /proc/loadavg units
	Memory struct {
		Total     int64 `json:"total"`
		Free      int64 `json:"free"`
		Available int64 `json:"available"`
		Cached    int64 `json:"cached"`
		Buffered  int64 `json:"buffered"`
	} `json:"memory"`
	Root struct {
		Total int64 `json:"total"`
		Free  int64 `json:"free"`
	} `json:"root"`
	Tmpfs TmpfsInfo `json:"tmpfs"`
	Shmem int64     `json:"shmem"`
}

// TmpfsInfo is the /tmp filesystem. On OpenWrt /tmp is tmpfs, i.e. RAM, so a
// full /tmp is a full-RAM situation that the memory panel must not hide.
type TmpfsInfo struct {
	Total   int64 `json:"total"`
	Used    int64 `json:"used"`
	Free    int64 `json:"free"`
	Warning bool  `json:"warning"`
}

// tmpfsWarnPercent is the /tmp usage (of the tmpfs total) at which the panel
// warns. /tmp is RAM on OpenWrt, so this is memory pressure, not spare disk.
const tmpfsWarnPercent = 70

// UsedPercent returns the percentage of the tmpfs that is in use, clamped to
// 0..100 and 0 when Total is not positive.
func (t TmpfsInfo) UsedPercent() int {
	if t.Total <= 0 {
		return 0
	}
	pct := t.Used * 100 / t.Total
	if pct < 0 {
		return 0
	}
	if pct > 100 {
		return 100
	}
	return int(pct)
}

// TmpfsWarning reports whether /tmp is full enough to matter, matching the
// adGuardMemoryWarnPercent style: the backend owns the threshold, the panel
// only mirrors the boolean via the percentage it already receives.
func (t TmpfsInfo) TmpfsWarning() bool {
	return t.Total > 0 && t.Used*100 >= t.Total*tmpfsWarnPercent
}

// Paths as variables so tests can point them at fixtures; production keeps
// the real locations. /tmp exists on any Linux host, so statTmpfs runs
// everywhere, but the meminfo read is behind a var for non-OpenWrt machines.
var (
	tmpfsPath   = "/tmp"
	meminfoPath = "/proc/meminfo"
)

func GetSystemInfo() (*SystemInfo, error) {
	raw, err := Call("system", "info")
	if err != nil {
		return nil, err
	}
	var payload struct {
		Uptime int64   `json:"uptime"`
		Load   []int64 `json:"load"`
		Memory struct {
			Total     int64 `json:"total"`
			Free      int64 `json:"free"`
			Available int64 `json:"available"`
			Cached    int64 `json:"cached"`
			Buffered  int64 `json:"buffered"`
		} `json:"memory"`
		Root struct {
			Total int64 `json:"total"`
			Free  int64 `json:"free"`
		} `json:"root"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, err
	}
	info := &SystemInfo{Uptime: payload.Uptime}
	for _, l := range payload.Load {
		info.Load = append(info.Load, float64(l)/65536.0)
	}
	info.Memory = payload.Memory
	info.Root = payload.Root
	info.Tmpfs = statTmpfs()
	info.Shmem = readShmem()

	// /proc/meminfo is misleading on ubifs/overlay routers: MemAvailable is
	// pessimistic and the squashfs page cache is not counted as free, so
	// (total-available)/total overreports (75% when most is reclaimable
	// cache, still ~59% after discounting cached/sreclaimable). What a panel
	// user really wants is the memory held by processes. Report the used as
	// the sum of process VmRSS plus Shmem: tmpfs pages (like /tmp) count
	// against RAM but are not process RSS, so leaving Shmem out made the
	// panel report free memory while the kernel was OOM-killing processes. An
	// AP with ~70 MB of processes shows ~17% instead of an inflated figure.
	if rss := sumProcRSS(); rss > 0 {
		info.Memory.Available = availableFromRSS(info.Memory.Total, rss, info.Shmem)
	}
	return info, nil
}

// availableFromRSS computes the memory available for new allocations: total
// minus what processes and tmpfs-backed shared memory actually hold, clamped
// at 0 so a saturated box reports 0 instead of a negative number.
func availableFromRSS(total, rss, shmem int64) int64 {
	used := rss + shmem
	if used < 0 {
		used = 0
	}
	if total <= used {
		return 0
	}
	return total - used
}

// statTmpfs reports the /tmp filesystem usage. On OpenWrt /tmp is tmpfs, so
// these bytes are RAM; on a dev machine it is whatever /tmp is mounted as.
func statTmpfs() TmpfsInfo {
	var st syscall.Statfs_t
	if err := syscall.Statfs(tmpfsPath, &st); err != nil {
		return TmpfsInfo{}
	}
	total := safeBytes(int64(st.Bsize), st.Blocks)
	free := safeBytes(int64(st.Bsize), st.Bfree)
	used := total - free
	if used < 0 {
		used = 0
	}
	info := TmpfsInfo{Total: total, Used: used, Free: free}
	info.Warning = info.TmpfsWarning()
	return info
}

// safeBytes multiplies a block size by a block count, clamped to MaxInt64 so
// an absurd filesystem size cannot wrap into a negative number.
func safeBytes(bsize int64, blocks uint64) int64 {
	if bsize <= 0 || blocks == 0 {
		return 0
	}
	if blocks > uint64(math.MaxInt64)/uint64(bsize) {
		return math.MaxInt64
	}
	return bsize * int64(blocks)
}

// readShmem reads the tmpfs-backed shared memory from /proc/meminfo, in
// bytes. Returns 0 when the file is missing or malformed (best-effort).
func readShmem() int64 {
	raw, err := os.ReadFile(meminfoPath)
	if err != nil {
		return 0
	}
	return parseShmem(string(raw))
}

// parseShmem extracts the "Shmem:" value (in bytes) from a /proc/meminfo
// dump; returns 0 when the line is missing or malformed.
func parseShmem(meminfo string) int64 {
	for _, line := range strings.Split(meminfo, "\n") {
		if strings.HasPrefix(line, "Shmem:") {
			fields := strings.Fields(line)
			if len(fields) >= 2 {
				if v, err := strconv.ParseInt(fields[1], 10, 64); err == nil {
					return v * 1024
				}
			}
			return 0
		}
	}
	return 0
}

// sumProcRSS sums the VmRSS of every user-space process (/proc/<pid>/status),
// i.e. the memory actually held by processes (kernel page cache excluded).
func sumProcRSS() int64 {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return 0
	}
	var total int64
	for _, e := range entries {
		pid := e.Name()
		if !isDigits(pid) {
			continue
		}
		b, err := os.ReadFile("/proc/" + pid + "/status")
		if err != nil {
			continue
		}
		total += parseVmRSS(string(b))
	}
	return total
}

// parseVmRSS extracts the process VmRSS (in bytes) from a /proc/<pid>/status
// dump; returns 0 when the line is missing or malformed.
func parseVmRSS(status string) int64 {
	for _, line := range strings.Split(status, "\n") {
		if strings.HasPrefix(line, "VmRSS:") {
			fields := strings.Fields(line)
			if len(fields) >= 2 {
				if v, err := strconv.ParseInt(fields[1], 10, 64); err == nil {
					return v * 1024
				}
			}
			return 0
		}
	}
	return 0
}

func isDigits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return len(s) > 0
}
