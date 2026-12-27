package modules

import (
	"bytes"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// Two saves at once shared one temporary file, so one could move the half
// written content of the other into place (#1672).
func TestWritePrivateFromSeveralSavesAtOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "tunnel.json")
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			data := bytes.Repeat([]byte{byte('a' + i)}, 64<<10)
			for range 20 {
				if err := writePrivate(path, data); err != nil {
					t.Error(err)
					return
				}
				got, err := os.ReadFile(path)
				if err != nil || len(got) != len(data) || bytes.Count(got, got[:1]) != len(got) {
					t.Errorf("mixed or cut file: %d bytes, %v", len(got), err)
					return
				}
			}
		}()
	}
	wg.Wait()
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("mode %v, %v", info.Mode(), err)
	}
	if left, _ := filepath.Glob(path + ".*"); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}
