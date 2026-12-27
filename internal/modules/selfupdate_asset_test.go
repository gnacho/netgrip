package modules

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("condition not met within deadline")
}

func serveRelease(t *testing.T, body string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv
}

const releaseNoAssets = `{"tag_name":"v9.9.9","body":"release notes","assets":[]}`

const releaseWithAsset = `{"tag_name":"v9.9.9","body":"release notes","assets":[` +
	`{"name":"netgrip-linux-arm64","browser_download_url":"http://example.com/netgrip-linux-arm64","size":1234},` +
	`{"name":"netgrip-linux-amd64","browser_download_url":"http://example.com/netgrip-linux-amd64","size":1234},` +
	`{"name":"netgrip-linux-arm64.sha256","browser_download_url":"http://example.com/netgrip-linux-arm64.sha256","size":65},` +
	`{"name":"netgrip-linux-arm64.sha256.sig","browser_download_url":"http://example.com/netgrip-linux-arm64.sha256.sig","size":64},` +
	`{"name":"netgrip-linux-amd64.sha256","browser_download_url":"http://example.com/netgrip-linux-amd64.sha256","size":65},` +
	`{"name":"netgrip-linux-amd64.sha256.sig","browser_download_url":"http://example.com/netgrip-linux-amd64.sha256.sig","size":64}]}`

func TestBinaryAssetNameUsesReleaseArchitecture(t *testing.T) {
	original := releaseArch
	releaseArch = "armv5"
	t.Cleanup(func() { releaseArch = original })
	if got := binaryAssetName(); got != "netgrip-linux-armv5" {
		t.Fatalf("binaryAssetName = %q, want netgrip-linux-armv5", got)
	}
}

// updaterStub records what the updater runner was asked to do. The runner
// executes on a goroutine started by StartSelfUpdate, so both the completion
// flag and the URL list are guarded: flagging completion with an atomic before
// appending the URL let the test read a half-written slice (#856).
type updaterStub struct {
	mu    sync.Mutex
	urls  []string
	ready atomic.Bool
}

func (s *updaterStub) called() bool { return s.ready.Load() }

func (s *updaterStub) recorded() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.urls...)
}

func stubUpdater(t *testing.T) *updaterStub {
	t.Helper()
	stub := &updaterStub{}
	orig := runSelfUpdateF
	runSelfUpdateF = func(target selfUpdateTarget, _ string) {
		stub.mu.Lock()
		stub.urls = append(stub.urls, target.AssetURL)
		hadOne := len(stub.urls) >= 1
		stub.mu.Unlock()
		if hadOne {
			stub.ready.Store(true)
		}
	}
	t.Cleanup(func() { runSelfUpdateF = orig })
	return stub
}

func resetUpdateState(t *testing.T) {
	t.Helper()
	updateMu.Lock()
	updateCheck = nil
	updateStatus = SelfUpdateStatus{Phase: "idle"}
	updateMu.Unlock()
}

func withAPI(t *testing.T, body string) *httptest.Server {
	t.Helper()
	resetUpdateState(t)
	srv := serveRelease(t, body)
	orig := githubAPIURL
	githubAPIURL = srv.URL
	t.Cleanup(func() { githubAPIURL = orig })
	// The package architecture comes from the host's apk in real builds;
	// keep the release tests independent of what is installed in the runner.
	origArch := apkPackageArch
	apkPackageArch = func() string { return "" }
	t.Cleanup(func() { apkPackageArch = origArch })
	return srv
}

func TestCheckSelfUpdateWithoutAssetIsNotAvailable(t *testing.T) {
	withAPI(t, releaseNoAssets)

	ck := CheckSelfUpdate("0.62.0")
	if ck.Latest != "v9.9.9" {
		t.Fatalf("Latest = %q, want v9.9.9", ck.Latest)
	}
	if ck.Available {
		t.Fatal("Available = true, want false when asset is missing")
	}
	if !ck.AssetsPending {
		t.Fatal("AssetsPending = false, want true when tag is newer but asset is missing")
	}
	if ck.AssetURL != "" {
		t.Fatalf("AssetURL = %q, want empty", ck.AssetURL)
	}
}

