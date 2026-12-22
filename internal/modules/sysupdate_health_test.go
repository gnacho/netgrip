package modules

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// notice is one captured notification.
type notice struct {
	title  string
	text   string
	urgent bool
}

// healthHarness points every seam at memory and returns the captured
// notifications. The post-boot check runs once, on a router, right after a
// reboot: without this there is nowhere to test it.
type healthHarness struct {
	t         *testing.T
	dir       string
	notices   []notice
	clock     time.Time
	slept     time.Duration
	wanSeq    []WANLink
	wanCalls  int
	dnsSeq    []bool
	dnsCalls  int
	installed map[string]bool
	enabled   []string
	enableErr map[string]bool
	enabled2  []string // services passed to enable
	pings     map[string]bool
	dnsmasq   bool
}

func newHealthHarness(t *testing.T) *healthHarness {
	t.Helper()
	h := &healthHarness{
		t:         t,
		dir:       t.TempDir(),
		clock:     time.Unix(1_800_000_000, 0),
		installed: map[string]bool{},
		enableErr: map[string]bool{},
		pings:     map[string]bool{},
	}

	oldFiles := sysUpdateHealthFiles
	sysUpdateHealthFiles = sysUpdateHealthPaths{
		preflight: filepath.Join(h.dir, "preflight.json"),
		health:    filepath.Join(h.dir, "health.json"),
	}
	oldInstalled, oldEnabled, oldWAN := healthInstalled, healthEnabledSvcs, healthWANLink
	oldDNS, oldPing, oldEnable := healthDNSResolves, healthPingOnce, healthEnableSvc
	oldRuns, oldRelease, oldKernel := healthServiceRuns, healthRelease, healthKernel
	oldNotify, oldNow, oldSleep := healthNotify, healthNow, healthSleep
	oldGrace, oldStep := sysUpdateHealthGrace, sysUpdateHealthStep

	healthInstalled = func() map[string]bool { return h.installed }
	healthEnabledSvcs = func() []string { return h.enabled }
	healthWANLink = func() WANLink {
		link := WANLink{}
		if h.wanCalls < len(h.wanSeq) {
			link = h.wanSeq[h.wanCalls]
		} else if len(h.wanSeq) > 0 {
			link = h.wanSeq[len(h.wanSeq)-1]
		}
		h.wanCalls++
		return link
	}
	healthDNSResolves = func(string) bool {
		ok := false
		if h.dnsCalls < len(h.dnsSeq) {
			ok = h.dnsSeq[h.dnsCalls]
		} else if len(h.dnsSeq) > 0 {
			ok = h.dnsSeq[len(h.dnsSeq)-1]
		}
		h.dnsCalls++
		return ok
	}
	healthPingOnce = func(target string) bool { return h.pings[target] }
	healthEnableSvc = func(name string) error {
		h.enabled2 = append(h.enabled2, name)
		if h.enableErr[name] {
			return os.ErrPermission
		}
		return nil
	}
	healthServiceRuns = func(string) bool { return h.dnsmasq }
	healthKernel = func() string { return "6.12.122" }
	healthNotify = func(title, _, ntfyText string, urgent bool) {
		h.notices = append(h.notices, notice{title: title, text: ntfyText, urgent: urgent})
	}
	healthNow = func() time.Time { return h.clock }
	healthSleep = func(d time.Duration) { h.slept += d; h.clock = h.clock.Add(d) }

	t.Cleanup(func() {
		sysUpdateHealthFiles = oldFiles
		healthInstalled, healthEnabledSvcs, healthWANLink = oldInstalled, oldEnabled, oldWAN
		healthDNSResolves, healthPingOnce, healthEnableSvc = oldDNS, oldPing, oldEnable
		healthServiceRuns, healthRelease, healthKernel = oldRuns, oldRelease, oldKernel
		healthNotify, healthNow, healthSleep = oldNotify, oldNow, oldSleep
		sysUpdateHealthGrace, sysUpdateHealthStep = oldGrace, oldStep
	})
	return h
}

// setRelease fixes what the router reports as its running image.
func (h *healthHarness) setRelease(v string) {
	healthRelease = func() string { return v }
}

