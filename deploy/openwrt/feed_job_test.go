package openwrt

import (
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// The release workflow only runs on a tag, so nothing exercises it between
// releases. These tests read it the way the runner does and check the parts
// that decide what the feed job is allowed to run.

type releaseJob struct {
	Container struct{ Image string }
	Strategy  struct {
		Matrix struct{ Include []map[string]string }
	}
	Steps []struct {
		Name, Uses, Run string
		With            map[string]any
	}
}

func readReleaseWorkflow(t *testing.T) map[string]releaseJob {
	t.Helper()
	data, err := os.ReadFile("../../.github/workflows/openwrt-package.yml")
	if err != nil {
		t.Fatal(err)
	}
	var workflow struct{ Jobs map[string]releaseJob }
	if err := yaml.Unmarshal(data, &workflow); err != nil {
		t.Fatal(err)
	}
	return workflow.Jobs
}

// A tag names whatever the registry serves that day; a digest names one image.
func TestFeedJobImagePinnedByDigest(t *testing.T) {
	image := readReleaseWorkflow(t)["apk-feed"].Container.Image
	if !regexp.MustCompile(`@sha256:[0-9a-f]{64}$`).MatchString(image) {
		t.Fatalf("apk-feed container image is not pinned by digest: %q", image)
	}
}

// No job in this workflow pushes with git: releases go through gh with a
// token in the step environment, and the feed branch is pushed by an action
// that takes the token as an input. The checkouts have no reason to leave
// one in .git/config for every later step to read.
func TestReleaseCheckoutsDropCredentials(t *testing.T) {
	checkouts := 0
	for name, job := range readReleaseWorkflow(t) {
		for _, step := range job.Steps {
			if strings.Contains(step.Run, "git push") {
				t.Errorf("job %s pushes with git in step %q: its checkout needs the credential, update this test", name, step.Name)
			}
			if !strings.HasPrefix(step.Uses, "actions/checkout@") {
				continue
			}
			checkouts++
			if persist, ok := step.With["persist-credentials"]; !ok || persist != false {
				t.Errorf("job %s: checkout without persist-credentials: false", name)
			}
		}
	}
	if checkouts == 0 {
		t.Fatal("no checkout found in the release workflow")
	}
}

// The feed is signed with the apk of the SDK that built the packages. The
// version is written in both jobs, and a bump that misses one is silent.
func TestFeedJobSDKMatchesPackages(t *testing.T) {
	jobs := readReleaseWorkflow(t)
	var script string
	for _, step := range jobs["apk-feed"].Steps {
		script += step.Run
	}
	legs := 0
	for _, leg := range jobs["package"].Strategy.Matrix.Include {
		if leg["format"] != "apk" {
			continue
		}
		legs++
		version := leg["sdk-version"]
		if !strings.Contains(script, "/releases/"+version+"/") || !strings.Contains(script, `SDK_NAME="openwrt-sdk-`+version+"-") {
			t.Errorf("%s is packaged with SDK %s, apk-feed uses another one", leg["sdk-target"], version)
		}
	}
	if legs == 0 {
		t.Fatal("no apk leg found in the package matrix")
	}
}

// Execute the feed signing step with curl, tar and sign-apk.sh stubbed. The
// SDK supplies the apk binary that signs the feed, so the tarball has to
// match the checksum pinned in the step before it is unpacked.
func TestFeedJobVerifiesSDK(t *testing.T) {
	var script string
	for _, step := range readReleaseWorkflow(t)["apk-feed"].Steps {
		if step.Name == "Sign APKs and generate index" {
			script = step.Run
		}
	}
	if script == "" {
		t.Fatal("missing feed signing step")
	}
	pin := regexp.MustCompile(`(?m)^SDK_SHA="[0-9a-f]{64}"$`)
	if n := len(pin.FindAllString(script, -1)); n != 1 {
		t.Fatalf("want one SDK checksum written in the step, found %d", n)
	}
	// The stub serves "fake-sdk", so the step only accepts it when the pinned
	// sum is replaced with the one of that body.
	matching := pin.ReplaceAllString(script, fmt.Sprintf(`SDK_SHA="%x"`, sha256.Sum256([]byte("fake-sdk"))))

	for _, tc := range []struct {
		name, script string
		curlExit     int
		wantSign     bool
	}{
		{"matching checksum", matching, 0, true},
		{"wrong checksum", script, 0, false},
		{"download fails", matching, 22, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			bin := filepath.Join(dir, "bin")
			scripts := filepath.Join(dir, "deploy", "openwrt")
			for _, d := range []string{bin, scripts} {
				if err := os.MkdirAll(d, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			tarLog := filepath.Join(dir, "tar.log")
			signLog := filepath.Join(dir, "sign.log")

			stubBinary(t, bin, "curl", `out=""; prev=""; url=""
for a in "$@"; do
  if [ "$prev" = "-o" ]; then out="$a"; fi
  case "$a" in http*) url="$a" ;; esac
  prev="$a"
done
case "$url" in
  *.tar.zst) printf 'fake-sdk' > "$out"; exit `+strconv.Itoa(tc.curlExit)+` ;;
  *) echo "unexpected request: $url" >&2; exit 22 ;;
esac
`)
			stubBinary(t, bin, "tar", `echo "tar $*" >> "`+tarLog+`"
`)
			stubBinary(t, scripts, "sign-apk.sh", `echo "sign $*" >> "`+signLog+`"
`)

			// In a container job the runner starts steps with `sh -e`.
			cmd := exec.Command("sh", "-e", "-c", tc.script)
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), "PATH="+bin+":/usr/bin:/bin", "HOME="+dir)
			out, err := cmd.CombinedOutput()
			_, tarErr := os.Stat(tarLog)
			_, signErr := os.Stat(signLog)
			unpacked, signed := tarErr == nil, signErr == nil

			if tc.wantSign {
				if err != nil || !unpacked || !signed {
					t.Fatalf("a good SDK was not used (err=%v, unpacked=%v, signed=%v):\n%s", err, unpacked, signed, out)
				}
				return
			}
			if unpacked {
				t.Errorf("the SDK was unpacked without a matching checksum:\n%s", out)
			}
			if signed {
				t.Errorf("the feed was signed with an unverified SDK:\n%s", out)
			}
			if err == nil {
				t.Errorf("the step did not fail:\n%s", out)
			}
		})
	}
}
