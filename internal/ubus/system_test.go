package ubus

import (
	"math"
	"testing"
)

func TestParseVmRSS(t *testing.T) {
	status := `Name:	netgrip
VmPeak:	   86720 kB
VmRSS:	   17824 kB
VmLck:	       0 kB
VmSwap:	       0 kB
`
	if got := parseVmRSS(status); got != 17824*1024 {
		t.Fatalf("parseVmRSS = %d, want %d", got, 17824*1024)
	}
	// Sin línea VmRSS → 0 (best-effort).
	if got := parseVmRSS("Name:	foo\nVmPeak:	   86720 kB\n"); got != 0 {
		t.Fatalf("parseVmRSS sin VmRSS = %d, want 0", got)
	}
	// Línea malformada → 0 (sin panic).
	if got := parseVmRSS("VmRSS:	no-number here\n"); got != 0 {
		t.Fatalf("parseVmRSS malformado = %d, want 0", got)
	}
}

func TestParseShmem(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want int64
	}{
		{"present", "MemTotal:       409600 kB\nShmem:           18432 kB\nMemAvailable:   247000 kB\n", 18432 * 1024},
		{"absent", "MemTotal:       409600 kB\nMemAvailable:   247000 kB\n", 0},
		{"malformed", "Shmem:   not-a-number kB\n", 0},
		{"empty", "", 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := parseShmem(c.in); got != c.want {
				t.Fatalf("parseShmem(%q) = %d, want %d", c.in, got, c.want)
			}
		})
	}
}

func TestTmpfsUsedPercent(t *testing.T) {
	cases := []struct {
		name string
		in   TmpfsInfo
		want int
	}{
		{"half", TmpfsInfo{Total: 100, Used: 50, Free: 50}, 50},
		{"empty", TmpfsInfo{}, 0},
		{"zero total", TmpfsInfo{Total: 0, Used: 10}, 0},
		{"full", TmpfsInfo{Total: 100, Used: 100}, 100},
		{"over clamps", TmpfsInfo{Total: 100, Used: 150}, 100},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.in.UsedPercent(); got != c.want {
				t.Fatalf("UsedPercent() = %d, want %d", got, c.want)
			}
		})
	}
}

func TestTmpfsWarning(t *testing.T) {
	cases := []struct {
		name string
		in   TmpfsInfo
		want bool
	}{
		{"below", TmpfsInfo{Total: 100, Used: 69}, false},
		{"at threshold", TmpfsInfo{Total: 100, Used: 70}, true},
		{"above", TmpfsInfo{Total: 100, Used: 71}, true},
		{"no total", TmpfsInfo{}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.in.TmpfsWarning(); got != c.want {
				t.Fatalf("TmpfsWarning() = %v, want %v", got, c.want)
			}
		})
	}
}

func TestAvailableFromRSS(t *testing.T) {
	cases := []struct {
		name              string
		total, rss, shmem int64
		want              int64
	}{
		{"plenty", 400, 100, 50, 250},
		{"clamped at zero", 400, 300, 200, 0},
		{"exact", 400, 300, 100, 0},
		{"no shmem", 400, 100, 0, 300},
		{"shmem alone", 400, 0, 200, 200},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := availableFromRSS(c.total, c.rss, c.shmem); got != c.want {
				t.Fatalf("availableFromRSS(%d, %d, %d) = %d, want %d", c.total, c.rss, c.shmem, got, c.want)
			}
		})
	}
}

func TestSafeBytes(t *testing.T) {
	cases := []struct {
		name   string
		bsize  int64
		blocks uint64
		want   int64
	}{
		{"normal", 4096, 1000, 4096000},
		{"zero blocks", 4096, 0, 0},
		{"zero bsize", 0, 1000, 0},
		{"negative bsize", -4096, 1000, 0},
		{"overflow clamps", 1 << 40, 1 << 40, math.MaxInt64},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := safeBytes(c.bsize, c.blocks); got != c.want {
				t.Fatalf("safeBytes(%d, %d) = %d, want %d", c.bsize, c.blocks, got, c.want)
			}
		})
	}
}
