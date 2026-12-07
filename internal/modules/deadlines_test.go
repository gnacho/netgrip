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
