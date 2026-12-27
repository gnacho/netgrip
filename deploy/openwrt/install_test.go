package openwrt

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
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

// #1295: the GitHub API is rate limited per IP, so an empty answer from it
// must fall back to the releases/latest redirect (curl) or the atom feed
// (wget) instead of stopping the install.
func TestInstallerResolvesLatestTagWithoutTheAPI(t *testing.T) {
	baseTools := map[string]string{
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
	}
	wgetStub := `while [ "$#" -gt 0 ]; do
  case "$1" in
    -O) dest=$2; shift 2 ;;
    -T) shift 2 ;;
    -q) shift ;;
    *) url=$1; shift ;;
  esac
done
case "$url" in
  *api.github.com*) exit 0 ;;
  *releases.atom) printf '%s\n' "$TEST_ATOM"; exit 0 ;;
  *.sha256) printf '%s\n' "$TEST_SHA" > "$dest"; exit 0 ;;
  *) printf 'package' > "$dest"; exit 0 ;;
esac
`
	curlRedirect := `case "$*" in
  *api.github.com*) exit 0 ;;
  *releases/latest*) echo "https://github.com/gnacho/netgrip/releases/tag/v0.91.0" ;;
  *) exit 1 ;;
esac
`
	for _, tc := range []struct {
		name, curl string
	}{
		{"curl-redirect", curlRedirect},
		{"wget-atom", "exit 1\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bin := t.TempDir()
			tools := map[string]string{"wget": wgetStub, "curl": tc.curl}
			for name, body := range baseTools {
				tools[name] = body
			}
			for name, body := range tools {
				if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+body), 0755); err != nil {
					t.Fatal(err)
				}
			}
			cmd := exec.Command("sh", "../../install.sh")
			cmd.Env = append(os.Environ(), "PATH="+bin+":/usr/bin:/bin",
				"TEST_SHA="+sha256Hex("package"),
				"TEST_ATOM="+`<link rel="alternate" type="text/html" href="https://github.com/gnacho/netgrip/releases/tag/v0.91.0"/>`,
				"NETGRIP_ASSET_BASE=https://example.test/release")
			out, err := cmd.CombinedOutput()
			if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 5 {
				t.Fatalf("expected to reach apk add, got %v:\n%s", err, out)
			}
			if !strings.Contains(string(out), "installing netgrip v0.91.0") {
				t.Fatalf("latest tag was not resolved:\n%s", out)
			}
		})
	}
}