// writePreflight drops a snapshot as StartUpgrade would have.
func (h *healthHarness) writePreflight(pre SysUpdatePreflight) {
	h.t.Helper()
	data, err := json.Marshal(pre)
	if err != nil {
		h.t.Fatal(err)
	}
	if err := os.WriteFile(sysUpdateHealthFiles.preflight, data, 0o600); err != nil {
		h.t.Fatal(err)
	}
}

func TestEnabledServiceNames(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"S99netgrip", "S19dnsmasq", "K10netgrip", "README", "S", "S42"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	old := rcDDirVar
	rcDDirVar = dir
	t.Cleanup(func() { rcDDirVar = old })

	got := enabledServiceNames()
	want := []string{"dnsmasq", "netgrip"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("enabled services = %v, want %v (K-links, plain files and digit-only names are not services)", got, want)
	}
}

func TestWriteSysUpdatePreflight(t *testing.T) {
	h := newHealthHarness(t)
	h.setRelease("25.12.6")
	h.installed = map[string]bool{"ethtool-full": true, "netgrip": true}
	h.enabled = []string{"netgrip"}
	h.wanSeq = []WANLink{{Up: true, Gateway: "10.0.0.1"}}

	if err := WriteSysUpdatePreflight("25.12.6", "25.12.7", true); err != nil {
		t.Fatal(err)
	}
	pre, err := readSysUpdatePreflight()
	if err != nil {
		t.Fatal(err)
	}
	if pre.Release != "25.12.6" || pre.VersionTo != "25.12.7" || !pre.Unattended || !pre.WAN {
		t.Fatalf("preflight did not record the run: %+v", pre)
	}
	if strings.Join(pre.Packages, ",") != "ethtool-full,netgrip" {
		t.Fatalf("packages = %v, want them sorted and complete", pre.Packages)
	}
	if pre.Kernel != "6.12.122" {
		t.Fatalf("kernel = %q", pre.Kernel)
	}
}

// The snapshot is only a promise of a check. If the image never changed,
// nothing was flashed and there is nothing to judge: reporting a failure
// there would be inventing an outage.
func TestVerifySkipsWhenTheImageDidNotChange(t *testing.T) {
	h := newHealthHarness(t)
	h.setRelease("25.12.6")
	h.writePreflight(SysUpdatePreflight{Release: "25.12.6", VersionTo: "25.12.7"})

	if got := VerifySysUpdate(); got != nil {
		t.Fatalf("verdict = %+v, want none when the release is unchanged", got)
	}
	if len(h.notices) != 0 {
		t.Fatalf("notified %d times about an upgrade that never happened", len(h.notices))
	}
	if _, err := os.Stat(sysUpdateHealthFiles.preflight); !os.IsNotExist(err) {
		t.Fatal("the snapshot must be consumed, or every restart re-runs the check")
	}
}

func TestVerifyWithoutSnapshotDoesNothing(t *testing.T) {
	h := newHealthHarness(t)
	h.setRelease("25.12.7")
	if got := VerifySysUpdate(); got != nil {
		t.Fatalf("verdict = %+v, want none without a snapshot", got)
	}
	if len(h.notices) != 0 {
		t.Fatal("a router that was never upgraded must stay quiet")
	}
}

func TestVerifyHealthyUpgrade(t *testing.T) {
	h := newHealthHarness(t)
	h.setRelease("25.12.7")
	h.wanSeq = []WANLink{{Up: true, Gateway: "10.0.0.1"}}
	h.dnsSeq = []bool{true}
	h.pings = map[string]bool{"1.1.1.1": true, "9.9.9.9": true}
	h.dnsmasq = true
	h.installed = map[string]bool{"netgrip": true}
	h.enabled = []string{"netgrip"}
	h.writePreflight(SysUpdatePreflight{
		Release: "25.12.6", VersionFrom: "25.12.6", VersionTo: "25.12.7",
		Packages: []string{"netgrip"}, EnabledServices: []string{"netgrip"}, Unattended: true,
	})

	got := VerifySysUpdate()
	if got == nil || !got.OK {
		t.Fatalf("verdict = %+v, want a healthy one", got)
	}
	if !got.Clean() {
		t.Fatalf("verdict should be clean: %+v", got)
	}
	if got.Outbound != 2 || got.OutboundOf != 2 || !got.DHCP {
		t.Fatalf("measurements lost: %+v", got)
	}
	if len(h.notices) != 1 || h.notices[0].urgent {
		t.Fatalf("notices = %+v, want exactly one and not urgent", h.notices)
	}
	// The verdict has to outlive the process: the card reads it later.
	if stored := SysUpdateHealthOf(); stored == nil || !stored.OK {
		t.Fatalf("stored verdict = %+v", stored)
	}
}

