package modules

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ReleaseSupport answers one question the per-CVE card cannot: is this OpenWrt
// series still maintained at all?
//
// OpenWrt changed its policy in December 2026: only one stable series gets
// fixes at a time, the newest one. A router on the last point release of an
// older series is fully patched and still end of life, and many fixes ship
// without a CVE entry, so the CVE table never sees them. This probe reads the
// series in use from /etc/openwrt_release and compares it with the newest
// final series published in downloads.openwrt.org/releases/.
//
// The result is honest about the three outcomes: supported, out of support,
// and cannot tell (offline, unparseable, SNAPSHOT). Silence is never reported
// as safe.

const openwrtReleasesURL = "https://downloads.openwrt.org/releases/"

// ReleaseSupportProbe is the API view.
type ReleaseSupportProbe struct {
	// Series is "25.12" for 25.12.6.
	Series string `json:"series"`
	// Version is the full DISTRIB_RELEASE, for the card's title.
	Version string `json:"version"`
	// Newest is the newest final series upstream, e.g. "25.12".
	Newest string `json:"newest,omitempty"`
	// State is "supported" | "eol" | "unknown".
	State string `json:"state"`
	// Reason explains State when it is "unknown", and is empty otherwise.
	Reason string `json:"reason,omitempty"`
	// Checked is when the upstream list was read (RFC 3339), empty when the
	// answer came from cache or could not be read.
	Checked string `json:"checked,omitempty"`
}

const (
	releaseStateSupported = "supported"
	releaseStateEOL       = "eol"
	releaseStateUnknown   = "unknown"
)

// releaseSuffix marks a DISTRIB_RELEASE that is not a stable series.
var reStableSeries = regexp.MustCompile(`^(\d+)\.(\d+)(?:\.\d+)?$`)

// seriesOf turns "25.12.6" or "25.12" into "25.12". It reports false for a
// SNAPSHOT, an rc, or anything that is not major.minor.
func seriesOf(release string) (string, bool) {
	m := reStableSeries.FindStringSubmatch(strings.TrimSpace(release))
	if m == nil {
		return "", false
	}
	return m[1] + "." + m[2], true
}

// releaseSeries compares two series by number, not by text: "9.9" < "25.12".
func seriesLess(a, b string) bool {
	pa := strings.Split(a, ".")
	pb := strings.Split(b, ".")
	for i := 0; i < 2; i++ {
		na, _ := strconv.Atoi(pa[i])
		nb, _ := strconv.Atoi(pb[i])
		if na != nb {
			return na < nb
		}
	}
	return false
}

// newestSeriesFrom picks the newest final series in the release index. rc and
// snapshot entries are ignored on purpose: while a major is in pre-release,
// the previous series is still the supported one.
func newestSeriesFrom(index string) (string, bool) {
	re := regexp.MustCompile(`href="(\d+\.\d+(?:\.\d+)?)/"`)
	series := map[string]bool{}
	for _, m := range re.FindAllStringSubmatch(index, -1) {
		if s, ok := seriesOf(m[1]); ok {
			series[s] = true
		}
	}
	if len(series) == 0 {
		return "", false
	}
	list := make([]string, 0, len(series))
	for s := range series {
		list = append(list, s)
	}
	sort.Slice(list, func(i, j int) bool { return seriesLess(list[i], list[j]) })
	return list[len(list)-1], true
}

// releaseSupportFor is the pure decision, so every case is testable without a
// router or a network.
func releaseSupportFor(distribRelease, newest string, newestOK bool) ReleaseSupportProbe {
	probe := ReleaseSupportProbe{Version: strings.TrimSpace(distribRelease)}
	series, ok := seriesOf(distribRelease)
	if !ok {
		probe.State = releaseStateUnknown
		probe.Reason = "unstable_release"
		return probe
	}
	probe.Series = series
	if !newestOK {
		probe.State = releaseStateUnknown
		probe.Reason = "offline"
		return probe
	}
	probe.Newest = newest
	if seriesLess(series, newest) {
		probe.State = releaseStateEOL
		return probe
	}
	probe.State = releaseStateSupported
	return probe
}

// --- reading the router and the network ------------------------------------

// distribField reads one DISTRIB_* value, empty when the file or the key is
// missing. The quoting is shell, so the quotes come off.
func distribField(key string) string {
	data, err := os.ReadFile(openwrtReleasePath)
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(data), "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), key+"="); ok {
			return strings.Trim(v, "'\"")
		}
	}
	return ""
}

var readDistribRelease = func() string {
	return distribField("DISTRIB_RELEASE")
}

var releaseIndexFetch = func(ctx context.Context) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, openwrtReleasesURL, nil)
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
		return "", fmt.Errorf("releases index: %s", resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	return string(body), nil
}

// The index changes a few times a year; the router should not ask upstream on
// every panel load. A day is plenty, and a failed fetch keeps the last good
// answer instead of flipping to "unknown" on a network blip.
const releaseSupportTTL = 24 * time.Hour

var (
	releaseCacheMu   sync.Mutex
	releaseCacheAt   time.Time
	releaseCacheBody string
)

func cachedReleaseIndex(ctx context.Context) (string, bool) {
	releaseCacheMu.Lock()
	defer releaseCacheMu.Unlock()
	if releaseCacheBody != "" && time.Since(releaseCacheAt) < releaseSupportTTL {
		return releaseCacheBody, true
	}
	body, err := releaseIndexFetch(ctx)
	if err != nil {
		// A stale answer is better than none: say "unknown" only when there
		// was never a good read.
		return releaseCacheBody, releaseCacheBody != ""
	}
	releaseCacheBody = body
	releaseCacheAt = time.Now()
	return body, true
}

// ProbeReleaseSupport assembles the answer.
func ProbeReleaseSupport(ctx context.Context) ReleaseSupportProbe {
	distrib := readDistribRelease()
	index, ok := cachedReleaseIndex(ctx)
	newest, newestOK := "", false
	if ok {
		newest, newestOK = newestSeriesFrom(index)
	}
	probe := releaseSupportFor(distrib, newest, newestOK)
	if ok && newestOK {
		probe.Checked = time.Now().UTC().Format(time.RFC3339)
	}
	return probe
}