func TestCheckSelfUpdateWithAssetIsAvailable(t *testing.T) {
	withAPI(t, releaseWithAsset)

	ck := CheckSelfUpdate("0.62.0")
	if !ck.Available {
		t.Fatal("Available = false, want true when asset exists")
	}
	if ck.AssetsPending {
		t.Fatal("AssetsPending = true, want false when asset exists")
	}
	if ck.AssetURL != "http://example.com/"+binaryAssetName() {
		t.Fatalf("AssetURL = %q, want the asset for this architecture", ck.AssetURL)
	}
}

func TestCheckSelfUpdateSameVersionNoPending(t *testing.T) {
	withAPI(t, releaseNoAssets)

	ck := CheckSelfUpdate("9.9.9")
	if ck.Available || ck.AssetsPending {
		t.Fatal("same version must not be available nor pending")
	}
}

func TestCheckSelfUpdateFallsBackToPages(t *testing.T) {
	resetUpdateState(t)
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	t.Cleanup(api.Close)
	pages := serveRelease(t, releaseWithAsset)

	origAPI, origPages := githubAPIURL, githubPagesReleaseURL
	githubAPIURL, githubPagesReleaseURL = api.URL, pages.URL
	t.Cleanup(func() {
		githubAPIURL, githubPagesReleaseURL = origAPI, origPages
	})

	ck := CheckSelfUpdate("0.62.0")
	if ck.Latest != "v9.9.9" {
		t.Fatalf("Latest = %q, want the Pages release", ck.Latest)
	}
	if !ck.Available {
		t.Fatal("Available = false, want true from the Pages manifest")
	}
	if ck.AssetURL != "http://example.com/"+binaryAssetName() {
		t.Fatalf("AssetURL = %q, want the Pages asset for this architecture", ck.AssetURL)
	}
}

func TestCheckSelfUpdateReportsFailedCheck(t *testing.T) {
	resetUpdateState(t)
	unavailable := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	t.Cleanup(unavailable.Close)

	origAPI, origPages := githubAPIURL, githubPagesReleaseURL
	githubAPIURL, githubPagesReleaseURL = unavailable.URL, unavailable.URL
	t.Cleanup(func() {
		githubAPIURL, githubPagesReleaseURL = origAPI, origPages
	})

	ck := CheckSelfUpdate("0.62.0")
	if ck.CheckError == "" {
		t.Fatal("CheckError is empty, want an explicit release-check failure")
	}
	if ck.Available || ck.Latest != "" {
		t.Fatalf("failed check must not advertise a release: %+v", ck)
	}
}

func TestStartSelfUpdateRechecksEmptyCache(t *testing.T) {
	withAPI(t, releaseWithAsset)
	stub := stubUpdater(t)

	if err := StartSelfUpdate("0.62.0"); err != nil {
		t.Fatalf("StartSelfUpdate: %v", err)
	}
	waitFor(t, stub.called)
	if got := stub.recorded(); len(got) != 1 || got[0] != "http://example.com/"+binaryAssetName() {
		t.Fatalf("runner urls = %v", got)
	}
}

func TestStartSelfUpdateRechecksStaleCache(t *testing.T) {
	withAPI(t, releaseWithAsset)
	stub := stubUpdater(t)

	updateMu.Lock()
	updateCheck = &SelfUpdateCheck{Current: "0.62.0", Latest: "v9.9.9", AssetsPending: true}
	updateMu.Unlock()

	if err := StartSelfUpdate("0.62.0"); err != nil {
		t.Fatalf("StartSelfUpdate with stale cache: %v", err)
	}
	waitFor(t, stub.called)
}

