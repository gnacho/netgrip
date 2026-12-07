package executor

import (
	"strings"
	"testing"
	"time"

	"github.com/gnacho/netgrip/internal/execx"
)

func shortenProbe(t *testing.T) {
	t.Helper()
	old := execx.Probe
	execx.Probe = 200 * time.Millisecond
	t.Cleanup(func() { execx.Probe = old })
}

// Snapshot runs while a config backup is taken: a wedged uci must cost the
// deadline, not the request (#1046).
func TestSnapshotEnforcesDeadline(t *testing.T) {
	fakeUCI(t, "exec /bin/sleep 30\n")
	shortenProbe(t)

	start := time.Now()
	if _, err := Snapshot("network"); err == nil {
		t.Fatal("a hung uci export must return an error")
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("Snapshot took %s, the deadline did not cut the child", elapsed)
	}
}

func TestSnapshotKeepsStdout(t *testing.T) {
	fakeUCI(t, "printf \"config interface 'lan'\\n\"; echo warning >&2\n")

	got, err := Snapshot("network")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "config interface 'lan'") {
		t.Fatalf("snapshot = %q, want the config text", got)
	}
	if strings.Contains(got, "warning") {
		t.Fatalf("snapshot = %q, stderr leaked into the config", got)
	}
}
