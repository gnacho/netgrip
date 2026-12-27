package modules

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeProcess lays out /proc/<pid>/cmdline and /proc/<pid>/stat for a process
// that is not there. The stat line is the one of TestParseProcessStat with the
// pid, the name and the parent filled in, because what is read from it is the
// parent and the rest of the fields only have to be there to be skipped.
func fakeProcess(t *testing.T, pid, ppid int, args ...string) {
	t.Helper()
	dir := filepath.Join(procDir, fmt.Sprint(pid))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	cmdline := strings.Join(args, "\x00") + "\x00"
	if err := os.WriteFile(filepath.Join(dir, "cmdline"), []byte(cmdline), 0o644); err != nil {
		t.Fatal(err)
	}
	stat := fmt.Sprintf("%d (%s) S %d 1 1 0 -1 4194304 1 0 0 0 1 1 0 0 20 0 1 0 9 1 300 0 0 0 0 0 0 0 0 0 0 0 0 17 0 0 0 0 0 0\n",
		pid, filepath.Base(args[0]), ppid)
	if err := os.WriteFile(filepath.Join(dir, "stat"), []byte(stat), 0o644); err != nil {
		t.Fatal(err)
	}
}

// orphanEnv is a fake router with a fake /proc, a socket and a state file as a
// killed panel would have left them, and a kill that only takes note.
type orphanEnv struct {
	killed *[]int
	sock   string
}

func newOrphanEnv(t *testing.T) *orphanEnv {
	t.Helper()
	useTempProc(t)
	useFakeTerminal(t, "exit 0")
	killed := []int{}
	setForTest(t, &terminalKill, func(pid int) error {
		killed = append(killed, pid)
		return nil
	})
	if err := os.MkdirAll(terminalSocketDir, 0o700); err != nil {
		t.Fatal(err)
	}
	sock := terminalSocket()
	// A plain file stands in for the socket: what the reap does with it is
	// unlink it, and that does not care what kind of node it is.
	if err := os.WriteFile(sock, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(terminalStatePath, []byte(`{"socket":"`+sock+`","pid":101}`), 0o600); err != nil {
		t.Fatal(err)
	}
	return &orphanEnv{killed: &killed, sock: sock}
}

func (e *orphanEnv) wantKilled(t *testing.T, want ...int) {
	t.Helper()
	if fmt.Sprint(*e.killed) != fmt.Sprint(want) {
		t.Errorf("killed %v, want %v", *e.killed, want)
	}
}

func (e *orphanEnv) exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// A panel that ends without closing the terminal leaves ttyd reparented to
// init, holding the socket and whatever shells were open. The next start is
// the first chance anyone has to end it (#1762).
func TestTheNextStartEndsAnOrphanShell(t *testing.T) {
	e := newOrphanEnv(t)
	fakeProcess(t, 101, 1, terminalBin, "-i", e.sock, "-b", "/terminal/", "-W", "/bin/login")

	ReapOrphanTerminalAtBoot()

	e.wantKilled(t, 101)
	if e.exists(e.sock) {
		t.Error("the socket of the shell that was ended is still there")
	}
	if e.exists(terminalStatePath) {
		t.Error("the state file still describes a shell that is gone")
	}
}

// A ttyd whose parent is alive belongs to a panel that is serving it. Ending
// it, or unlinking the socket it listens on, is what StopTerminalOnExit is
// careful not to do, and the reap has to be just as careful.
func TestAShellThatStillHasAPanelIsLeftAlone(t *testing.T) {
	e := newOrphanEnv(t)
	fakeProcess(t, 101, 4242, terminalBin, "-i", e.sock, "-b", "/terminal/", "-W", "/bin/login")

	ReapOrphanTerminalAtBoot()

	e.wantKilled(t)
	if !e.exists(e.sock) {
		t.Error("the socket another panel is listening on was unlinked")
	}
	if !e.exists(terminalStatePath) {
		t.Error("the state file of a running shell was removed")
	}
}

// The ttyd package ships its own service. procd starts it, so it is an orphan
// by the parent check and only the socket tells it apart. Nor is a process
// that merely names the socket on its command line one of our shells.
func TestOnlyOurOwnShellIsReaped(t *testing.T) {
	e := newOrphanEnv(t)
	// The package's service: same binary, listening on TCP.
	fakeProcess(t, 101, 1, terminalBin, "-p", "7681", "-W", "/bin/login")
	// Something else that mentions the socket.
	fakeProcess(t, 102, 1, "/bin/sh", "-c", "fuser "+e.sock)
	// ttyd with a socket that is not ours.
	fakeProcess(t, 103, 1, terminalBin, "-i", "/tmp/other.sock", "-W", "/bin/login")

	ReapOrphanTerminalAtBoot()

	e.wantKilled(t)
	if !e.exists(e.sock) {
		t.Error("the socket was unlinked with nothing reaped")
	}
}

// ProbeTerminal answers whether a shell is running, and the answer changes
// from the goroutine that waits for the child. It used to read
// cmd.ProcessState, which Wait writes: the mutex covers the pointer to the
// Cmd, not the fields behind it, so the panel raced its own child every time
// a shell died while the page was open (#1762). Run with -race this fails on
// the old version, and the assertions below hold on both.
func TestProbingWhileTheShellDiesIsNotARace(t *testing.T) {
	useFakeTerminal(t, "socket")
	if _, err := SetTerminal(true); err != nil {
		t.Fatalf("start: %v", err)
	}
	if !ProbeTerminal().Running {
		t.Fatal("the shell is not reported as running after a start")
	}

	// ttyd dies on its own, the way it would on a crash or an OOM kill: the
	// panel is not the one ending it and goes on holding the Cmd, which is
	// what makes the probe reach the field the waiter writes. Going through
	// stopTerminal instead would clear the pointer first and the probe would
	// stop at the nil check, which is how the first version of this test
	// managed to pass under -race against the unfixed code.
	terminalMu.Lock()
	cmd := terminalCmd
	terminalMu.Unlock()
	if cmd == nil || cmd.Process == nil {
		t.Fatal("no child to end")
	}

	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
				ProbeTerminal()
			}
		}
	}()

	_ = cmd.Process.Kill()
	time.Sleep(50 * time.Millisecond)
	close(stop)
	wg.Wait()

	if ProbeTerminal().Running {
		t.Error("a shell that was killed is still reported as running")
	}
}