// The case the issue exists for: the panel is up, the WAN is not, and it is
// four in the morning.
func TestVerifyFailsWhenTheUplinkNeverComesBack(t *testing.T) {
	h := newHealthHarness(t)
	h.setRelease("25.12.7")
	h.wanSeq = []WANLink{{Up: false}}
	h.dnsSeq = []bool{false}
	h.writePreflight(SysUpdatePreflight{Release: "25.12.6", VersionTo: "25.12.7", Unattended: true})

	got := VerifySysUpdate()
	if got == nil || got.OK || got.WAN {
		t.Fatalf("verdict = %+v, want a failure", got)
	}
	if got.WaitedSeconds < int(sysUpdateHealthGrace.Seconds()) {
		t.Fatalf("waited %ds, want the full grace period before giving up", got.WaitedSeconds)
	}
	if len(h.notices) != 1 || !h.notices[0].urgent {
		t.Fatalf("notices = %+v, want one urgent notification", h.notices)
	}
	if !strings.Contains(h.notices[0].text, "did NOT come back healthy") {
		t.Fatalf("notification does not say what happened: %q", h.notices[0].text)
	}
}

// A link that takes a couple of PPPoE retries is a normal boot, not a
// failure. The check has to wait for it instead of judging the first read.
func TestVerifyWaitsForASlowUplink(t *testing.T) {
	h := newHealthHarness(t)
	h.setRelease("25.12.7")
	h.wanSeq = []WANLink{{Up: false}, {Up: false}, {Up: true, Gateway: "10.0.0.1"}}
	h.dnsSeq = []bool{false, false, true}
	h.writePreflight(SysUpdatePreflight{Release: "25.12.6", VersionTo: "25.12.7"})

	got := VerifySysUpdate()
	if got == nil || !got.OK {
		t.Fatalf("verdict = %+v, want it to settle green", got)
	}
	if got.WaitedSeconds != int(2*sysUpdateHealthStep.Seconds()) {
		t.Fatalf("waited %ds, want two steps", got.WaitedSeconds)
	}
	if got.Gateway != "10.0.0.1" {
		t.Fatalf("gateway = %q, want the one from the read that passed", got.Gateway)
	}
}

// An uplink with an address and no resolution is the quietest kind of
// outage: every light is green and nothing loads. Both checks block, so
// neither one can carry the verdict on its own.
func TestUplinkUpWithoutDNSIsNotHealthy(t *testing.T) {
	h := newHealthHarness(t)
	h.setRelease("25.12.7")
	h.wanSeq = []WANLink{{Up: true, Gateway: "10.0.0.1"}}
	h.dnsSeq = []bool{false}
	h.pings = map[string]bool{"1.1.1.1": true}
	h.writePreflight(SysUpdatePreflight{Release: "25.12.6", VersionTo: "25.12.7", Unattended: true})

	got := VerifySysUpdate()
	if got == nil || got.OK {
		t.Fatalf("verdict = %+v, want a failure: an address is not the Internet", got)
	}
	if !got.WAN || got.DNS {
		t.Fatalf("measurements = %+v, want the uplink green and DNS red", got)
	}
	if len(h.notices) != 1 || !h.notices[0].urgent {
		t.Fatalf("notices = %+v, want one urgent notification", h.notices)
	}
	if !strings.Contains(h.notices[0].text, "DNS not resolving") {
		t.Fatalf("the notification must name the half that failed: %q", h.notices[0].text)
	}
}

