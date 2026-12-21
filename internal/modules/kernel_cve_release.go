package modules

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Naming the OpenWrt release that carries the kernel fix (#1432).
//
// The card could already say "CVE-2026-139281, fixed in 6.12.119", and the
// operator still had to work out what to install. OpenWrt ships kernels per
// target, so the answer lives in
// releases/<version>/targets/<target>/profiles.json, under linux_kernel.
//
// Only the newest release is read, not every release newer than the running
// one. Walking the whole list would answer "the oldest release that happens
// to carry the fix", which is not what anyone should install: a point release
// in the middle of a series is already superseded. One read answers the
// question the card is actually asking, and when the newest release is still
// short of the fix, that is worth saying too.
//
// Nothing is read at all unless the kernel is exposed: a clear card has
// nothing to look up.

// Fix lookup outcomes. Four, because they are four different facts and
// collapsing them would make the card lie by omission.
const (
	// KernelCVEFixNamed: the newest release carries the fix for at least one
	// open finding, and FixRelease names it.
	KernelCVEFixNamed = "named"
	// KernelCVEFixNotYet: the newest release was read and its kernel is still
	// older than the fix. There is nothing to install yet.
	KernelCVEFixNotYet = "not_yet"
	// KernelCVEFixNoNewer: nothing upstream is newer than what is running.
	KernelCVEFixNoNewer = "no_newer"
	// KernelCVEFixUnknown: the lookup could not be done (offline, no target,
	// the target is gone from the newest release, unparseable version).
	KernelCVEFixUnknown = "unknown"
)

var reReleaseDir = regexp.MustCompile(`href="(\d+\.\d+(?:\.\d+)?)/"`)

// releaseLess compares dotted numeric releases: "25.12.6" < "25.12.7", and
// "9.9" < "25.12" because the parts are numbers, not text. A missing part
// counts as zero, so "25.12" < "25.12.1".
func releaseLess(a, b string) bool {
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < 3; i++ {
		na, nb := 0, 0
		if i < len(pa) {
			na, _ = strconv.Atoi(pa[i])
		}
		if i < len(pb) {
			nb, _ = strconv.Atoi(pb[i])
		}
		if na != nb {
			return na < nb
		}
	}
	return false
}

// newestReleaseFrom picks the newest full release in the index, rc and
// snapshot entries excluded by the pattern itself.
func newestReleaseFrom(index string) (string, bool) {
	seen := map[string]bool{}
	for _, m := range reReleaseDir.FindAllStringSubmatch(index, -1) {
		seen[m[1]] = true
	}
	if len(seen) == 0 {
		return "", false
	}
	list := make([]string, 0, len(seen))
	for r := range seen {
		list = append(list, r)
	}
	sort.Slice(list, func(i, j int) bool { return releaseLess(list[i], list[j]) })
	return list[len(list)-1], true
}

// readDistribTarget returns the build target, "qualcommax/ipq807x", which is
// what picks the right profiles.json. Empty when it cannot be read.
var readDistribTarget = func() string {
	return distribField("DISTRIB_TARGET")
}

// targetKernelFetch reads the kernel version a release ships for one target.
var targetKernelFetch = func(ctx context.Context, release, target string) (string, error) {
	url := fmt.Sprintf("https://downloads.openwrt.org/releases/%s/targets/%s/profiles.json", release, target)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	client := &http.Client{Timeout: 8 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		// A target dropped from the newest release answers 404, and that is a
		// real answer: this device has no newer firmware there.
		return "", fmt.Errorf("profiles.json: %s", resp.Status)
	}
	// The file is about 46 KB for a busy target and only one field is wanted,
	// so the rest of the document is decoded and discarded rather than held.
	var payload struct {
		LinuxKernel struct {
			Version string `json:"version"`
		} `json:"linux_kernel"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&payload); err != nil {
		return "", err
	}
	if payload.LinuxKernel.Version == "" {
		return "", fmt.Errorf("profiles.json: no linux_kernel.version")
	}
	return payload.LinuxKernel.Version, nil
}

// The kernel of a published release never changes, so this is cached by
// release and target for as long as the release index is.
var (
	targetKernelMu    sync.Mutex
	targetKernelCache = map[string]string{}
)

func cachedTargetKernel(ctx context.Context, release, target string) (string, bool) {
	key := release + "|" + target
	targetKernelMu.Lock()
	defer targetKernelMu.Unlock()
	if v, ok := targetKernelCache[key]; ok {
		return v, v != ""
	}
	v, err := targetKernelFetch(ctx, release, target)
	if err != nil {
		// Not cached as empty: a network blip must not pin "unknown" on the
		// card until the daemon restarts.
		return "", false
	}
	targetKernelCache[key] = v
	return v, true
}

// annotateFixRelease fills in which release closes each open finding.
//
// It never changes State, never invents a finding and never downgrades
// "exposed" to anything softer: the worst it can say is that it could not
// find out.
func annotateFixRelease(ctx context.Context, probe KernelCVEProbe) KernelCVEProbe {
	if probe.State != KernelCVEExposed {
		return probe
	}
	probe.FixState = KernelCVEFixUnknown

	target := readDistribTarget()
	running, runningOK := seriesOfRelease(distribField("DISTRIB_RELEASE"))
	if target == "" || !runningOK {
		return probe
	}
	index, ok := cachedReleaseIndex(ctx)
	if !ok {
		return probe
	}
	newest, ok := newestReleaseFrom(index)
	if !ok {
		return probe
	}
	if !releaseLess(running, newest) {
		probe.FixState = KernelCVEFixNoNewer
		return probe
	}
	kernel, ok := cachedTargetKernel(ctx, newest, target)
	if !ok {
		return probe
	}
	shipped, ok := parseKernelVersion(kernel)
	if !ok {
		return probe
	}

	named := false
	for i := range probe.Findings {
		f := &probe.Findings[i]
		if !f.Updatable || f.FixedIn == "" {
			continue
		}
		want, ok := parseKernelVersion(f.FixedIn)
		if !ok {
			continue
		}
		if !versionLess(shipped, want) {
			f.FixedRelease = newest
			named = true
		}
	}
	probe.FixRelease = newest
	probe.FixKernel = kernel
	if named {
		probe.FixState = KernelCVEFixNamed
	} else {
		probe.FixState = KernelCVEFixNotYet
	}
	return probe
}

// seriesOfRelease accepts a full release ("25.12.7") and reports it as is,
// refusing SNAPSHOT and rc builds the same way seriesOf does.
func seriesOfRelease(release string) (string, bool) {
	release = strings.TrimSpace(release)
	if _, ok := seriesOf(release); !ok {
		return "", false
	}
	return release, true
}

// ProbeKernelCVEWithFix is ProbeKernelCVE plus the release lookup. The split
// keeps the pure, offline probe available to anything that must not touch the
// network.
func ProbeKernelCVEWithFix(ctx context.Context) KernelCVEProbe {
	return annotateFixRelease(ctx, ProbeKernelCVE())
}
