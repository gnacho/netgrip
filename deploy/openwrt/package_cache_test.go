package openwrt

import (
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The SDK cache (#1109) lives in package.sh, not only in the workflow: the
// workflow points SDK_CACHE_DIR at the actions/cache directory and the script
// decides whether to download or copy. Both branches are exercised here with
// curl, tar and make stubbed, so a change that silently stops reading the
// cache fails in CI instead of at the next release.

const sdkName = "openwrt-sdk-25.12.5-x86-64_gcc-14.3.0_musl.Linux-x86_64.tar.zst"

// fakeSDK is what the curl stub serves as the tarball, and fakeSDKSum its
// sha256, which the stub's sha256sums lists: a tarball whose checksum does not
// match is refused, cache or download (#1735).
const fakeSDK = "fake-sdk"

func fakeSDKSum() string { return fmt.Sprintf("%x", sha256.Sum256([]byte(fakeSDK))) }

// stubBinary writes an executable shell stub under dir and returns its path.
func stubBinary(t *testing.T, dir, name, body string) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
}

// runPackageWithStubs runs package.sh with a PATH whose curl/tar/make are
// stubs. It returns the combined output and the curl log (one URL per line,
// only for real downloads).
func runPackageWithStubs(t *testing.T, cacheDir string, extraEnv ...string) (output, downloads string) {
	t.Helper()
	bin := t.TempDir()
	curlLog := filepath.Join(bin, "curl.log")
	// The script refuses to use a tarball that does not match the official
	// checksum, so the stub index has to serve the hash of the fake file.
	fakeSum := fakeSDKSum()

	// curl: the directory URL prints an index (the script greps the SDK
	// name out of it), a request with -o downloads and records the URL.
	stubBinary(t, bin, "curl", `out=""; prev=""
for a in "$@"; do
  if [ "$prev" = "-o" ]; then out="$a"; fi
  prev="$a"
done
if [ -n "$out" ]; then
  echo "curl $*" >> "`+curlLog+`"
  printf 'fake-sdk' > "$out"
else
  case "$*" in
    *sha256sums) echo "${STUB_SHA:-`+fakeSum+`} *`+sdkName+`" ;;
    *) echo '<a href="`+sdkName+`">sdk</a>' ;;
  esac
fi
`)

	// tar: unpacking is a mkdir named after the archive.
	stubBinary(t, bin, "tar", `prev=""
for a in "$@"; do
  if [ "$prev" = "-xf" ]; then
    dir=$(basename "$a" .tar.zst)
    mkdir -p "$dir"
  fi
  prev="$a"
done
`)

	// make: the SDK compile is not what this test is about.
	stubBinary(t, bin, "make", `exit 0
`)

	binary := filepath.Join(bin, "netgrip-x86_64")
	if err := os.WriteFile(binary, []byte("binary"), 0o755); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command("./package.sh", "25.12.5", "x86/64", "", "apk", binary)
	cmd.Dir = "."
	cmd.Env = append(os.Environ(),
		"PATH="+bin+":"+os.Getenv("PATH"),
		"SDK_CACHE_DIR="+cacheDir,
		"PKG_VERSION=1.2.3",
		"PKG_RELEASE=1",
	)
	cmd.Env = append(cmd.Env, extraEnv...)
	out, err := cmd.CombinedOutput()
	// The stub make leaves no .apk, so the script may end with "NOT FOUND";
	// a non-zero exit is not what this test asserts. A missing SDK line or a
	// wrong cache decision is.
	if err != nil {
		t.Logf("package.sh exited with %v (expected with stub make):\n%s", err, out)
	}
	logged, _ := os.ReadFile(curlLog)
	return string(out), string(logged)
}

func TestPackageScriptUsesCachedSDK(t *testing.T) {
	cacheDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(cacheDir, sdkName), []byte(fakeSDK), 0o644); err != nil {
		t.Fatal(err)
	}
	output, downloads := runPackageWithStubs(t, cacheDir)
	if !strings.Contains(output, "SDK from cache") {
		t.Fatalf("the cache was not used:\n%s", output)
	}
	if strings.Contains(downloads, ".tar.zst") {
		t.Fatalf("the SDK was downloaded despite a cache hit: %s", downloads)
	}
}

