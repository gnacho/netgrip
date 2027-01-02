package modules

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// installSelfUpdate must replace the target with a single copy's worth of
// space on the target filesystem and keep the rescue copy on tmpfs (#528):
// the previous on-overlay .bak was never consumed by any rollback path and
// its dead weight is what eventually made updates fail with ENOSPC.
func TestInstallSelfUpdateReplacesBinary(t *testing.T) {
	dir := t.TempDir()
	current := filepath.Join(dir, "netgrip")
	if err := os.WriteFile(current, []byte("old-binary"), 0755); err != nil {
		t.Fatal(err)
	}

	staged := filepath.Join(t.TempDir(), "netgrip.update")
	if err := os.WriteFile(staged, []byte("new-binary"), 0644); err != nil {
		t.Fatal(err)
	}

	prev := filepath.Join(t.TempDir(), "netgrip.prev")
	origPrev := prevBinaryPath
	prevBinaryPath = prev
	t.Cleanup(func() { prevBinaryPath = origPrev })

	if err := installSelfUpdate(staged, current); err != nil {
		t.Fatalf("installSelfUpdate: %v", err)
	}

	got, err := os.ReadFile(current)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "new-binary" {
		t.Fatalf("installed binary = %q, want new content", got)
	}
	fi, err := os.Stat(current)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0755 {
		t.Fatalf("installed mode = %o, want 0755", fi.Mode().Perm())
	}

	rescue, err := os.ReadFile(prev)
	if err != nil {
		t.Fatalf("rescue copy: %v", err)
	}
	if string(rescue) != "old-binary" {
		t.Fatalf("rescue copy = %q, want old content", rescue)
	}
}

// The space pre-check must count the current binary's size towards the
// budget, because the install unlinks it before copying the new one (#547):
// on a tiny overlay the free space alone is always smaller than the new
// binary, and demanding it up front makes every self-update fail.
func TestSpaceForCountsFreedBytes(t *testing.T) {
	dir := t.TempDir()
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil || st.Bsize <= 0 {
		t.Skip("statfs not available")
	}
	avail := uint64(st.Bavail) * uint64(st.Bsize)

	need := avail + 10<<20
	if spaceFor(dir, need, 0) {
		t.Fatalf("spaceFor(need=%d, freed=0) = true, want false", need)
	}
	if !spaceFor(dir, need, 20<<20) {
		t.Fatalf("spaceFor(need=%d, freed=%d) = false, want true", need, 20<<20)
	}
	// The 1MiB headroom is still required on top of avail+freed.
	if spaceFor(dir, avail+20<<20, 20<<20) {
		t.Fatal("spaceFor without the 1MiB headroom = true, want false")
	}
}

// Unlinking the running binary frees nothing until the process exits, so it
// must not count as free space (#1931). A binary that is no longer the
// running one (an earlier swap whose restart never came) does.
func TestFreedByUnlinkIgnoresTheRunningBinary(t *testing.T) {
	// The real thing first: this test binary is running, so /proc/self/exe
	// is the same file as os.Executable().
	if self, err := os.Executable(); err == nil {
		if _, err := os.Stat(runningExePath); err == nil {
			if got := freedByUnlink(self); got != 0 {
				t.Fatalf("freedByUnlink(running test binary) = %d, want 0", got)
			}
		}
	}

	dir := t.TempDir()
	current := filepath.Join(dir, "netgrip")
	if err := os.WriteFile(current, make([]byte, 4096), 0755); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(dir, "other")
	if err := os.WriteFile(other, []byte("x"), 0755); err != nil {
		t.Fatal(err)
	}
	orig := runningExePath
	t.Cleanup(func() { runningExePath = orig })

	runningExePath = current
	if got := freedByUnlink(current); got != 0 {
		t.Fatalf("path is the running binary: freed = %d, want 0", got)
	}

	runningExePath = other
	if got := freedByUnlink(current); got != 4096 {
		t.Fatalf("path is not the running binary: freed = %d, want 4096", got)
	}

	// Cannot tell what is running: do not count it.
	runningExePath = filepath.Join(dir, "missing")
	if got := freedByUnlink(current); got != 0 {
		t.Fatalf("running binary unknown: freed = %d, want 0", got)
	}

	if got := freedByUnlink(filepath.Join(dir, "gone")); got != 0 {
		t.Fatalf("missing current binary: freed = %d, want 0", got)
	}
}

