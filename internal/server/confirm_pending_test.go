package server

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gnacho/netgrip/internal/modules"
)

// pendingTestbed points the marker and the snapshot blobs at temp dirs and
// keeps the detached watchdog from actually being launched. Tests that want
// the script run it themselves, so nothing is left sleeping in the background
// after the suite.
func pendingTestbed(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	oldMarker := applyPendingPath
	applyPendingPath = filepath.Join(dir, "apply-pending")
	t.Cleanup(func() { applyPendingPath = oldMarker })
	t.Cleanup(modules.SetChangesDirForTest(dir))

	oldArm := armApplyWatchdog
	armApplyWatchdog = func(*applyPending) {}
	t.Cleanup(func() { armApplyWatchdog = oldArm })
}

// fakeUCI puts a uci on PATH that records what it was asked to do and writes
// imported content to a file, so a test can tell a real restore from a script
// that merely ran. Returns the log path and the dir holding the imports.
func fakeUCI(t *testing.T) (logPath, importDir string) {
	t.Helper()
	bin := t.TempDir()
	importDir = t.TempDir()
	logPath = filepath.Join(bin, "calls.log")
	script := "#!/bin/sh\n" +
		"printf '%s %s\\n' \"$1\" \"$2\" >> " + logPath + "\n" +
		"if [ \"$1\" = import ]; then cat > " + importDir + "/\"$2\"; fi\n" +
		"exit 0\n"
	if err := os.WriteFile(filepath.Join(bin, "uci"), []byte(script), 0o755); err != nil {
		t.Fatalf("write the fake uci: %v", err)
	}
	// wifi reload is a real command on OpenWrt and absent here; the script
	// does not check its result, but a stub keeps the test output clean.
	if err := os.WriteFile(filepath.Join(bin, "wifi"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatalf("write the fake wifi: %v", err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	return logPath, importDir
}

func readCalls(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return string(b)
}

// TestTheWindowIsWrittenToFlash is the whole point of #1325: an armed window
// has to exist somewhere other than this process's memory.
func TestTheWindowIsWrittenToFlash(t *testing.T) {
	pendingTestbed(t)
	s := &Server{}

	id, _ := s.armConfirmSnapshots(map[string]string{
		"network": "config interface 'lan'\n",
	}, []string{"network"}, time.Minute)

	p, ok := readApplyPending()
	if !ok {
		t.Fatalf("no marker on disk after arming the window")
	}
	if p.ID != id {
		t.Fatalf("marker holds id %q, the window is %q", p.ID, id)
	}
	// The snapshot has to be readable from the marker alone: the watchdog
	// gets nothing but this file.
	snaps, err := snapshotsFromPending(p)
	if err != nil {
		t.Fatalf("snapshots unreadable from the marker: %v", err)
	}
	if snaps["network"] != "config interface 'lan'\n" {
		t.Fatalf("snapshot came back as %q", snaps["network"])
	}
}

// TestKeepAndRevertClearTheMarker: a window that was answered must not leave
// a marker behind, or the watchdog would undo a change the operator kept.
func TestKeepAndRevertClearTheMarker(t *testing.T) {
	for _, tc := range []struct {
		name   string
		answer func(*Server, string) bool
	}{
		{"keep", (*Server).keepConfirm},
		{"revert", (*Server).revertConfirm},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pendingTestbed(t)
			s := &Server{}
			id, _ := s.armConfirmSnapshots(map[string]string{"network": "x\n"}, nil, time.Minute)
			if _, ok := readApplyPending(); !ok {
				t.Fatalf("precondition: no marker was written")
			}
			if !tc.answer(s, id) {
				t.Fatalf("answering the window returned false")
			}
			if _, ok := readApplyPending(); ok {
				t.Fatalf("the marker survived %s", tc.name)
			}
		})
	}
}

// TestExpiryClearsTheMarker covers the normal path, where the process is
// still alive: the in-process timer reverts and the marker goes with it, so
// the watchdog finds nothing to do.
func TestExpiryClearsTheMarker(t *testing.T) {
	pendingTestbed(t)
	s := &Server{}
	reverted := make(chan struct{}, 1)
	id, _ := s.armConfirm(func() error { reverted <- struct{}{}; return nil }, 20*time.Millisecond)
	persistApplyPending(id, time.Now().Add(20*time.Millisecond), map[string]string{"network": "x\n"}, nil, "")

	select {
	case <-reverted:
	case <-time.After(2 * time.Second):
		t.Fatalf("the window never expired")
	}
	if _, ok := readApplyPending(); ok {
		t.Fatalf("the marker survived the expiry")
	}
}

// TestTheWatchdogScriptRestoresWhenNobodyAnswers runs the generated script
// for real. Asserting on its text would only prove the text; what has to hold
// is that sh, with the marker still in place, puts every config back in the
// order revertSnapshots uses and clears the marker afterwards.
func TestTheWatchdogScriptRestoresWhenNobodyAnswers(t *testing.T) {
	pendingTestbed(t)
	calls, imports := fakeUCI(t)

	snapshots := map[string]string{
		"wireless": "config wifi-iface\n\toption ssid 'old'\n",
		"network":  "config interface 'lan'\n\toption ipaddr '192.168.1.1'\n",
	}
	p := &applyPending{ID: "deadbeef", Expires: time.Now().Unix(), Blobs: map[string]string{}}
	for config, content := range snapshots {
		hash, err := modules.StoreSnapshotBlob(content)
		if err != nil {
			t.Fatalf("store the snapshot of %s: %v", config, err)
		}
		p.Blobs[config] = hash
	}
	if err := writeApplyPending(p); err != nil {
		t.Fatalf("write the marker: %v", err)
	}

	out, err := exec.Command("sh", "-c", applyWatchdogScript(p, 1)).CombinedOutput()
	if err != nil {
		t.Fatalf("the script failed: %v (%s)", err, out)
	}

	got := readCalls(t, calls)
	want := "revert network\nimport network\ncommit network\nrevert wireless\nimport wireless\ncommit wireless\n"
	if got != want {
		t.Fatalf("uci calls were:\n%s\nwant:\n%s", got, want)
	}
	// The content matters as much as the call: an import that fed the wrong
	// blob would restore one config over another.
	for config, content := range snapshots {
		b, err := os.ReadFile(filepath.Join(imports, config))
		if err != nil {
			t.Fatalf("nothing was imported into %s: %v", config, err)
		}
		if string(b) != content {
			t.Fatalf("%s got %q, want %q", config, b, content)
		}
	}
	if _, ok := readApplyPending(); ok {
		t.Fatalf("the script restored but left the marker behind")
	}
}

// TestTheWatchdogScriptStandsDownWhenTheWindowWasAnswered is the other half,
// and the dangerous one: a watchdog that reverts after the operator pressed
// Keep, or after a later change replaced the window, would undo work nobody
// asked it to touch.
func TestTheWatchdogScriptStandsDownWhenTheWindowWasAnswered(t *testing.T) {
	pendingTestbed(t)
	calls, _ := fakeUCI(t)

	hash, err := modules.StoreSnapshotBlob("config interface 'lan'\n")
	if err != nil {
		t.Fatalf("store the snapshot: %v", err)
	}
	p := &applyPending{ID: "deadbeef", Expires: time.Now().Unix(), Blobs: map[string]string{"network": hash}}

	for _, tc := range []struct {
		name  string
		setup func()
	}{
		{"kept: the marker is gone", func() { _ = os.Remove(applyPendingPath) }},
		{"replaced: the marker names a newer window", func() {
			newer := *p
			newer.ID = "cafebabe"
			if err := writeApplyPending(&newer); err != nil {
				t.Fatalf("write the newer marker: %v", err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_ = os.Remove(calls)
			tc.setup()
			out, err := exec.Command("sh", "-c", applyWatchdogScript(p, 1)).CombinedOutput()
			if err != nil {
				t.Fatalf("the script failed: %v (%s)", err, out)
			}
			if got := readCalls(t, calls); got != "" {
				t.Fatalf("the watchdog touched uci anyway:\n%s", got)
			}
		})
	}
}

// TestTheScriptReloadsWhatItRestored pins the agreement with reloadFor:
// wireless has no init script on OpenWrt and dhcp is dnsmasq. Getting this
// wrong restores the file and leaves the radio on the new SSID, which is the
// lockout the window exists to undo.
func TestTheScriptReloadsWhatItRestored(t *testing.T) {
	pendingTestbed(t)
	p := &applyPending{ID: "x", Blobs: map[string]string{"wireless": "a", "dhcp": "b", "firewall": "c"}}
	script := applyWatchdogScript(p, 1)
	for _, want := range []string{"wifi reload", "/etc/init.d/dnsmasq reload", "/etc/init.d/firewall reload"} {
		if !strings.Contains(script, want) {
			t.Fatalf("the script never runs %q:\n%s", want, script)
		}
	}
	if strings.Contains(script, "/etc/init.d/wireless") {
		t.Fatalf("the script reloads a service OpenWrt does not have:\n%s", script)
	}
}

// TestResolvePendingApplyOnBoot covers what the watchdog cannot: the window
// was open when the router went down, so the script died with it.
func TestResolvePendingApplyOnBoot(t *testing.T) {
	t.Run("expired while the panel was down: revert", func(t *testing.T) {
		pendingTestbed(t)
		calls, _ := fakeUCI(t)
		hash, err := modules.StoreSnapshotBlob("config interface 'lan'\n")
		if err != nil {
			t.Fatalf("store the snapshot: %v", err)
		}
		if err := writeApplyPending(&applyPending{
			ID:      "old",
			Expires: time.Now().Add(-time.Minute).Unix(),
			BootID:  modules.BootID(), // same boot: the process was restarted
			Blobs:   map[string]string{"network": hash},
		}); err != nil {
			t.Fatalf("write the marker: %v", err)
		}

		s := &Server{}
		s.ResolvePendingApplyOnBoot()

		if got := readCalls(t, calls); !strings.Contains(got, "import network") {
			t.Fatalf("the expired window was not reverted, uci calls:\n%s", got)
		}
		if _, ok := readApplyPending(); ok {
			t.Fatalf("the marker survived the revert")
		}
		if _, _, ok := s.confirmStatus(); ok {
			t.Fatalf("a window was re-armed for a change that was already put back")
		}
	})

	t.Run("still in time after a restart: re-arm with what is left", func(t *testing.T) {
		pendingTestbed(t)
		calls, _ := fakeUCI(t)
		hash, err := modules.StoreSnapshotBlob("config interface 'lan'\n")
		if err != nil {
			t.Fatalf("store the snapshot: %v", err)
		}
		deadline := time.Now().Add(20 * time.Second)
		if err := writeApplyPending(&applyPending{
			ID:      "old",
			Expires: deadline.Unix(),
			BootID:  modules.BootID(),
			Blobs:   map[string]string{"network": hash},
		}); err != nil {
			t.Fatalf("write the marker: %v", err)
		}

		s := &Server{}
		s.ResolvePendingApplyOnBoot()

		if got := readCalls(t, calls); got != "" {
			t.Fatalf("a window still in time was reverted anyway:\n%s", got)
		}
		id, expires, ok := s.confirmStatus()
		if !ok {
			t.Fatalf("the window was not re-armed, so nothing will ever revert it")
		}
		if id == "old" {
			t.Fatalf("the re-armed window kept the old id, stale tabs could confirm it")
		}
		// What is left of the original deadline, not a fresh 30s: the
		// operator never left, only the process did.
		if d := expires.Sub(deadline); d > 2*time.Second || d < -2*time.Second {
			t.Fatalf("re-armed until %s, want about %s", expires, deadline)
		}
	})

	t.Run("survived a reboot: re-arm in full", func(t *testing.T) {
		pendingTestbed(t)
		fakeUCI(t)
		hash, err := modules.StoreSnapshotBlob("config interface 'lan'\n")
		if err != nil {
			t.Fatalf("store the snapshot: %v", err)
		}
		if err := writeApplyPending(&applyPending{
			ID:      "old",
			Expires: time.Now().Add(-time.Hour).Unix(), // long past
			BootID:  "a-boot-that-is-not-this-one",
			Blobs:   map[string]string{"network": hash},
		}); err != nil {
			t.Fatalf("write the marker: %v", err)
		}

		s := &Server{}
		s.ResolvePendingApplyOnBoot()

		_, expires, ok := s.confirmStatus()
		if !ok {
			t.Fatalf("nothing was armed after the reboot: the change would stay forever")
		}
		// A reboot buys time rather than confirmation: somebody reconnecting
		// gets the whole window, even though the old deadline is long gone.
		if left := time.Until(expires); left < confirmTimeout-2*time.Second {
			t.Fatalf("re-armed with only %s left, want about %s", left, confirmTimeout)
		}
	})

	t.Run("snapshots gone: drop the marker instead of arming an empty promise", func(t *testing.T) {
		pendingTestbed(t)
		if err := writeApplyPending(&applyPending{
			ID:      "old",
			Expires: time.Now().Add(time.Minute).Unix(),
			Blobs:   map[string]string{"network": "0000000000000000000000000000000000000000000000000000000000000000"},
		}); err != nil {
			t.Fatalf("write the marker: %v", err)
		}

		s := &Server{}
		s.ResolvePendingApplyOnBoot()

		if _, ok := readApplyPending(); ok {
			t.Fatalf("a marker pointing at snapshots that do not exist was kept")
		}
		if _, _, ok := s.confirmStatus(); ok {
			t.Fatalf("a window was armed with nothing to restore")
		}
	})
}
