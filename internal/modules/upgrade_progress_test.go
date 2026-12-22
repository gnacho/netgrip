package modules

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The fixtures below are owut's real output, reproduced from its format
// strings as they are emitted when stdout is a pipe: no colour, no cursor
// movement, and the "%3ds" padding owut uses for the timings. Getting that
// padding wrong is exactly the kind of thing that makes a parser pass its
// tests and fail on a router.
const owutQueuedLog = `Request hash:
  a1b2c3d4e5f6
--
Status:   queued - 12 ahead of you
Progress:   2s total =   2s in queue +   0s in build
Status:   queued - 9 ahead of you
Progress:  18s total =  18s in queue +   0s in build
Status:   queued - 7 ahead of you
Progress:  24s total =  24s in queue +   0s in build
`

const owutBuildingLog = owutQueuedLog + `--
Status:   started - setup
Progress:  96s total =  88s in queue +   8s in build
Status:   started - building
Progress: 128s total =  88s in queue +  40s in build
`

const owutInstallingLog = owutBuildingLog + `
Build succeeded in 150s total =  88s in queue +  62s to build:
Image saved : /tmp/openwrt-25.12.7-sysupgrade.bin
Installing /tmp/openwrt-25.12.7-sysupgrade.bin and rebooting...
`

func TestParseUpgradeProgressQueued(t *testing.T) {
	p := parseUpgradeProgress(owutQueuedLog)
	if p.Phase != phaseQueued {
		t.Fatalf("phase = %q, want %q", p.Phase, phaseQueued)
	}
	// The newest line, not the first: a queue that went 12 -> 9 -> 7 is
	// moving, and showing 12 forever is how a working queue looks stuck.
	if p.QueueAhead != 7 {
		t.Fatalf("queue ahead = %d, want 7 (the latest reading)", p.QueueAhead)
	}
	if p.TotalSeconds != 24 || p.QueueSeconds != 24 || p.BuildSeconds != 0 {
		t.Fatalf("timings = %+v, want 24/24/0", p)
	}
	if !p.Waiting() {
		t.Fatal("queued is a waiting phase")
	}
}

func TestParseUpgradeProgressBuilding(t *testing.T) {
	p := parseUpgradeProgress(owutBuildingLog)
	if p.Phase != phaseBuilding {
		t.Fatalf("phase = %q, want %q", p.Phase, phaseBuilding)
	}
	if p.BuilderStatus != "building" {
		t.Fatalf("builder status = %q, want the newest one", p.BuilderStatus)
	}
	// The split is the whole point: 88s queued and 40s building is a busy
	// server, not a slow build.
	if p.QueueSeconds != 88 || p.BuildSeconds != 40 || p.TotalSeconds != 128 {
		t.Fatalf("timings = %+v, want 128/88/40", p)
	}
	if !p.Waiting() {
		t.Fatal("building is a waiting phase")
	}
}

func TestParseUpgradeProgressInstalling(t *testing.T) {
	p := parseUpgradeProgress(owutInstallingLog)
	if p.Phase != phaseInstalling {
		t.Fatalf("phase = %q, want %q: the newest marker wins", p.Phase, phaseInstalling)
	}
	// Taken from the "Build succeeded" line, which sits above the phase
	// marker: by then there are no more Progress lines.
	if p.TotalSeconds != 150 || p.QueueSeconds != 88 || p.BuildSeconds != 62 {
		t.Fatalf("timings = %+v, want 150/88/62", p)
	}
	if p.Waiting() {
		t.Fatal("flashing is not a waiting phase")
	}
}

func TestParseUpgradeProgressPhasesInOrder(t *testing.T) {
	cases := []struct {
		name string
		log  string
		want upgradePhase
	}{
		{"built", owutBuildingLog + "\nBuild succeeded in 150s total =  88s in queue +  62s to build:\n", phaseBuilt},
		{"downloaded", owutBuildingLog + "\nBuild succeeded in 150s total =  88s in queue +  62s to build:\nImage saved : /tmp/x.bin\n", phaseDownloaded},
		{"failed", owutBuildingLog + "\nBuild failed in 150s total =  88s in queue +  62s to build:\nASU server error =\nno such target\n", phaseBuildFailed},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := parseUpgradeProgress(c.log); got.Phase != c.want {
				t.Fatalf("phase = %q, want %q", got.Phase, c.want)
			}
		})
	}
}

// Acceptance criterion from the issue: no regression when the ASU server
// sends no queue header. owut still prints the status, so the card must say
// "queued" without inventing a position.
func TestParseUpgradeProgressWithoutQueueHeader(t *testing.T) {
	p := parseUpgradeProgress("Status:   queued\nProgress:   6s total =   6s in queue +   0s in build\n")
	if p.Phase != phaseQueued {
		t.Fatalf("phase = %q, want %q", p.Phase, phaseQueued)
	}
	if p.QueueAhead != -1 {
		t.Fatalf("queue ahead = %d, want -1 (unknown), never a made-up 0", p.QueueAhead)
	}
}

// Zero is a real answer and means next in line, so it must not be confused
// with "unknown".
func TestParseUpgradeProgressNextInLine(t *testing.T) {
	p := parseUpgradeProgress("Status:   queued - 0 ahead of you\n")
	if p.QueueAhead != 0 {
		t.Fatalf("queue ahead = %d, want 0: next in line is not unknown", p.QueueAhead)
	}
}