// On a nearly full overlay where only the old binary's space would make room,
// an install over the running binary must refuse before touching anything:
// that space is not released until the restart (#1931).
func TestInstallSelfUpdateRefusesWhenOnlyTheRunningBinaryWouldMakeRoom(t *testing.T) {
	dir := t.TempDir()
	current := filepath.Join(dir, "netgrip")
	if err := os.WriteFile(current, make([]byte, 3<<20), 0755); err != nil {
		t.Fatal(err)
	}
	staged := filepath.Join(t.TempDir(), "netgrip.update")
	if err := os.WriteFile(staged, make([]byte, 2<<20), 0644); err != nil {
		t.Fatal(err)
	}
	origPrev, origExe, origAvail, origCache := prevBinaryPath, runningExePath, statfsAvail, apkCachePath
	t.Cleanup(func() {
		prevBinaryPath, runningExePath, statfsAvail, apkCachePath = origPrev, origExe, origAvail, origCache
	})
	apkCachePath = filepath.Join(t.TempDir(), "apk-cache")
	prevBinaryPath = filepath.Join(t.TempDir(), "netgrip.prev")
	statfsAvail = func(string) (uint64, bool) { return 512 << 10, true }

	// Not the running binary: its 3 MiB count, and the 2 MiB update fits.
	runningExePath = staged
	if err := installSelfUpdate(staged, current); err != nil {
		t.Fatalf("install over a binary that is not running: %v", err)
	}

	// The running binary: nothing is freed, 512 KiB is not enough.
	if err := os.WriteFile(current, make([]byte, 3<<20), 0755); err != nil {
		t.Fatal(err)
	}
	runningExePath = current
	err := installSelfUpdate(staged, current)
	if err == nil || !strings.Contains(err.Error(), "not enough space") {
		t.Fatalf("install over the running binary = %v, want a not-enough-space refusal", err)
	}
	if fi, err := os.Stat(current); err != nil || fi.Size() != 3<<20 {
		t.Fatalf("current binary after the refusal: %v, %v; want it untouched", fi, err)
	}
}

// A missing current binary (e.g. a previous partial install) must not
// block the install: the rescue copy fails, is logged, and the update
// continues.
func TestInstallSelfUpdateMissingCurrent(t *testing.T) {
	current := filepath.Join(t.TempDir(), "netgrip")

	staged := filepath.Join(t.TempDir(), "netgrip.update")
	if err := os.WriteFile(staged, []byte("new-binary"), 0644); err != nil {
		t.Fatal(err)
	}

	prev := filepath.Join(t.TempDir(), "netgrip.prev")
	origPrev := prevBinaryPath
	prevBinaryPath = prev
	t.Cleanup(func() { prevBinaryPath = origPrev })

	if err := installSelfUpdate(staged, current); err != nil {
		t.Fatalf("installSelfUpdate: %v", err)
	}
	got, err := os.ReadFile(current)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "new-binary" {
		t.Fatalf("installed binary = %q, want new content", got)
	}
}

// A write that fails after the current binary was unlinked must put the
// previous one back: otherwise the next restart finds no panel on disk.
func TestInstallSelfUpdateRestoresOnWriteFailure(t *testing.T) {
	dir := t.TempDir()
	current := filepath.Join(dir, "netgrip")
	if err := os.WriteFile(current, []byte("old-binary"), 0755); err != nil {
		t.Fatal(err)
	}
	// A directory stats fine but cannot be read as a file: the copy of the
	// "new binary" fails halfway, after the unlink.
	staged := filepath.Join(t.TempDir(), "netgrip.update")
	if err := os.Mkdir(staged, 0o755); err != nil {
		t.Fatal(err)
	}
	prev := filepath.Join(t.TempDir(), "netgrip.prev")
	origPrev := prevBinaryPath
	prevBinaryPath = prev
	t.Cleanup(func() { prevBinaryPath = origPrev })

	if err := installSelfUpdate(staged, current); err == nil {
		t.Fatal("a failed write must be reported")
	}
	got, err := os.ReadFile(current)
	if err != nil {
		t.Fatalf("current binary missing after a failed install: %v", err)
	}
	if string(got) != "old-binary" {
		t.Fatalf("current binary = %q, want the previous one restored", got)
	}
}

// Without a rescue copy the update must not touch the current binary.
func TestInstallSelfUpdateAbortsWithoutRescueCopy(t *testing.T) {
	dir := t.TempDir()
	current := filepath.Join(dir, "netgrip")
	if err := os.WriteFile(current, []byte("old-binary"), 0755); err != nil {
		t.Fatal(err)
	}
	staged := filepath.Join(t.TempDir(), "netgrip.update")
	if err := os.WriteFile(staged, []byte("new-binary"), 0644); err != nil {
		t.Fatal(err)
	}
	origPrev := prevBinaryPath
	prevBinaryPath = filepath.Join(t.TempDir(), "no-such-dir", "netgrip.prev")
	t.Cleanup(func() { prevBinaryPath = origPrev })

	if err := installSelfUpdate(staged, current); err == nil {
		t.Fatal("an install without a rescue copy must be refused")
	}
	if got, _ := os.ReadFile(current); string(got) != "old-binary" {
		t.Fatalf("current binary = %q, want it untouched", got)
	}
}
