package modules

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// The quota counters are read on every client list render: a wedged nft must
// cost the deadline, not the page (#1046).
func TestReadQuotaCountersEnforcesDeadline(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "nft"), []byte("#!/bin/sh\nexec /bin/sleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)

	old := deadlineProbe
	deadlineProbe = 200 * time.Millisecond
	t.Cleanup(func() { deadlineProbe = old })

	start := time.Now()
	if _, err := readQuotaCounters(); err == nil {
		t.Fatal("a hung nft must return an error")
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("readQuotaCounters took %s, the deadline did not cut the child", elapsed)
	}
}

// The conversion must not change what is parsed: `nft -j` output still reaches
// json.Unmarshal untouched.
func TestReadQuotaCountersKeepsStdout(t *testing.T) {
	bin := t.TempDir()
	script := "#!/bin/sh\nprintf '{\"nftables\":[]}\\n'; echo warning >&2\n"
	if err := os.WriteFile(filepath.Join(bin, "nft"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)

	counters, err := readQuotaCounters()
	if err != nil {
		t.Fatalf("readQuotaCounters = %v, want no error from valid JSON", err)
	}
	if len(counters) != 0 {
		t.Fatalf("counters = %v, want an empty table", counters)
	}
}

// banip reads its global options on every Probes page render: a wedged uci
// must cost the deadline, not the page (#1046).
func TestBanipGlobalEnforcesDeadline(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "uci"), []byte("#!/bin/sh\nexec /bin/sleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)

	old := deadlineProbe
	deadlineProbe = 200 * time.Millisecond
	t.Cleanup(func() { deadlineProbe = old })

	start := time.Now()
	if opts := banipGlobal(); opts != nil {
		t.Fatalf("a hung uci must return no options, got %v", opts)
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("banipGlobal took %s, the deadline did not cut the child", elapsed)
	}
}

// The conversion must not change the parsed result: the same `uci show` text
// still ends up as section options.
func TestBanipGlobalKeepsParsing(t *testing.T) {
	bin := t.TempDir()
	script := "#!/bin/sh\nprintf \"banip.global=banip\\nbanip.global.enabled='1'\\n\"\n"
	if err := os.WriteFile(filepath.Join(bin, "uci"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)

	opts := banipGlobal()
	if opts == nil {
		t.Fatal("banipGlobal returned nil for valid uci output")
	}
	if !optHas(opts, "enabled", "1") {
		t.Fatalf("opts = %v, want enabled=1", opts)
	}
}