func TestStartSelfUpdateAssetsPendingError(t *testing.T) {
	withAPI(t, releaseNoAssets)
	stub := stubUpdater(t)

	err := StartSelfUpdate("0.62.0")
	if err == nil {
		t.Fatal("expected error when assets are not published")
	}
	if !strings.Contains(err.Error(), "assets not published") {
		t.Fatalf("err = %v, want assets-not-published message", err)
	}
	if stub.called() {
		t.Fatal("runner must not launch while assets are missing")
	}
}

func TestStartSelfUpdateUsesValidCacheWithoutRecheck(t *testing.T) {
	resetUpdateState(t)
	// A failing API must not be consulted when the cache is valid.
	srv := serveRelease(t, `{"tag_name":"v0.0.1"}`)
	orig := githubAPIURL
	githubAPIURL = srv.URL
	t.Cleanup(func() { githubAPIURL = orig })

	stub := stubUpdater(t)

	updateMu.Lock()
	updateCheck = &SelfUpdateCheck{
		Current:   "0.62.0",
		Latest:    "v9.9.9",
		Available: true,
		AssetURL:  "http://example.com/cached",
		AssetSize: 42,
		DigestURL: "http://example.com/cached.sha256",
		SigURL:    "http://example.com/cached.sha256.sig",
	}
	updateMu.Unlock()

	if err := StartSelfUpdate("0.62.0"); err != nil {
		t.Fatalf("StartSelfUpdate with valid cache: %v", err)
	}
	waitFor(t, stub.called)
	if got := stub.recorded(); len(got) != 1 || got[0] != "http://example.com/cached" {
		t.Fatalf("runner urls = %v, want cached url", got)
	}
}

// Starts that arrive together must launch one download, not one each onto the
// same temporary file. With an empty cache every start goes through the release
// check, so the API holds its answer until all of them are past the first look
// at the phase: the overlap is certain, not a matter of timing.
func TestStartSelfUpdateSimultaneousStartsLaunchOnce(t *testing.T) {
	resetUpdateState(t)
	t.Cleanup(func() { resetUpdateState(t) })

	const starts = 8
	var arrived atomic.Int32
	allIn := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if arrived.Add(1) == starts {
			close(allIn)
		}
		select {
		case <-allIn:
		case <-time.After(5 * time.Second):
		}
		_, _ = w.Write([]byte(releaseWithAsset))
	}))
	t.Cleanup(srv.Close)
	origURL, origArch := githubAPIURL, apkPackageArch
	githubAPIURL = srv.URL
	apkPackageArch = func() string { return "" }
	t.Cleanup(func() { githubAPIURL, apkPackageArch = origURL, origArch })

	launched := make(chan struct{}, starts)
	origRun := runSelfUpdateF
	runSelfUpdateF = func(selfUpdateTarget, string) { launched <- struct{}{} }
	t.Cleanup(func() { runSelfUpdateF = origRun })

	errs := make(chan error, starts)
	for i := 0; i < starts; i++ {
		go func() { errs <- StartSelfUpdate("0.62.0") }()
	}
	accepted := 0
	for i := 0; i < starts; i++ {
		err := <-errs
		if err == nil {
			accepted++
		} else if err.Error() != "update already in progress" {
			t.Errorf("rejected start: err = %v, want update already in progress", err)
		}
	}
	if n := arrived.Load(); n != starts {
		t.Fatalf("%d of %d starts reached the release check: they did not overlap", n, starts)
	}
	// One launch per accepted start; wait for exactly those goroutines.
	for i := 0; i < accepted; i++ {
		<-launched
	}
	if accepted != 1 {
		t.Fatalf("%d simultaneous starts launched %d downloads, want 1", starts, accepted)
	}
	if got := GetSelfUpdateStatus().Phase; got != "downloading" {
		t.Fatalf("phase = %q once a start is accepted, want downloading", got)
	}
}