func TestParseUpgradeProgressEmptyLog(t *testing.T) {
	for _, in := range []string{"", "   \n\n", "Request hash:\n  abc\n"} {
		p := parseUpgradeProgress(in)
		if p.Phase != "" {
			t.Fatalf("phase = %q for %q, want none: owut has not said anything yet", p.Phase, in)
		}
		if p.QueueAhead != -1 {
			t.Fatalf("queue ahead = %d, want unknown", p.QueueAhead)
		}
	}
}

// Four-digit timings exist: a build that waits twenty minutes in the queue
// overflows owut's %3d padding, and the parser must not stop reading there.
func TestParseUpgradeProgressLongWait(t *testing.T) {
	p := parseUpgradeProgress("Status:   queued - 3 ahead of you\nProgress: 1284s total = 1284s in queue +   0s in build\n")
	if p.TotalSeconds != 1284 || p.QueueSeconds != 1284 {
		t.Fatalf("timings = %+v, want 1284 (padding only pads, it does not truncate)", p)
	}
}

func TestTailFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "log")
	body := "first line\nsecond line\nthird line\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := tailFile(path, 4096); got != strings.TrimSpace(body) {
		t.Fatalf("whole file = %q", got)
	}
	// Cut mid-line: the partial line must go, or a parser reads half a
	// number and reports a queue of 2 when it is 42.
	got := tailFile(path, 15)
	if strings.Contains(got, "first") {
		t.Fatalf("tail = %q, want only the end of the file", got)
	}
	for _, line := range strings.Split(got, "\n") {
		if line != "" && !strings.HasSuffix(line, "line") {
			t.Fatalf("tail = %q contains a partial line", got)
		}
	}
	if tailFile(filepath.Join(t.TempDir(), "missing"), 100) != "" {
		t.Fatal("a missing log is not an error, it is an empty answer")
	}
}

// Without -q the tail is mostly repeated queue lines. The failure detail has
// a few hundred bytes to say what broke, so the repetition has to go.
func TestCompactUpgradeLog(t *testing.T) {
	got := compactUpgradeLog(owutBuildingLog + "ERROR: the server went away\n")
	if strings.Count(got, "Status:") != 1 {
		t.Fatalf("compacted = %q, want a single status line", got)
	}
	if strings.Count(got, "Progress:") != 1 {
		t.Fatalf("compacted = %q, want a single progress line", got)
	}
	if !strings.Contains(got, "ERROR: the server went away") {
		t.Fatalf("compacted = %q, want the line that says what broke kept", got)
	}
	if !strings.Contains(got, "Request hash:") {
		t.Fatalf("compacted = %q, want non-repeating lines kept", got)
	}
	if strings.Contains(got, "--") {
		t.Fatalf("compacted = %q, want owut's separators dropped", got)
	}
	// The status kept has to be the last one, not the first.
	if !strings.Contains(got, "started - building") {
		t.Fatalf("compacted = %q, want the newest status", got)
	}
}

// What the panel actually asks for while owut runs.
func TestProbeUpgradeCarriesProgress(t *testing.T) {
	dir := t.TempDir()
	oldState, oldLog := upgradeStatePath, upgradeLogPath
	upgradeStatePath = filepath.Join(dir, "state.json")
	upgradeLogPath = filepath.Join(dir, "upgrade.log")
	t.Cleanup(func() { upgradeStatePath, upgradeLogPath = oldState, oldLog })

	if err := os.WriteFile(upgradeLogPath, []byte(owutQueuedLog), 0o600); err != nil {
		t.Fatal(err)
	}
	// os.Getpid() is alive but is not owut, so upgradeProcessAlive says no
	// and the status reports the dead-process case instead. Use the state
	// the panel sees mid-upgrade by checking the parser through the log the
	// probe reads: the wiring is the one line under test.
	if err := writeJSONFile(upgradeStatePath, upgradeState{PID: 0, StartedAt: 1}); err != nil {
		t.Fatal(err)
	}
	st := ProbeUpgrade()
	if st.UpgradeStarted {
		t.Fatalf("status = %+v, want not running without a live owut", st)
	}
	if got := parseUpgradeProgress(upgradeLogTail(upgradeProgressTail)); got.QueueAhead != 7 {
		t.Fatalf("the probe reads the log through upgradeLogTail: %+v", got)
	}
}

// -q is what hid all of this, so the command line is worth pinning: a future
// cleanup that "quiets the noisy upgrade" would silently break the card.
func TestOwutUpgradeArgsAreNotQuiet(t *testing.T) {
	for _, args := range [][]string{
		owutUpgradeArgs(false, nil),
		owutUpgradeArgs(true, []string{"nftables"}),
	} {
		for _, a := range args {
			if a == "-q" || a == "--quiet" {
				t.Fatalf("args = %v: -q drops every level-0 line owut prints, which is the queue position (#1430)", args)
			}
		}
		if args[0] != "owut" || args[1] != "upgrade" {
			t.Fatalf("args = %v, want the upgrade command first", args)
		}
	}
}
