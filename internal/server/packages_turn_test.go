package server

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/gnacho/netgrip/internal/auth"
	"github.com/gnacho/netgrip/internal/modules"
)

// fakeApk is an apk whose writes wait until the test lets them go. Every
// write is logged before it waits, so the log says how many were launched.
type fakeApk struct {
	t    *testing.T
	log  string
	gate *os.File
}

func newFakeApk(t *testing.T) *fakeApk {
	t.Helper()
	dir := t.TempDir()
	f := &fakeApk{t: t, log: filepath.Join(dir, "log")}
	fifo := filepath.Join(dir, "gate")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	gate, err := os.OpenFile(fifo, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	f.gate = gate
	scripts := map[string]string{
		"apk": `case "$1" in
search) shift 2; for p in "$@"; do echo "$p-1.0-r0"; done ;;
add|del|upgrade) echo "apk $*" >> "` + f.log + `"; read verdict < "` + fifo + `"; [ "$verdict" = ok ] ;;
*) exit 1 ;;
esac`,
		"uci": `echo "uci $*" >> "` + f.log + `"; exit 1`,
	}
	bin := t.TempDir()
	for name, body := range scripts {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)
	// Once and up front: the requests of a test share it, some in parallel.
	auth.SecretPathForTest(t, t.TempDir())
	if _, err := auth.NewSessionToken(time.Minute); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		// Let go of whatever a failed test left waiting.
		f.answer(strings.Repeat("ok\n", 32))
		f.waitFor("the job to end", func() bool { return !jobActive() })
		gate.Close()
	})
	return f
}

func jobActive() bool {
	p := modules.JobStatus().Phase
	return p == modules.InstallPhaseUpdating || p == modules.InstallPhaseInstalling
}

func (f *fakeApk) answer(s string) {
	if _, err := f.gate.WriteString(s); err != nil {
		f.t.Errorf("gate: %v", err)
	}
}

func (f *fakeApk) calls(prefix string) []string {
	raw, _ := os.ReadFile(f.log)
	var out []string
	for _, l := range strings.Split(string(raw), "\n") {
		if strings.HasPrefix(l, prefix) {
			out = append(out, l)
		}
	}
	return out
}

func (f *fakeApk) waitFor(what string, ok func() bool) {
	f.t.Helper()
	for end := time.Now().Add(10 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			f.t.Errorf("timed out waiting for %s", what)
			return
		}
	}
}

// packageWrites is every route that installs, removes or upgrades packages.
var packageWrites = []struct{ path, body string }{
	{"/api/wizard/setup", `{"mode":"full"}`},
	{"/api/wizard/packages", `{"ids":["sqm"]}`},
	{"/api/storage/install", `{"name":"minidlna"}`},
	{"/api/client-limits/install", ""},
	{"/api/remote-tunnel/install", ""},
	{"/api/packages/all/install", `{"name":"tcpdump"}`},
	{"/api/packages/all/remove", `{"name":"tcpdump"}`},
	{"/api/packages/remove", `{"ids":["sqm"]}`},
	{"/api/packages/upgrade", `{"name":"tcpdump"}`},
}

func wantAllRefused(t *testing.T, s *Server, apk *fakeApk) {
	t.Helper()
	before := len(apk.calls("apk ")) + len(apk.calls("uci set"))
	for _, w := range packageWrites {
		// On its own goroutine: one that is let in waits on the fake apk.
		done := make(chan *httptest.ResponseRecorder, 1)
		go func() { done <- doAs(t, s, "POST", w.path, w.body, "") }()
		select {
		case rec := <-done:
			if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "already in progress") {
				t.Errorf("POST %s: %d %s, want 409", w.path, rec.Code, strings.TrimSpace(rec.Body.String()))
			}
		case <-time.After(3 * time.Second):
			t.Errorf("POST %s was let in", w.path)
		}
	}
	if got := append(apk.calls("apk "), apk.calls("uci set")...); len(got) != before {
		t.Errorf("a refused request ran something: %q", got)
	}
	if t.Failed() {
		t.FailNow() // whatever got in would take the answers meant for the first
	}
}

func TestPackageWritesAreRefusedWhileAJobRuns(t *testing.T) {
	apk := newFakeApk(t)
	s := New("http://127.0.0.1/ubus", "test", false, "", 8090)

	if rec := doAs(t, s, "POST", "/api/wizard/packages", `{"ids":["sqm"]}`, ""); rec.Code != http.StatusOK {
		t.Fatalf("first install: %d %s", rec.Code, rec.Body.String())
	}
	apk.waitFor("the first install", func() bool { return len(apk.calls("apk add")) == 1 })
	before := modules.JobStatus()

	wantAllRefused(t, s, apk)
	if got := modules.JobStatus(); got.Phase != before.Phase || got.Current != before.Current || got.Total != before.Total {
		t.Errorf("job = %+v, want it left at %+v", got, before)
	}

	// The moment the job reads as finished the next one gets in.
	apk.answer("ok\n")
	apk.waitFor("the job to end", func() bool { return !jobActive() })
	if rec := doAs(t, s, "POST", "/api/client-limits/install", "", ""); rec.Code != http.StatusOK {
		t.Errorf("install after the first one ended: %d %s", rec.Code, rec.Body.String())
	}
}

func TestPackageWritesAreRefusedWhileOneIsAnswering(t *testing.T) {
	apk := newFakeApk(t)
	s := New("http://127.0.0.1/ubus", "test", false, "", 8090)

	for i, path := range []string{"/api/packages/all/install", "/api/packages/all/remove"} {
		done := make(chan *httptest.ResponseRecorder, 1)
		go func() { done <- doAs(t, s, "POST", path, `{"name":"tcpdump"}`, "") }()
		apk.waitFor(path, func() bool { return len(apk.calls("apk ")) == i+1 })
		wantAllRefused(t, s, apk)
		// The first one fails and the second one works: both let the next in.
		apk.answer([]string{"no\n", "ok\n"}[i])
		if rec := <-done; rec.Code != []int{http.StatusBadRequest, http.StatusOK}[i] {
			t.Errorf("POST %s: %d %s", path, rec.Code, rec.Body.String())
		}
	}
}

func TestFailedPackageJobLetsTheNextOneIn(t *testing.T) {
	apk := newFakeApk(t)
	s := New("http://127.0.0.1/ubus", "test", false, "", 8090)

	for i := 1; i <= 2; i++ {
		if rec := doAs(t, s, "POST", "/api/wizard/packages", `{"ids":["sqm"]}`, ""); rec.Code != http.StatusOK {
			t.Fatalf("install %d: %d %s", i, rec.Code, rec.Body.String())
		}
		apk.waitFor("the install", func() bool { return len(apk.calls("apk add")) == i })
		apk.answer("no\n")
		apk.waitFor("the job to end", func() bool { return !jobActive() })
		if got := modules.JobStatus().Phase; got != modules.InstallPhaseError {
			t.Errorf("phase = %q, want error", got)
		}
	}
}

func TestOnlyOneOfManyPackageJobsStarts(t *testing.T) {
	newFakeApk(t)
	s := New("http://127.0.0.1/ubus", "test", false, "", 8090)

	const n = 8
	codes := make([]int, n)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			codes[i] = doAs(t, s, "POST", "/api/wizard/packages", `{"ids":["sqm"]}`, "").Code
		}()
	}
	close(start)
	wg.Wait()

	count := map[int]int{}
	for _, c := range codes {
		count[c]++
	}
	if count[http.StatusOK] != 1 || count[http.StatusConflict] != n-1 {
		t.Errorf("codes = %v, want one 200 and the rest 409", codes)
	}
}
