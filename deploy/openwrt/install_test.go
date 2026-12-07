package openwrt

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestInstallerSelectsNativeAPK(t *testing.T) {
	for _, tc := range []struct {
		name, arch, exists string
	}{
		// A release that only published the OpenWrt package arch for apk.
		{"package-arch-only", "aarch64_cortex-a72", "aarch64_cortex-a72"},
		// A release that only published the Go ABI for apk.
		{"go-abi-only", "aarch64_cortex-a53", "arm64"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bin := t.TempDir()
			log := filepath.Join(bin, "downloads")
			tools := map[string]string{
				"id": "echo 0\n",
				"awk": `if [ "$2" = /etc/apk/arch ]; then
  echo "$TEST_ARCH"
else
  exec /usr/bin/awk "$@"
fi
`,
				"apk": `case "$1" in
  --print-arch) echo aarch64 ;;
  add) exit 1 ;;
esac
`,
				"wget": `while [ "$#" -gt 0 ]; do
  case "$1" in
    -O) dest=$2; shift 2 ;;
    *) url=$1; shift ;;
  esac
done
printf '%s\n' "$url" >> "$TEST_DOWNLOADS"
case "$url" in
  *.sha256) printf '%s\n' "$TEST_SHA" > "$dest"; exit 0 ;;
  *"$TEST_EXISTS.apk") ;;
  *) echo "wget: server returned 404" >&2; exit 1 ;;
esac
printf 'package' > "$dest"
`,
				"curl": "exit 1\n",
			}
			for name, body := range tools {
				if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+body), 0755); err != nil {
					t.Fatal(err)
				}
			}
			cmd := exec.Command("sh", "../../install.sh")
			cmd.Env = append(os.Environ(), "PATH="+bin+":/usr/bin:/bin",
				"TEST_ARCH="+tc.arch, "TEST_EXISTS="+tc.exists, "TEST_DOWNLOADS="+log,
				"TEST_SHA="+sha256Hex("package"),
				"NETGRIP_VERSION=v0.78.0", "NETGRIP_ASSET_BASE=https://example.test/release")
			out, err := cmd.CombinedOutput()
			// Stop at apk add so the test never installs a package or starts a service.
			if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 5 || !strings.Contains(string(out), "apk add failed") {
				t.Fatalf("expected to reach apk add, got %v:\n%s", err, out)
			}
			downloads, err := os.ReadFile(log)
			if err != nil {
				t.Fatal(err)
			}
			urls := strings.Fields(string(downloads))
			want := "https://example.test/release/netgrip-0.78.0-r1-" + tc.exists + ".apk"
			// The asset, then its checksum sidecar (#1045).
			if len(urls) < 2 || urls[len(urls)-2] != want || urls[len(urls)-1] != want+".sha256" {
				t.Fatalf("downloaded %v, want %s and its sidecar", urls, want)
			}
			// An asset that does not exist is probed quietly (#665).
			if strings.Contains(string(out), "404") {
				t.Errorf("a failed candidate leaks its error:\n%s", out)
			}
		})
	}
}

func TestInstallerDownloadFailureSuggestsHTTPSDownloader(t *testing.T) {
	bin := t.TempDir()
	tools := map[string]string{
		"id": "echo 0\n",
		"awk": `if [ "$2" = /etc/apk/arch ]; then
  echo aarch64_cortex-a53
else
  exec /usr/bin/awk "$@"
fi
`,
		"apk": `case "$1" in
  --print-arch) echo aarch64 ;;
esac
`,
		"wget": "echo 'HTTPS support not compiled in' >&2\nexit 1\n",
		"curl": "exit 1\n",
	}
	for name, body := range tools {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+body), 0755); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command("sh", "../../install.sh")
	cmd.Env = append(os.Environ(), "PATH="+bin+":/usr/bin:/bin",
		"NETGRIP_VERSION=v0.79.0", "NETGRIP_ASSET_BASE=https://example.test/release")
	out, err := cmd.CombinedOutput()
	exit, ok := err.(*exec.ExitError)
	if !ok || exit.ExitCode() != 4 {
		t.Fatalf("expected download failure, got %v:\n%s", err, out)
	}
	if !strings.Contains(string(out), "HTTPS-capable") {
		t.Errorf("expected an HTTPS downloader hint, got:\n%s", out)
	}
	// The real error is kept when every candidate fails, so the user can see why.
	if !strings.Contains(string(out), "HTTPS support not compiled in") {
		t.Errorf("expected the downloader error to be reported, got:\n%s", out)
	}
	if strings.Contains(string(out), "no asset for this combination?") {
		t.Errorf("error points to a missing asset despite the TLS failure:\n%s", out)
	}
}