// And the mirror case, so neither check can be dropped without a test
// noticing: resolution through a cached answer while the link is down.
func TestDNSWithoutAnUplinkIsNotHealthy(t *testing.T) {
	h := newHealthHarness(t)
	h.setRelease("25.12.7")
	h.wanSeq = []WANLink{{Up: false}}
	h.dnsSeq = []bool{true}
	h.writePreflight(SysUpdatePreflight{Release: "25.12.6", VersionTo: "25.12.7"})

	got := VerifySysUpdate()
	if got == nil || got.OK {
		t.Fatalf("verdict = %+v, want a failure: a resolver answering locally proves nothing", got)
	}
	if got.WAN || !got.DNS {
		t.Fatalf("measurements = %+v, want the uplink red and DNS green", got)
	}
}

// #1368 in a new place: plenty of ISPs drop ICMP, so a silent target is not
// evidence of a broken line and must not fail the upgrade.
func TestOutboundSilenceDoesNotFailTheUpgrade(t *testing.T) {
	h := newHealthHarness(t)
	h.setRelease("25.12.7")
	h.wanSeq = []WANLink{{Up: true, Gateway: "10.0.0.1"}}
	h.dnsSeq = []bool{true}
	h.pings = map[string]bool{} // everything silent
	h.writePreflight(SysUpdatePreflight{Release: "25.12.6", VersionTo: "25.12.7"})

	got := VerifySysUpdate()
	if got == nil || !got.OK {
		t.Fatalf("verdict = %+v, want OK: ICMP policy is not a broken uplink", got)
	}
	if got.Outbound != 0 {
		t.Fatalf("outbound = %d, want the measurement kept even though it does not block", got.Outbound)
	}
	if !strings.Contains(sysUpdateHealthSummary(*got), "0/2 outbound targets answered") {
		t.Fatalf("summary hides the measurement: %q", sysUpdateHealthSummary(*got))
	}
}

// The ethtool-full case from the issue: ASU does not put back a package that
// was not part of the imagebuilder request, and nothing said so.
func TestVerifyReportsPackagesLostInTheFlash(t *testing.T) {
	h := newHealthHarness(t)
	h.setRelease("25.12.7")
	h.wanSeq = []WANLink{{Up: true}}
	h.dnsSeq = []bool{true}
	h.installed = map[string]bool{"netgrip": true}
	h.writePreflight(SysUpdatePreflight{
		Release: "25.12.6", VersionTo: "25.12.7",
		Packages: []string{"ethtool-full", "netgrip", "tcpdump"},
	})

	got := VerifySysUpdate()
	if got == nil {
		t.Fatal("no verdict")
	}
	if strings.Join(got.MissingPackages, ",") != "ethtool-full,tcpdump" {
		t.Fatalf("missing = %v", got.MissingPackages)
	}
	if got.Clean() {
		t.Fatal("an upgrade that dropped packages is not clean, even with a healthy uplink")
	}
	if !strings.Contains(h.notices[0].text, "ethtool-full") {
		t.Fatalf("the notification must name them: %q", h.notices[0].text)
	}
}

// A service running but no longer enabled is a trap that only springs at the
// next reboot, which may be weeks later.
func TestVerifyReenablesServicesThatCameBackDisabled(t *testing.T) {
	h := newHealthHarness(t)
	h.setRelease("25.12.7")
	h.wanSeq = []WANLink{{Up: true}}
	h.dnsSeq = []bool{true}
	h.enabled = []string{"dnsmasq"}
	h.enableErr = map[string]bool{"ax9000-fand": true}
	h.writePreflight(SysUpdatePreflight{
		Release: "25.12.6", VersionTo: "25.12.7",
		EnabledServices: []string{"dnsmasq", "netgrip", "ax9000-fand"},
	})

	got := VerifySysUpdate()
	if got == nil {
		t.Fatal("no verdict")
	}
	if strings.Join(got.ReenabledServices, ",") != "netgrip" {
		t.Fatalf("re-enabled = %v, want the one that could be fixed", got.ReenabledServices)
	}
	if strings.Join(got.StillDisabled, ",") != "ax9000-fand" {
		t.Fatalf("still disabled = %v, want the one that could not", got.StillDisabled)
	}
	if strings.Join(h.enabled2, ",") != "netgrip,ax9000-fand" {
		t.Fatalf("enable was attempted on %v, and never on a service that is already enabled", h.enabled2)
	}
}
