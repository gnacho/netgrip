package modules

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A package query that never answers must cost its deadline, not the page
// that asked (#1046).
func TestProbeRespectsDeadline(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "apk"), []byte("#!/bin/sh\nexec /bin/sleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)

	old := probeTimeout
	probeTimeout = 200 * time.Millisecond
	t.Cleanup(func() { probeTimeout = old })

	start := time.Now()
	if _, err := probeOutput("apk", "info", "-e", "curl"); err == nil {
		t.Fatal("a hung probe must return an error")
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("probe took %s, the deadline did not cut the child", elapsed)
	}
}
