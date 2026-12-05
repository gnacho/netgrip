package modules

import (
	"os"
	"path/filepath"
	"testing"
)

const adGuardYAMLFixture = `http:
  address: 0.0.0.0:3000
filters:
  - enabled: true
    url: https://example.test/filter_1.txt
    name: AdGuard DNS filter
    id: 1
  - enabled: false
    url: https://example.test/filter_2.txt
    name: AdAway
    id: 2
  - enabled: true
    url: https://example.test/small.txt
    name: OISD Small
    id: 3
whitelist_filters: []
user_rules: []
dhcp:
  enabled: false
`

func TestParseAdGuardFilters(t *testing.T) {
	got := parseAdGuardFilters(adGuardYAMLFixture)
	want := []int{1, 3}
	if len(got) != len(want) {
		t.Fatalf("ids = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("ids = %v, want %v", got, want)
		}
	}
}

func TestParseAdGuardFiltersEmpty(t *testing.T) {
	if got := parseAdGuardFilters("filters: []\nuser_rules: []\n"); len(got) != 0 {
		t.Fatalf("ids = %v, want none", got)
	}
}

func TestCountFilterRules(t *testing.T) {
	path := filepath.Join(t.TempDir(), "1.txt")
	body := `! Title: test
! comment
# another comment

||ads.example^
||tracker.example^
@@||allowed.example^
0.0.0.0 blocked.example
`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	n, err := countFilterRules(path)
	if err != nil {
		t.Fatalf("count: %v", err)
	}
	if n != 4 {
		t.Fatalf("rules = %d, want 4", n)
	}
}

func TestParseProcStatus(t *testing.T) {
	status := `Name:	AdGuardHome
VmPeak:	 1700000 kB
VmSize:	 1665000 kB
VmHWM:	  240324 kB
VmRSS:	  165676 kB
Threads:	12
`
	got := parseProcStatus(status)
	if got.PeakRSSKB != 240324 || got.RSSKB != 165676 {
		t.Fatalf("memory = %+v, want peak 240324 and rss 165676", got)
	}
}

func TestParseMeminfo(t *testing.T) {
	meminfo := `MemTotal:         886556 kB
MemFree:          116128 kB
MemAvailable:     187696 kB
Buffers:           12345 kB
`
	total, available := parseMeminfo(meminfo)
	if total != 886556 || available != 187696 {
		t.Fatalf("total = %d, available = %d", total, available)
	}
}

func TestAdGuardMemoryWarning(t *testing.T) {
	if adGuardMemoryWarning(0, 886556) {
		t.Fatal("a zero peak is not a warning")
	}
	if adGuardMemoryWarning(531933, 886556) {
		t.Fatal("the exact 60 percent must not warn")
	}
	if !adGuardMemoryWarning(531934, 886556) {
		t.Fatal("just above 60 percent must warn")
	}
	if adGuardMemoryWarning(500000, 0) {
		t.Fatal("unknown total memory is not a warning")
	}
}

func TestAdGuardRulesWarning(t *testing.T) {
	if adGuardRulesWarning(500000) {
		t.Fatal("the exact limit must not warn")
	}
	if !adGuardRulesWarning(500001) {
		t.Fatal("above the limit must warn")
	}
}

func TestAdGuardFilterStatsFrom(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "adguardhome.yaml")
	if err := os.WriteFile(cfg, []byte(adGuardYAMLFixture), 0o600); err != nil {
		t.Fatal(err)
	}
	filters := filepath.Join(dir, "data", "filters")
	if err := os.MkdirAll(filters, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(filters, "1.txt"), []byte("||a.example^\n||b.example^\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(filters, "3.txt"), []byte("||c.example^\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := adGuardFilterStatsFrom(cfg)
	if err != nil {
		t.Fatalf("stats: %v", err)
	}
	if got.Lists != 2 || got.Rules != 3 {
		t.Fatalf("stats = %+v, want 2 lists and 3 rules", got)
	}
}

func TestAdGuardProcessMemory(t *testing.T) {
	dir := t.TempDir()
	pidDir := filepath.Join(dir, "123")
	if err := os.MkdirAll(pidDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pidDir, "comm"), []byte("AdGuardHome\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	status := "VmHWM:\t 240324 kB\nVmRSS:\t 165676 kB\n"
	if err := os.WriteFile(filepath.Join(pidDir, "status"), []byte(status), 0o600); err != nil {
		t.Fatal(err)
	}
	old := procRoot
	procRoot = dir
	t.Cleanup(func() { procRoot = old })

	got := adGuardProcessMemory()
	if got.PeakRSSKB != 240324 || got.RSSKB != 165676 {
		t.Fatalf("memory = %+v", got)
	}
}

func TestSystemMemoryKB(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "meminfo")
	if err := os.WriteFile(path, []byte("MemTotal: 886556 kB\nMemAvailable: 187696 kB\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := meminfoPath
	meminfoPath = path
	t.Cleanup(func() { meminfoPath = old })

	total, available := systemMemoryKB()
	if total != 886556 || available != 187696 {
		t.Fatalf("total = %d, available = %d", total, available)
	}
}
