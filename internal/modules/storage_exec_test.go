package modules

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

// The storage probes run under a deadline: a uci read behind a lock must not
// hold the request that asked (#1046).
func TestStorageProbeEnforcesDeadline(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "uci"), []byte("#!/bin/sh\nexec /bin/sleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)

	old := storageProbeTimeout
	storageProbeTimeout = 200 * time.Millisecond
	t.Cleanup(func() { storageProbeTimeout = old })

	start := time.Now()
	if got := storageServicePaths("minidlna"); len(got) != 0 {
		t.Fatalf("a hung uci must return no paths, got %v", got)
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("the probe took %s, the deadline did not cut the child", elapsed)
	}
}

// The conversion must not change what the parsers read: stdout only, split on
// whitespace as before.
func TestStorageProbeKeepsStdout(t *testing.T) {
	bin := t.TempDir()
	script := `#!/bin/sh
case "$*" in
  *media_dir) printf '/mnt/media\n/mnt/other\n' ;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "uci"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)

	got := storageServicePaths("minidlna")
	want := []string{"/mnt/media", "/mnt/other"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("storageServicePaths = %v, want %v", got, want)
	}
}