func TestPackageScriptDownloadsOnCacheMiss(t *testing.T) {
	cacheDir := t.TempDir()
	output, downloads := runPackageWithStubs(t, cacheDir)
	if strings.Contains(output, "SDK from cache") {
		t.Fatalf("reported a cache hit on an empty cache:\n%s", output)
	}
	if !strings.Contains(downloads, sdkName) {
		t.Fatalf("the SDK was not downloaded on a miss: %q", downloads)
	}
	// A miss fills the cache so the next leg on the same key hits.
	if _, err := os.Stat(filepath.Join(cacheDir, sdkName)); err != nil {
		t.Fatalf("download did not populate the cache: %v", err)
	}
}

// A cached tarball is held to the same checksum as a download: being a
// readable archive is not being the SDK, and the cache is restored from
// somewhere else (#1735). A mismatch throws it away and fetches it again.
func TestPackageScriptRedownloadsACachedSDKWithTheWrongChecksum(t *testing.T) {
	cacheDir := t.TempDir()
	cached := filepath.Join(cacheDir, sdkName)
	if err := os.WriteFile(cached, []byte("cached-sdk-that-does-not-match"), 0o644); err != nil {
		t.Fatal(err)
	}
	output, downloads := runPackageWithStubs(t, cacheDir)
	if strings.Contains(output, "SDK from cache") {
		t.Fatalf("a cached SDK with the wrong checksum was used:\n%s", output)
	}
	if !strings.Contains(output, "checksum mismatch") {
		t.Fatalf("the mismatch was not reported:\n%s", output)
	}
	if !strings.Contains(downloads, sdkName) {
		t.Fatalf("the SDK was not downloaded again: %q", downloads)
	}
	got, err := os.ReadFile(cached)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != fakeSDK {
		t.Fatalf("the cache still holds the bad tarball: %q", got)
	}
}

// A pinned checksum serves both paths: the cache and the download are held to
// it without asking the server that hands out the tarball (#1730, #1735).
func TestPackageScriptUsesAPinnedSDKChecksum(t *testing.T) {
	cacheDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(cacheDir, sdkName), []byte(fakeSDK), 0o644); err != nil {
		t.Fatal(err)
	}
	// The server hands out a different checksum than the pin. The pin is what
	// counts, which is the difference between having one and not.
	other := fmt.Sprintf("%x", sha256.Sum256([]byte("some-other-sdk")))
	output, downloads := runPackageWithStubs(t, cacheDir, "SDK_SHA256="+fakeSDKSum(), "STUB_SHA="+other)
	if !strings.Contains(output, "SDK from cache") {
		t.Fatalf("the pinned cache entry was not used:\n%s", output)
	}
	if strings.Contains(downloads, ".tar.zst") {
		t.Fatalf("the SDK was downloaded despite a pinned cache hit: %s", downloads)
	}
	output, _ = runPackageWithStubs(t, cacheDir, "STUB_SHA="+other)
	if strings.Contains(output, "SDK from cache") {
		t.Fatalf("the cache was used against the server checksum alone:\n%s", output)
	}
	// The same pin refuses a cache entry that does not hash to it.
	if err := os.WriteFile(filepath.Join(cacheDir, sdkName), []byte("some-other-sdk"), 0o644); err != nil {
		t.Fatal(err)
	}
	output, _ = runPackageWithStubs(t, cacheDir, "SDK_SHA256="+fakeSDKSum())
	if strings.Contains(output, "SDK from cache") {
		t.Fatalf("a cache entry that does not match the pin was used:\n%s", output)
	}
}
