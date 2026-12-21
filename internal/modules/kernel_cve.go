package modules

import (
	"regexp"
	"strconv"
	"strings"
)

// Kernel CVE watch (#1042). The panel already reads what the router runs; this
// compares the running kernel against the fixed versions of the CVEs we know
// about, so a router that is exposed can say so instead of waiting for a
// forum post.
//
// The table is deliberately small and explicit: one entry per CVE, with the
// fixed version of each maintained branch. Adding a CVE is a line here plus
// its test fixture. Nothing is fetched from the internet.
type kernelCVE struct {
	ID string
	// Fixed maps a kernel branch ("6.12") to the first version that carries
	// the fix.
	Fixed map[string]string
	// Why is one line for the panel: what the flaw allows.
	Why string
}

var kernelCVEs = []kernelCVE{
	{
		ID: "CVE-2026-139281",
		Fixed: map[string]string{
			"5.10": "5.10.275",
			"5.15": "5.15.226",
			"6.1":  "6.1.193",
			"6.6":  "6.6.163",
			"6.12": "6.12.119",
			"6.18": "6.18.65",
			"7.3":  "7.3.6",
		},
		Why: "an IPv6 fragment can bypass stateful firewall rules (conntrack reassembly)",
	},
}

// KernelCVEFinding is one warning for the panel.
type KernelCVEFinding struct {
	ID      string `json:"id"`
	Kernel  string `json:"kernel"`
	Branch  string `json:"branch"`
	FixedIn string `json:"fixed_in,omitempty"`
	What    string `json:"what"`
	// Updatable is false when the branch in use is not maintained in the
	// table: the panel can only say "unknown", not "safe".
	Updatable bool `json:"updatable"`
	// FixedRelease is the OpenWrt release that ships a kernel carrying this
	// fix for this device's target, empty when it could not be established
	// (#1432). A kernel version is a fact about upstream; this is the thing
	// the operator can actually install.
	FixedRelease string `json:"fixed_release,omitempty"`
}

// KernelCVEProbe is the API view.
type KernelCVEProbe struct {
	Kernel   string             `json:"kernel"`
	Findings []KernelCVEFinding `json:"findings"`
	// State is "exposed" | "clear" | "unknown", and exists because an empty
	// Findings list means two opposite things: a kernel the table tracks and
	// finds patched, or a kernel string nothing could be read from. The card
	// has to tell those apart, and the rule from KernelCVEFinding.Updatable
	// applies to the whole answer: when it cannot be told, it is "unknown",
	// never "clear" (#1426).
	State string `json:"state"`
	// FixRelease is the newest OpenWrt release upstream, examined for this
	// device's target, and FixKernel the kernel it ships. Both empty unless
	// the lookup ran and succeeded (#1432).
	FixRelease string `json:"fix_release,omitempty"`
	FixKernel  string `json:"fix_kernel,omitempty"`
	// FixState is "named" | "not_yet" | "no_newer" | "unknown", and is empty
	// when the kernel is not exposed, because then there is nothing to look
	// up and no read is made.
	FixState string `json:"fix_state,omitempty"`
}

// The three honest answers. Named here so the panel's catalogue keys and the
// server agree on the spelling.
const (
	KernelCVEExposed = "exposed"
	KernelCVEClear   = "clear"
	KernelCVEUnknown = "unknown"
)

var reKernelVersion = regexp.MustCompile(`^(\d+)\.(\d+)(?:\.(\d+))?`)

// parseKernelVersion turns "6.12.112" into its three numbers. A suffix
// ("-cachyos", "-r1") is ignored: only the upstream version decides whether a
// fix is in.
func parseKernelVersion(v string) ([3]int, bool) {
	m := reKernelVersion.FindStringSubmatch(strings.TrimSpace(v))
	if m == nil {
		return [3]int{}, false
	}
	var out [3]int
	for i := 0; i < 3; i++ {
		if m[i+1] == "" {
			continue
		}
		n, err := strconv.Atoi(m[i+1])
		if err != nil {
			return [3]int{}, false
		}
		out[i] = n
	}
	return out, true
}

// versionLess compares two parsed versions.
func versionLess(a, b [3]int) bool {
	for i := 0; i < 3; i++ {
		if a[i] != b[i] {
			return a[i] < b[i]
		}
	}
	return false
}

// kernelBranch returns "major.minor" of a parsed version.
func kernelBranch(v [3]int) string {
	return strconv.Itoa(v[0]) + "." + strconv.Itoa(v[1])
}

// cveFindingsFor is the pure part: given a kernel string, what the table says.
func cveFindingsFor(kernel string) KernelCVEProbe {
	probe := KernelCVEProbe{Kernel: strings.TrimSpace(kernel), Findings: []KernelCVEFinding{}, State: KernelCVEUnknown}
	version, ok := parseKernelVersion(kernel)
	if !ok {
		// Nothing readable in the version string: no findings, and that is
		// not the same as being safe.
		return probe
	}
	branch := kernelBranch(version)
	for _, cve := range kernelCVEs {
		fixed, tracked := cve.Fixed[branch]
		finding := KernelCVEFinding{ID: cve.ID, Kernel: probe.Kernel, Branch: branch, What: cve.Why}
		if !tracked {
			probe.Findings = append(probe.Findings, finding)
			continue
		}
		finding.FixedIn = fixed
		finding.Updatable = true
		fixedVersion, ok := parseKernelVersion(fixed)
		if !ok {
			probe.Findings = append(probe.Findings, finding)
			continue
		}
		if versionLess(version, fixedVersion) {
			probe.Findings = append(probe.Findings, finding)
		}
	}
	// The branch was understood, so "clear" is now sayable. An actionable
	// finding outranks an untracked one: a router that is exposed to one CVE
	// and cannot be judged on another has something to do about the first.
	probe.State = KernelCVEClear
	for _, f := range probe.Findings {
		if f.Updatable {
			probe.State = KernelCVEExposed
			break
		}
		probe.State = KernelCVEUnknown
	}
	return probe
}

// ProbeKernelCVE reads the running kernel and returns the findings. A router
// whose kernel is not in the table gets a finding with Updatable=false: that
// is "we cannot tell", which is the honest answer.
func ProbeKernelCVE() KernelCVEProbe {
	out, err := deadlineOutput("uname", "-r")
	if err != nil {
		// uname did not answer: the panel knows nothing, and says so.
		return KernelCVEProbe{Findings: []KernelCVEFinding{}, State: KernelCVEUnknown}
	}
	return cveFindingsFor(string(out))
}
