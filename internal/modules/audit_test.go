package modules

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sync"
	"testing"
)

// The file has to hold what the panel holds in memory once every request has
// returned (#1598): after a restart it is the only copy left.
func TestConcurrentAuditWritesLeaveTheWholeLogOnDisk(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.json")
	t.Cleanup(SetAuditPathForTest(path))
	// With one thread the writers never overlap and the test proves nothing.
	prev := runtime.GOMAXPROCS(4)
	t.Cleanup(func() { runtime.GOMAXPROCS(prev) })

	const rounds, writers = 100, 4
	broken, stale := 0, 0
	for i := 0; i < rounds; i++ {
		var wg sync.WaitGroup
		start := make(chan struct{})
		for w := 0; w < writers; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				RecordAudit(AuditEntry{Time: int64(i*writers + w), Method: "POST", Path: "/api/x", Status: 200})
			}()
		}
		close(start)
		wg.Wait()

		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var onDisk []AuditEntry
		if err := json.Unmarshal(data, &onDisk); err != nil {
			broken++
			continue
		}
		auditMu.Lock()
		same := reflect.DeepEqual(onDisk, auditEntries)
		auditMu.Unlock()
		if !same {
			stale++
		}
	}
	if broken+stale > 0 {
		t.Fatalf("%d rounds: %d with broken JSON on disk, %d with entries missing or out of order", rounds, broken, stale)
	}
}

// A cut in the middle of a write must leave the previous log readable, so the
// old file is replaced and never truncated. A second link to it shows which.
func TestAuditWriteReplacesTheFileInsteadOfTruncatingIt(t *testing.T) {
	dir := t.TempDir()
	path, previous := filepath.Join(dir, "audit.json"), filepath.Join(dir, "previous")
	t.Cleanup(SetAuditPathForTest(path))

	RecordAudit(AuditEntry{Time: 1, Method: "POST", Path: "/api/x", Status: 200})
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Link(path, previous); err != nil {
		t.Skipf("no hard links here: %v", err)
	}
	RecordAudit(AuditEntry{Time: 2, Method: "POST", Path: "/api/x", Status: 200})

	after, err := os.ReadFile(previous)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Fatalf("the previous log was written over in place:\n%s", after)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Fatalf("mode = %o, want 600", mode)
	}
	left, err := filepath.Glob(filepath.Join(dir, "*.tmp"))
	if err != nil || len(left) > 0 {
		t.Fatalf("temp files left behind: %v %v", left, err)
	}
}
