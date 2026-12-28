package modules

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Did the router come back healthy from a firmware upgrade? (#1437)
//
// The scheduler used to consider the job done the moment owut started: it
// wrote "applied 25.12.7" and nothing ever looked again. A gateway that
// reboots at 04:00 into a live panel and a dead WAN is a silent outage until
// somebody wakes up.
//
// So a flash now leaves a trail. Before it starts, a snapshot of what the
// router looked like goes to /etc/netgrip/, which the package postinst lists
// in /etc/sysupgrade.conf and therefore survives the flash. On the next boot
// the panel reads it back, waits for the box to settle and measures.
//
// What this deliberately does NOT do is roll the image back on its own.
// Every automatic path out of a bad flash is worse than the hole it climbs
// out of: re-flashing the previous image needs a download at the exact
// moment the WAN is down, keeping a local copy needs overlay space that
// small boards do not have, and an unattended flash is the one operation
// that bricks routers. Restoring the configuration does not help either,
// since a sysupgrade preserves it and it is therefore almost never the
// culprit. The honest contract is: measure, repair what can be repaired
// locally and safely, and tell a human everything else.
type sysUpdateHealthPaths struct{ preflight, health string }

var sysUpdateHealthFiles = sysUpdateHealthPaths{
	preflight: "/etc/netgrip/sysupdate-preflight.json",
	health:    "/etc/netgrip/sysupdate-health.json",
}

// SysUpdatePreflight is the snapshot taken immediately before the flash. It
// is the only thing the post-boot check can compare against: once the image
// is replaced there is no other record of what used to be installed.
type SysUpdatePreflight struct {
	At          int64  `json:"at"`
	VersionFrom string `json:"versionFrom"`
	VersionTo   string `json:"versionTo"`
	// Release is DISTRIB_RELEASE as it read before the flash, which is how
	// the next boot tells "the image changed" from "netgrip just restarted".
	// It never moves between SNAPSHOT builds: there the revision inside
	// VersionFrom decides.
	Release string `json:"release"`
	Kernel  string `json:"kernel,omitempty"`
	// Packages are the installed package names. Names only: versions change
	// in a release upgrade by design, a package vanishing is the finding.
	Packages []string `json:"packages"`
	// EnabledServices are the init scripts enabled at boot, read from the
	// S-links. A service that comes back disabled keeps running from the
	// preserved link and only disappears at the following reboot, which is
	// the kind of trap that surfaces weeks later.
	EnabledServices []string `json:"enabledServices"`
	WAN             bool     `json:"wan"`
	// Unattended marks a flash started by the scheduler with nobody
	// watching, which is the case this exists for.
	Unattended bool `json:"unattended"`
}

// SysUpdateHealth is the verdict after the box came back.
type SysUpdateHealth struct {
	At          int64  `json:"at"`
	VersionFrom string `json:"versionFrom"`
	VersionTo   string `json:"versionTo"`
	Release     string `json:"release"`
	Unattended  bool   `json:"unattended"`
	// OK is the blocking verdict: see sysUpdateBlockingOK.
	OK bool `json:"ok"`
	// WAN is the uplink up with an address, through the same probe the
	// confirm window uses.
	WAN     bool   `json:"wan"`
	Gateway string `json:"gateway,omitempty"`
	// DNS is a public name resolving through whatever resolver the router
	// is configured to use.
	DNS bool `json:"dns"`
	// Outbound is how many of the probed targets answered. Reported, never
	// blocking: an ISP that drops ICMP is a policy, not a broken line, and
	// treating silence as failure is the mistake #1368 had to undo.
	Outbound   int `json:"outbound"`
	OutboundOf int `json:"outboundOf"`
	// DHCP is dnsmasq still serving the LAN, when the router runs it.
	DHCP bool `json:"dhcp"`
	// WaitedSeconds is how long the checks took to settle, which is the
	// difference between "came back instantly" and "took three minutes of
	// PPPoE retries" even though both end up green.
	WaitedSeconds int `json:"waitedSeconds"`
	// MissingPackages were installed before the flash and are not now. The
	// ethtool-full case from the issue: ASU does not put back what was not
	// part of the imagebuilder request.
	MissingPackages []string `json:"missingPackages,omitempty"`
	// ReenabledServices came back disabled and were switched back on, which
	// is the one repair that is safe to do unattended: it restores the state
	// the router already had instead of inventing one.
	ReenabledServices []string `json:"reenabledServices,omitempty"`
	// StillDisabled came back disabled and could not be re-enabled.
	StillDisabled []string `json:"stillDisabled,omitempty"`
}

// Clean reports whether the upgrade left nothing at all to look at. Used for
// the notification: a clean run is worth one quiet line, anything else is
// worth waking up for.
func (h SysUpdateHealth) Clean() bool {
	return h.OK && len(h.MissingPackages) == 0 && len(h.ReenabledServices) == 0 && len(h.StillDisabled) == 0
}

// Seams. The post-boot check runs once, on a router, right after a reboot:
// without these there is no way to test it anywhere else.
var (
	healthInstalled   = installedSet
	healthEnabledSvcs = enabledServiceNames
	healthWANLink     = ProbeWANLink
	healthDNSResolves = dnsResolves
	healthPingOnce    = pingOnce
	healthEnableSvc   = enableInitService
	healthServiceRuns = initServiceRunning
	healthRelease     = func() string { return readDistribRelease() }
	healthRevision    = func() string { return distribField("DISTRIB_REVISION") }
	healthKernel      = kernelReleaseString
	healthNotify      = notifyAll
	healthNow         = time.Now
	healthSleep       = time.Sleep
)

// The grace period exists because a router is not done booting when procd
// says it is: PPPoE negotiates, a DHCP client waits for a lease and the
// clock is wrong until NTP lands. Declaring the WAN dead two seconds after
// boot would fail every upgrade.
var (
	sysUpdateHealthGrace = 4 * time.Minute
	sysUpdateHealthStep  = 10 * time.Second
	// A name, not an address: this has to exercise the resolver.
	sysUpdateHealthDNSName = "one.one.one.one"
	// Two operators, so one outage does not read as "no Internet".
	sysUpdateHealthTargets = []string{"1.1.1.1", "9.9.9.9"}
)

// rcDDirVar is a var so the parser can be tested without /etc/rc.d.
var rcDDirVar = "/etc/rc.d"

// enabledServiceNames reads the services enabled at boot from the S-links in
// /etc/rc.d. Cheap, and it survives the flash as part of the rootfs, which
// is exactly why comparing it catches a service that came back off.
func enabledServiceNames() []string {
	entries, err := os.ReadDir(rcDDirVar)
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range entries {
		name := e.Name()
		if len(name) < 3 || name[0] != 'S' {
			continue
		}
		// S99netgrip -> netgrip: skip the priority digits.
		i := 1
		for i < len(name) && name[i] >= '0' && name[i] <= '9' {
			i++
		}
		if i == 1 || i >= len(name) {
			continue
		}
		names = append(names, name[i:])
	}
	sort.Strings(names)
	return names
}

func enableInitService(name string) error {
	path := filepath.Join("/etc/init.d", name)
	if _, err := os.Stat(path); err != nil {
		return fmt.Errorf("no init script: %w", err)
	}
	return runProbe(path, "enable")
}

func initServiceRunning(name string) bool {
	return runProbe(filepath.Join("/etc/init.d", name), "running") == nil
}

func kernelReleaseString() string {
	out, err := deadlineOutput("uname", "-r")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// WriteSysUpdatePreflight records the router as it is right now, just before
// the flash. Failing to write it must never stop an upgrade the user asked
// for, so the caller logs and carries on.
func WriteSysUpdatePreflight(versionFrom, versionTo string, unattended bool) error {
	link := healthWANLink()
	pre := SysUpdatePreflight{
		At:              healthNow().Unix(),
		VersionFrom:     versionFrom,
		VersionTo:       versionTo,
		Release:         healthRelease(),
		Kernel:          healthKernel(),
		Packages:        sortedKeys(healthInstalled()),
		EnabledServices: healthEnabledSvcs(),
		WAN:             link.Healthy(),
		Unattended:      unattended,
	}
	data, err := json.Marshal(pre)
	if err != nil {
		return err
	}
	return os.WriteFile(sysUpdateHealthFiles.preflight, data, 0o600)
}

func readSysUpdatePreflight() (*SysUpdatePreflight, error) {
	data, err := os.ReadFile(sysUpdateHealthFiles.preflight)
	if err != nil {
		return nil, err
	}
	var pre SysUpdatePreflight
	if err := json.Unmarshal(data, &pre); err != nil {
		return nil, err
	}
	return &pre, nil
}

// SysUpdateHealthOf is the API view: the last post-upgrade verdict, or nil
// when this router has never been upgraded by the panel.
func SysUpdateHealthOf() *SysUpdateHealth {
	data, err := os.ReadFile(sysUpdateHealthFiles.health)
	if err != nil {
		return nil
	}
	var h SysUpdateHealth
	if err := json.Unmarshal(data, &h); err != nil {
		return nil
	}
	return &h
}

// sysUpdateBlockingOK is what counts as "the upgrade worked".
//
// The uplink carrying an address and a name resolving through it. Outbound
// pings are measured and reported but do not decide, for the reason #1368
// burned in: a silent target is not evidence of a broken line, and acting on
// that mistake is how a working router gets declared broken.
func sysUpdateBlockingOK(wan, dns bool) bool { return wan && dns }

// reBuildRevision is a revision the way OpenWrt's getver.sh prints it:
// r28100-abcdef0123, or r28100+3-abcdef0123 for a tree with local commits.
var reBuildRevision = regexp.MustCompile(`^r\d+(\+\d+)?-[0-9a-f]+$`)

// snapshotRevisionChanged reports whether an unchanged release still hides
// a new image, which only a SNAPSHOT build can do (#1669): its release reads
// "SNAPSHOT" before and after every upgrade, so comparing it called each
// flash a restart and the check never ran there.
//
// The revision does move, and the preflight already holds the old one inside
// the version owut printed: "SNAPSHOT r28100-abcdef0123 (kernel 6.12.100)".
// running is DISTRIB_REVISION now. The answer is yes only on evidence, both
// sides carrying a revision and the two being different. They are compared
// whole: r28100-abc is a substring of r28100-abcdef0123 and still another
// build. A preflight without a version, a version without a revision and a
// revision in any other shape all answer no, which leaves the release
// deciding exactly as it does for a stable one.
func snapshotRevisionChanged(release, versionFrom, running string) bool {
	if !strings.Contains(release, "SNAPSHOT") || !reBuildRevision.MatchString(running) {
		return false
	}
	for _, field := range strings.Fields(coreVersion(versionFrom)) {
		if reBuildRevision.MatchString(field) {
			return field != running
		}
	}
	return false
}

// VerifySysUpdate runs the post-boot check when a preflight snapshot is
// waiting. It blocks, so callers start it in a goroutine; it returns the
// verdict for the tests.
func VerifySysUpdate() *SysUpdateHealth {
	pre, err := readSysUpdatePreflight()
	if err != nil {
		return nil // nothing was flashed, or nothing survived
	}
	// The snapshot is consumed whatever happens next. Leaving it behind
	// would re-run the check on every restart and notify again each time.
	defer os.Remove(sysUpdateHealthFiles.preflight)

	release := healthRelease()
	if release != "" && pre.Release != "" && release == pre.Release &&
		!snapshotRevisionChanged(release, pre.VersionFrom, healthRevision()) {
		// Same image as before the attempt: owut never got to flash, or
		// netgrip simply restarted. There is no upgrade to judge, and
		// reporting a failure here would be a lie.
		return nil
	}

	h := SysUpdateHealth{
		At:          healthNow().Unix(),
		VersionFrom: pre.VersionFrom,
		VersionTo:   pre.VersionTo,
		Release:     release,
		Unattended:  pre.Unattended,
		OutboundOf:  len(sysUpdateHealthTargets),
	}

	// Staged: ask, and keep asking until the box settles or the grace
	// period runs out. The first all-green answer wins.
	start := healthNow()
	deadline := start.Add(sysUpdateHealthGrace)
	for {
		link := healthWANLink()
		h.WAN, h.Gateway = link.Healthy(), link.Gateway
		h.DNS = healthDNSResolves(sysUpdateHealthDNSName)
		if sysUpdateBlockingOK(h.WAN, h.DNS) || !healthNow().Before(deadline) {
			break
		}
		healthSleep(sysUpdateHealthStep)
	}
	h.WaitedSeconds = int(healthNow().Sub(start).Seconds())
	h.OK = sysUpdateBlockingOK(h.WAN, h.DNS)

	h.Outbound = 0
	for _, t := range sysUpdateHealthTargets {
		if healthPingOnce(t) {
			h.Outbound++
		}
	}
	h.DHCP = healthServiceRuns("dnsmasq")

	// Non-blocking findings: what the flash took away without saying so.
	now := healthInstalled()
	for _, p := range pre.Packages {
		if !now[p] {
			h.MissingPackages = append(h.MissingPackages, p)
		}
	}
	enabled := map[string]bool{}
	for _, s := range healthEnabledSvcs() {
		enabled[s] = true
	}
	for _, s := range pre.EnabledServices {
		if enabled[s] {
			continue
		}
		if err := healthEnableSvc(s); err != nil {
			h.StillDisabled = append(h.StillDisabled, s)
			continue
		}
		h.ReenabledServices = append(h.ReenabledServices, s)
	}

	if data, err := json.Marshal(h); err == nil {
		_ = os.WriteFile(sysUpdateHealthFiles.health, data, 0o600)
	}
	notifySysUpdateHealth(h)
	return &h
}

// notifySysUpdateHealth sends one message. A broken uplink is urgent by
// definition: it is the thing nobody is watching at 04:00.
func notifySysUpdateHealth(h SysUpdateHealth) {
	title := "System update verified"
	if !h.OK {
		title = "System update left the router unhealthy"
	}
	healthNotify(title, sysUpdateHealthSummary(h), sysUpdateHealthSummary(h), !h.OK)
}

// sysUpdateHealthSummary is the line a person reads on their phone. It
// carries the measurements, not a bare pass/fail: "no Internet" and "no
// Internet, uplink up with an address but DNS failing" are different
// mornings.
func sysUpdateHealthSummary(h SysUpdateHealth) string {
	var b strings.Builder
	to := h.Release
	// A SNAPSHOT release is the same word before and after every upgrade:
	// the revision inside VersionTo is what names the build that came back
	// (#1681).
	if to == "" || (strings.Contains(to, "SNAPSHOT") && h.VersionTo != "") {
		to = h.VersionTo
	}
	if h.OK {
		fmt.Fprintf(&b, "Upgraded to %s and the router came back healthy", to)
	} else {
		fmt.Fprintf(&b, "Upgraded to %s and the router did NOT come back healthy", to)
	}
	if h.WaitedSeconds > 0 {
		fmt.Fprintf(&b, " after %ds", h.WaitedSeconds)
	}
	b.WriteString(".")

	fmt.Fprintf(&b, " Uplink %s", yesNo(h.WAN, "up with an address", "down or without an address"))
	if h.WAN && h.Gateway != "" {
		fmt.Fprintf(&b, " via %s", h.Gateway)
	}
	fmt.Fprintf(&b, ", DNS %s", yesNo(h.DNS, "resolving", "not resolving"))
	fmt.Fprintf(&b, ", %d/%d outbound targets answered.", h.Outbound, h.OutboundOf)

	if len(h.MissingPackages) > 0 {
		fmt.Fprintf(&b, " Packages lost in the flash: %s.", strings.Join(h.MissingPackages, ", "))
	}
	if len(h.ReenabledServices) > 0 {
		fmt.Fprintf(&b, " Came back disabled and switched back on: %s.", strings.Join(h.ReenabledServices, ", "))
	}
	if len(h.StillDisabled) > 0 {
		fmt.Fprintf(&b, " Came back disabled and could not be re-enabled: %s.", strings.Join(h.StillDisabled, ", "))
	}
	return b.String()
}

func yesNo(b bool, yes, no string) string {
	if b {
		return yes
	}
	return no
}

// StartSysUpdateVerification runs the post-boot check in the background, if
// there is one waiting. Called once at startup.
func StartSysUpdateVerification() {
	go func() {
		defer func() {
			if r := recover(); r != nil {
				log.Printf("netgrip: post-upgrade verification recovered: %v", r)
			}
		}()
		if h := VerifySysUpdate(); h != nil {
			log.Printf("netgrip: post-upgrade check: %s", sysUpdateHealthSummary(*h))
		}
	}()
}