func TestInstallerFailsWhenNoRouteResolvesTheTag(t *testing.T) {
	bin := t.TempDir()
	tools := map[string]string{
		"id": "echo 0\n",
		"awk": `if [ "$2" = /etc/apk/arch ]; then
  echo aarch64_cortex-a53
else
  exec /usr/bin/awk "$@"
fi
`,
		"apk":  "case \"$1\" in --print-arch) echo aarch64 ;; esac\n",
		"wget": "exit 0\n",
		"curl": "exit 0\n",
	}
	for name, body := range tools {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+body), 0755); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command("sh", "../../install.sh")
	cmd.Env = append(os.Environ(), "PATH="+bin+":/usr/bin:/bin")
	out, err := cmd.CombinedOutput()
	exit, ok := err.(*exec.ExitError)
	if !ok || exit.ExitCode() != 4 {
		t.Fatalf("expected resolve failure, got %v:\n%s", err, out)
	}
	if !strings.Contains(string(out), "could not resolve the latest release tag") {
		t.Fatalf("unexpected error:\n%s", out)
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

// opkgOnlyPath returns PATH with the faked tools first and only the real
// utilities the installer needs, so the opkg branch runs even on a build
// machine that has apk-tools installed (#1043).
func opkgOnlyPath(t *testing.T, bin string) string {
	t.Helper()
	shadow := t.TempDir()
	for _, name := range []string{"awk", "sed", "tr", "head", "mktemp", "rm", "cat"} {
		real, err := exec.LookPath(name)
		if err != nil {
			t.Fatalf("%s not found: %v", name, err)
		}
		if err := os.Symlink(real, filepath.Join(shadow, name)); err != nil {
			t.Fatal(err)
		}
	}
	return bin + ":" + shadow
}

// OpenWrt 21.02-23.05 ship an opkg that cannot read the 24.10 package format
// and feeds without ethtool-full. The installer must stop before downloading
// instead of leaving opkg to report "unknown package" and "incompatible
// architectures" (#1043).
func TestInstallerRefusesPreDakotaOpenWrt(t *testing.T) {
	for _, tc := range []struct {
		name, release string
		wantExit      int
		wantOut       string
	}{
		{"vendor 21.02", "21.02-SNAPSHOT", 3, "24.10"},
		{"22.03", "22.03.7", 3, "24.10"},
		{"23.05", "23.05.5", 3, "24.10"},
		{"24.10", "24.10.4", 5, "opkg install failed"},
		{"numeric dev snapshot", "SNAPSHOT", 5, "opkg install failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bin := t.TempDir()
			log := filepath.Join(bin, "downloads")
			tools := map[string]string{
				"id": "echo 0\n",
				// Only the release file read is faked, stdin filters are real.
				"sed": `for a in "$@"; do last=$a; done
if [ "$last" = /etc/openwrt_release ]; then echo "$TEST_RELEASE"; exit 0; fi
exec /usr/bin/sed "$@"
`,
				"opkg": `case "$1" in
  print-architecture) printf 'arch all 100\narch aarch64_cortex-a53 160\n' ;;
  install) exit 1 ;;
esac
`,
				"wget": `while [ "$#" -gt 0 ]; do
  case "$1" in
    -O) dest=$2; shift 2 ;;
    *) url=$1; shift ;;
  esac
done
printf '%s\n' "$url" >> "$TEST_DOWNLOADS"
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
			cmd.Env = append(os.Environ(), "PATH="+opkgOnlyPath(t, bin),
				"TEST_RELEASE="+tc.release, "TEST_DOWNLOADS="+log,
				"NETGRIP_VERSION=v0.88.0", "NETGRIP_ASSET_BASE=https://example.test/release")
			out, err := cmd.CombinedOutput()
			exit, ok := err.(*exec.ExitError)
			if !ok || exit.ExitCode() != tc.wantExit {
				t.Fatalf("release %s: expected exit %d, got %v:\n%s", tc.release, tc.wantExit, err, out)
			}
			if !strings.Contains(string(out), tc.wantOut) {
				t.Errorf("release %s: expected %q in output, got:\n%s", tc.release, tc.wantOut, out)
			}
			downloads, _ := os.ReadFile(log)
			if tc.wantExit == 3 && len(downloads) != 0 {
				t.Errorf("release %s: downloaded %q before refusing", tc.release, downloads)
			}
			if tc.wantExit == 5 && !strings.Contains(string(downloads), "netgrip_0.88.0-1_aarch64_cortex-a53.ipk") {
				t.Errorf("release %s: expected the package download, got %q", tc.release, downloads)
			}
		})
	}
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

// standaloneAgentFixture writes a fake standalone netpulse agent under root
// and returns the path of its init log.
func standaloneAgentFixture(t *testing.T, root string) string {
	t.Helper()
	initLog := filepath.Join(root, "init.log")
	files := map[string]struct {
		body string
		mode fs.FileMode
	}{
		"etc/init.d/netpulse-agent":    {"#!/bin/sh\necho \"$1\" >> " + initLog + "\n", 0755},
		"usr/sbin/netpulse-agent":      {"agent", 0755},
		"usr/sbin/netpulse-watchdog":   {"watchdog", 0755},
		"tmp/netpulse-agent.heartbeat": {"beat", 0644},
		"etc/netpulse-agent.env":       {"NETPULSE_SERVER=https://np.example:8443\nNETPULSE_SLUG=rt-test\nNETPULSE_TOKEN=tok\n", 0600},
		"etc/crontabs/root":            {"0 4 * * * echo keep\n*/5 * * * * /usr/sbin/netpulse-watchdog\n", 0600},
	}
	for rel, f := range files {
		path := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(f.body), f.mode); err != nil {
			t.Fatal(err)
		}
	}
	return initLog
}

func writeExec(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+body), 0755); err != nil {
		t.Fatal(err)
	}
}

func installerBaseTools(t *testing.T, bin string, extra map[string]string) {
	t.Helper()
	tools := map[string]string{
		"id": "echo 0\n",
		"awk": `if [ "$2" = /etc/apk/arch ]; then
  echo aarch64_cortex-a53
else
  exec /usr/bin/awk "$@"
fi
`,
		"wget": `while [ "$#" -gt 0 ]; do
  case "$1" in
    -O) dest=$2; shift 2 ;;
    -T) shift 2 ;;
    -q) shift ;;
    *) url=$1; shift ;;
  esac
done
case "$url" in
  *.sha256) printf '%s\n' "$TEST_SHA" > "$dest"; exit 0 ;;
  *) printf 'package' > "$dest"; exit 0 ;;