// mkELF escribe una cabecera ELF mínima (solo los campos que lee
// elfArchMatches: mag, EI_DATA y e_machine) con la endianness indicada.
func mkELF(t *testing.T, machine uint16, eiData byte) string {
	t.Helper()
	p := t.TempDir() + "/bin"
	b := make([]byte, 64)
	copy(b[0:4], []byte{0x7f, 'E', 'L', 'F'})
	b[4], b[5] = 2, eiData
	if eiData == 2 {
		b[18] = byte(machine >> 8)
		b[19] = byte(machine)
	} else {
		b[18] = byte(machine)
		b[19] = byte(machine >> 8)
	}
	if err := os.WriteFile(p, b, 0755); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestElfArchMatches(t *testing.T) {
	mk := func(machine uint16) string {
		return mkELF(t, machine, 1)
	}
	// mkBE builds a big-endian (EI_DATA=2) ELF header, like GOARCH=mips.
	mkBE := func(machine uint16) string {
		return mkELF(t, machine, 2)
	}
	if ok, err := elfArchMatches("arm64", mk(183)); err != nil || !ok {
		t.Fatalf("arm64/EM_AARCH64 expected ok, got %v %v", ok, err)
	}
	if ok, _ := elfArchMatches("mipsle", mk(8)); !ok {
		t.Fatal("mipsle/EM_MIPS expected ok")
	}
	// Big-endian MIPS (e.g. Linksys LGS352C, rtl931x): the same EM_MIPS
	// value is stored MSB-first; a fixed LE read would reject it (#513).
	if ok, err := elfArchMatches("mips", mkBE(8)); err != nil || !ok {
		t.Fatalf("mips/EM_MIPS big-endian expected ok, got %v %v", ok, err)
	}
	if ok, _ := elfArchMatches("mipsle", mkBE(8)); !ok {
		t.Fatal("mipsle on a big-endian MIPS ELF must still match (same e_machine value)")
	}
	if ok, _ := elfArchMatches("arm64", mk(8)); ok {
		t.Fatal("arm64 on a MIPS ELF must be refused")
	}
	if ok, err := elfArchMatches("arm64", mk(0)); err != nil {
		t.Fatal("unexpected error")
	} else if ok {
		t.Fatal("EM 0 must not match arm64")
	}
	if _, err := elfArchMatches("arm64", t.TempDir()+"/no-elf"); err == nil {
		t.Fatal("non-ELF should error")
	}
	// Unknown arch fails closed.
	if ok, err := elfArchMatches("s390x", mk(183)); err == nil || ok {
		t.Fatalf("unknown arch must fail closed, got %v %v", ok, err)
	}
}

// A router on a network where github.com drops the connection while
// api.github.com answers lost the whole update to one failed fetch (#811).
func TestDownloadRetriesTransientFailure(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if hits.Add(1) < 3 {
			conn, _, err := w.(http.Hijacker).Hijack()
			if err == nil {
				conn.Close()
			}
			return
		}
		_, _ = w.Write([]byte("asset-bytes"))
	}))
	defer srv.Close()

	body, err := downloadBytesWithRetry(srv.URL, 3, 0)
	if err != nil {
		t.Fatalf("a transient failure must be retried, got: %v", err)
	}
	if string(body) != "asset-bytes" {
		t.Fatalf("body = %q", body)
	}
	if got := hits.Load(); got != 3 {
		t.Fatalf("server saw %d attempts, want 3", got)
	}
}

// The final error has to name the cause and the attempts, so the panel can
// say "cannot download the release asset" instead of a raw dial error.
func TestDownloadFailureNamesTheCause(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		conn, _, err := w.(http.Hijacker).Hijack()
		if err == nil {
			conn.Close()
		}
	}))
	defer srv.Close()

	_, err := downloadBytesWithRetry(srv.URL, 2, 0)
	if err == nil {
		t.Fatal("every attempt failed, an error is expected")
	}
	if msg := err.Error(); !strings.Contains(msg, "attempts") {
		t.Fatalf("the error must state how many attempts were made: %q", msg)
	}
}