// The installer trusts whatever it downloads unless it checks the published
// digest. The sidecar is optional for releases before #1045, but a mismatch
// must stop the install (#1045).
func TestInstallerVerifiesPublishedChecksum(t *testing.T) {
	for _, tc := range []struct {
		mode, wantOut string
		wantExit      int
	}{
		{"match", "checksum verified", 5},
		{"mismatch", "checksum mismatch", 5},
		{"missing", "no checksum published", 5},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			bin := t.TempDir()
			tools := map[string]string{
				"id": "echo 0\n",
				"awk": `if [ "$2" = /etc/apk/arch ]; then
  echo aarch64_cortex-a53
else
  exec /usr/bin/awk "$@"
fi
`,
				"apk": `case "$1" in
  --print-arch) echo aarch64 ;;
  add) exit 1 ;;
esac
`,
				"wget": `while [ "$#" -gt 0 ]; do
  case "$1" in
    -O) dest=$2; shift 2 ;;
    *) url=$1; shift ;;
  esac
done
case "$url" in
  *.sha256)
    case "$TEST_MODE" in
      missing) echo "wget: server returned 404" >&2; exit 1 ;;
      mismatch) printf '%s\n' "0000000000000000000000000000000000000000000000000000000000000000" > "$dest" ;;
      *) printf '%s\n' "$TEST_SHA" > "$dest" ;;
    esac
    exit 0 ;;
esac
printf 'package' > "$dest"
`,
				"curl": "exit 1\n",
			}
			for name, body := range tools {
				if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+body), 0755); err != nil {
					t.Fatal(err)
				}
			}
			cmd := exec.Command("sh", "../../install.sh")
			cmd.Env = append(os.Environ(), "PATH="+bin+":/usr/bin:/bin",
				"TEST_MODE="+tc.mode, "TEST_SHA="+sha256Hex("package"),
				"NETGRIP_VERSION=v0.88.0", "NETGRIP_ASSET_BASE=https://example.test/release")
			out, err := cmd.CombinedOutput()
			// apk add fails on purpose: the checksum gate runs before it.
			exit, ok := err.(*exec.ExitError)
			if !ok || exit.ExitCode() != tc.wantExit {
				t.Fatalf("expected exit %d, got %v:\n%s", tc.wantExit, err, out)
			}
			if !strings.Contains(string(out), tc.wantOut) {
				t.Errorf("expected %q in output, got:\n%s", tc.wantOut, out)
			}
			if tc.mode == "mismatch" && strings.Contains(string(out), "apk add failed") {
				t.Errorf("a mismatched package reached apk:\n%s", out)
			}
		})
	}
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// Execute the release upload step with local packages and a stubbed GitHub CLI.
// Existing heal scripts require the generic suffix even in new releases.
func TestAPKReleaseNames(t *testing.T) {
	data, err := os.ReadFile("../../.github/workflows/openwrt-package.yml")
	if err != nil {
		t.Fatal(err)
	}
	var workflow struct {
		Jobs map[string]struct {
			Strategy struct {
				Matrix struct{ Include []map[string]string }
			}
			Steps []struct{ Name, Run string }
		}
	}
	if err := yaml.Unmarshal(data, &workflow); err != nil {
		t.Fatal(err)
	}
	job := workflow.Jobs["package"]
	var upload string
	for _, step := range job.Steps {
		if step.Name == "Upload to release" {
			upload = step.Run
		}
	}
	if upload == "" {
		t.Fatal("missing release upload step")
	}
	seen := map[string]bool{}
	for _, row := range job.Strategy.Matrix.Include {
		if row["format"] != "apk" {
			continue
		}
		t.Run(row["pkgarch"], func(t *testing.T) {
			dir := t.TempDir()
			packages := filepath.Join(dir, "dist", "packages")
			if err := os.MkdirAll(packages, 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(packages, "netgrip-0.78.0-r1.apk"), []byte("package"), 0644); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "gh"), []byte("#!/bin/sh\nexit 0\n"), 0755); err != nil {
				t.Fatal(err)
			}
			// The upload step signs each package with deploy/sign-release.go;
			// the fake go writes the sidecars the upload then globs.
			fakeGo := "#!/bin/sh\nfor last; do :; done\necho digest > \"$last.sha256\"\necho sig > \"$last.sha256.sig\"\n"
			if err := os.WriteFile(filepath.Join(dir, "go"), []byte(fakeGo), 0755); err != nil {
				t.Fatal(err)
			}
			script := upload
			for key, value := range row {
				script = strings.ReplaceAll(script, "${{ matrix."+key+" }}", value)
			}
			script = strings.ReplaceAll(script, "${{ github.repository }}", "example/netgrip")
			// GitHub's expression defaults to the binary when no native suffix is set.
			suffix := row["asset-suffix"]
			if suffix == "" {
				suffix = row["binary"]
			}
			script = strings.ReplaceAll(script, "${{ matrix.asset-suffix || matrix.binary }}", suffix)
			cmd := exec.Command("sh", "-eu", "-c", script)
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), "PATH="+dir+":/usr/bin:/bin", "TAG=v0.78.0")
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("%v: %s", err, out)
			}
			want := strings.TrimPrefix(suffix, "linux-")
			if _, err := os.Stat(filepath.Join(packages, "netgrip-0.78.0-r1-"+want+".apk")); err != nil {
				t.Fatal(err)
			}
			if seen[want] {
				t.Errorf("two matrix rows publish the same asset name: netgrip-0.78.0-r1-%s.apk", want)
			}
			seen[want] = true
		})
	}
}