esac
`,
		"curl": "exit 1\n",
	}
	for k, v := range extra {
		tools[k] = v
	}
	for name, body := range tools {
		writeExec(t, bin, name, body)
	}
}

func installerAgentTools(t *testing.T, bin, apkLog string) {
	t.Helper()
	apkStub := `case "$1" in
  --print-arch) echo aarch64 ;;
  info) exit 0 ;;
  del) echo "del $2" >> ` + apkLog + ` ;;
  add) exit 1 ;;
esac
`
	writeExec(t, bin, "apk", apkStub)
}

func TestInstallerWarnsAndRemovesStandaloneAgentWhenAccepted(t *testing.T) {
	root := t.TempDir()
	bin := t.TempDir()
	apkLog := filepath.Join(root, "apk.log")
	initLog := standaloneAgentFixture(t, root)
	installerBaseTools(t, bin, nil)
	installerAgentTools(t, bin, apkLog)

	cmd := exec.Command("sh", "../../install.sh")
	cmd.Env = append(os.Environ(), "PATH="+bin+":/usr/bin:/bin",
		"TEST_SHA="+sha256Hex("package"), "NETGRIP_VERSION=v0.91.0",
		"NETGRIP_ASSET_BASE=https://example.test/release",
		"NETGRIP_REMOVE_AGENT=1", "NETGRIP_AGENT_ROOT="+root)
	out, err := cmd.CombinedOutput()
	if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 5 {
		t.Fatalf("expected to reach apk add, got %v:\n%s", err, out)
	}
	if !strings.Contains(string(out), "WARNING: a standalone NetPulse agent is installed") {
		t.Fatalf("installer did not warn about the agent:\n%s", out)
	}
	if !strings.Contains(string(out), "standalone NetPulse agent removed") {
		t.Fatalf("installer did not report the removal:\n%s", out)
	}
	log, _ := os.ReadFile(initLog)
	if !strings.Contains(string(log), "stop") || !strings.Contains(string(log), "disable") {
		t.Errorf("init script was not stopped and disabled: %q", log)
	}
	for _, gone := range []string{
		"etc/init.d/netpulse-agent", "usr/sbin/netpulse-agent", "usr/sbin/netpulse-watchdog",
		"tmp/netpulse-agent.heartbeat", "etc/config/netpulse-agent",
	} {
		if _, err := os.Stat(filepath.Join(root, gone)); !os.IsNotExist(err) {
			t.Errorf("%s still present after removal", gone)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "etc/netpulse-agent.env")); err != nil {
		t.Errorf("agent config must be kept for adoption: %v", err)
	}
	cron, _ := os.ReadFile(filepath.Join(root, "etc/crontabs/root"))
	if strings.Contains(string(cron), "netpulse-watchdog") || !strings.Contains(string(cron), "echo keep") {
		t.Errorf("crontab not cleaned correctly: %q", cron)
	}
	apkOut, _ := os.ReadFile(apkLog)
	if !strings.Contains(string(apkOut), "del netpulse-agent") {
		t.Errorf("installed package was not removed: %q", apkOut)
	}
}

func TestInstallerKeepsStandaloneAgentWhenDeclined(t *testing.T) {
	root := t.TempDir()
	bin := t.TempDir()
	initLog := standaloneAgentFixture(t, root)
	installerBaseTools(t, bin, nil)
	installerAgentTools(t, bin, filepath.Join(root, "apk.log"))

	cmd := exec.Command("sh", "../../install.sh")
	cmd.Env = append(os.Environ(), "PATH="+bin+":/usr/bin:/bin",
		"TEST_SHA="+sha256Hex("package"), "NETGRIP_VERSION=v0.91.0",
		"NETGRIP_ASSET_BASE=https://example.test/release",
		"NETGRIP_REMOVE_AGENT=0", "NETGRIP_AGENT_ROOT="+root)
	out, err := cmd.CombinedOutput()
	if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 5 {
		t.Fatalf("expected to reach apk add, got %v:\n%s", err, out)
	}
	if !strings.Contains(string(out), "WARNING: a standalone NetPulse agent is installed") {
		t.Fatalf("installer did not warn about the agent:\n%s", out)
	}
	if !strings.Contains(string(out), "keeping the standalone agent") {
		t.Fatalf("installer did not report keeping the agent:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(root, "usr/sbin/netpulse-agent")); err != nil {
		t.Errorf("declined removal still deleted the agent: %v", err)
	}
	if b, _ := os.ReadFile(initLog); len(b) != 0 {
		t.Errorf("declined removal still touched the init script: %q", b)
	}
}

func TestInstallerExportsUCIAgentConfigBeforeRemoving(t *testing.T) {
	root := t.TempDir()
	bin := t.TempDir()
	cfg := filepath.Join(root, "etc/config/netpulse-agent")
	if err := os.MkdirAll(filepath.Dir(cfg), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfg, []byte("config main 'main'\n\toption server 'https://np.example:8443'\n\toption slug 'rt-test'\n\toption token 'tok'\n"), 0644); err != nil {
		t.Fatal(err)
	}
	uciStub := `for last; do :; done
case "$last" in
  netpulse-agent.main.server) echo "https://np.example:8443" ;;
  netpulse-agent.main.slug) echo "rt-test" ;;
  netpulse-agent.main.token) echo "tok-0123456789" ;;
  netpulse-agent.main.interval) echo "15s" ;;
  netpulse-agent.main.server_fp) echo "aabbccdd" ;;
  *) exit 1 ;;
esac
`
	installerBaseTools(t, bin, map[string]string{"uci": uciStub})
	apkLog := filepath.Join(root, "apk.log")
	installerAgentTools(t, bin, apkLog)

	cmd := exec.Command("sh", "../../install.sh")
	cmd.Env = append(os.Environ(), "PATH="+bin+":/usr/bin:/bin",
		"TEST_SHA="+sha256Hex("package"), "NETGRIP_VERSION=v0.91.0",
		"NETGRIP_ASSET_BASE=https://example.test/release",
		"NETGRIP_REMOVE_AGENT=1", "NETGRIP_AGENT_ROOT="+root)
	out, err := cmd.CombinedOutput()
	if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 5 {
		t.Fatalf("expected to reach apk add, got %v:\n%s", err, out)
	}
	exported, err := os.ReadFile(filepath.Join(root, "etc/netpulse-agent.env"))
	if err != nil {
		t.Fatalf("UCI config was not exported for adoption: %v\n%s", err, out)
	}
	for _, want := range []string{
		"NETPULSE_SERVER=https://np.example:8443", "NETPULSE_SLUG=rt-test",
		"NETPULSE_TOKEN=tok-0123456789", "NETPULSE_INTERVAL=15s",
		"NETPULSE_SERVER_FP=aabbccdd", "NETPULSE_ENABLED=1",
	} {
		if !strings.Contains(string(exported), want) {
			t.Errorf("exported config missing %q:\n%s", want, exported)
		}
	}
	if _, err := os.Stat(cfg); !os.IsNotExist(err) {
		t.Errorf("UCI config still present after removal")
	}
}

// removeAgentWithCrontab runs the installer over a fake standalone agent,
// accepting its removal, and returns the root it ran on. cron is the content
// of root's crontab; nil means the router has no crontab at all.
func removeAgentWithCrontab(t *testing.T, cron *string, tools map[string]string) string {
	t.Helper()
	root := t.TempDir()
	bin := t.TempDir()
	standaloneAgentFixture(t, root)
	cronPath := filepath.Join(root, "etc/crontabs/root")
	if cron == nil {
		if err := os.Remove(cronPath); err != nil {
			t.Fatal(err)
		}
	} else if err := os.WriteFile(cronPath, []byte(*cron), 0600); err != nil {
		t.Fatal(err)
	}
	installerBaseTools(t, bin, tools)
	installerAgentTools(t, bin, filepath.Join(root, "apk.log"))

	cmd := exec.Command("sh", "../../install.sh")
	cmd.Env = append(os.Environ(), "PATH="+bin+":/usr/bin:/bin",
		"TEST_SHA="+sha256Hex("package"), "NETGRIP_VERSION=v0.91.0",
		"NETGRIP_ASSET_BASE=https://example.test/release",
		"NETGRIP_REMOVE_AGENT=1", "NETGRIP_AGENT_ROOT="+root)
	out, err := cmd.CombinedOutput()
	if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 5 {
		t.Fatalf("expected to reach apk add, got %v:\n%s", err, out)
	}
	if !strings.Contains(string(out), "standalone NetPulse agent removed") {
		t.Fatalf("installer did not report the removal:\n%s", out)
	}
	return root
}

// crontabsDir lists what is left next to root's crontab: a working file
// forgotten in that directory is a defect of its own.
func crontabsDir(t *testing.T, root string) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(root, "etc/crontabs"))
	if err != nil {
		t.Fatal(err)
	}
	names := []string{}
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func TestInstallerCleansTheCrontabWhenRemovingTheAgent(t *testing.T) {
	const watchdog = "*/5 * * * * /usr/sbin/netpulse-watchdog\n"
	const others = "# m h dom mon dow command\n0 4 * * * echo keep\n\n30 3 * * 0 echo weekly\n"
	cases := []struct {
		name string
		cron string
		want string
	}{
		// The watchdog binary is deleted a few lines above: a crontab that
		// only had its line must not keep calling it.
		{"the watchdog is the only line", watchdog, ""},
		{"the other lines are kept in order",
			"# m h dom mon dow command\n0 4 * * * echo keep\n" + watchdog + "\n30 3 * * 0 echo weekly\n", others},
		{"two watchdog lines",
			watchdog + "0 4 * * * echo keep\n*/5 * * * * /usr/sbin/netpulse-watchdog >/dev/null 2>&1\n", "0 4 * * * echo keep\n"},
		{"no watchdog line", others, others},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := removeAgentWithCrontab(t, &tc.cron, nil)
			got, err := os.ReadFile(filepath.Join(root, "etc/crontabs/root"))
			if err != nil {
				t.Fatalf("crontab is gone: %v", err)
			}
			if string(got) != tc.want {
				t.Errorf("crontab after the removal:\n got %q\nwant %q", got, tc.want)
			}
			if left := crontabsDir(t, root); len(left) != 1 {
				t.Errorf("stray file left in the crontabs directory: %q", left)
			}
		})
	}

	t.Run("no crontab", func(t *testing.T) {
		root := removeAgentWithCrontab(t, nil, nil)
		if left := crontabsDir(t, root); len(left) != 0 {
			t.Errorf("a router without a crontab ended up with one: %q", left)
		}
	})
}

// A filter that fails has produced nothing usable: its empty output must not
// be taken for "no line survives" and replace a crontab that has other jobs.
func TestInstallerKeepsTheCrontabWhenItCannotBeFiltered(t *testing.T) {
	hit := filepath.Join(t.TempDir(), "hit")
	fail := "echo hit >> " + hit + "; exit 2 "
	cron := "0 4 * * * echo keep\n*/5 * * * * /usr/sbin/netpulse-watchdog\n"
	root := removeAgentWithCrontab(t, &cron, map[string]string{
		"grep": "case \"$1\" in -v) " + fail + ";; esac\nexec /usr/bin/grep \"$@\"\n",
		"sed":  "case \"$*\" in *netpulse-watchdog*) " + fail + ";; esac\nexec /usr/bin/sed \"$@\"\n",
	})
	if _, err := os.Stat(hit); err != nil {
		t.Fatalf("the failing filter never ran, so this test checks nothing: %v", err)
	}
	got, _ := os.ReadFile(filepath.Join(root, "etc/crontabs/root"))
	if string(got) != cron {
		t.Errorf("a failed filter still replaced the crontab:\n got %q\nwant %q", got, cron)
	}
}
