package modules

import (
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

// One probe for "what can this router do" (#1157).
//
// Every optional feature in the panel already checks its own dependency in
// its own probe (ttyd for the terminal, uqmi/umbim/comgt for the modems,
// travelmate for the repeater, the acme package for certificates, a PWM for
// the fan). Those probes stay the source of truth and keep their richer
// state. This composes the same facts into one answer so a page - or a new
// feature - can disable a control with the reason instead of discovering the
// gap when the request fails.

// Capabilities is the whole picture. Maps rather than fields so adding a
// dependency does not change the JSON shape.
type Capabilities struct {
	// PM is the package manager ("apk" or "opkg"), empty when neither is on
	// PATH.
	PM       string          `json:"pm,omitempty"`
	Binaries map[string]bool `json:"binaries"`
	Files    map[string]bool `json:"files"`
	// Features that are not a single file or binary.
	Features map[string]bool `json:"features"`
}

// capabilityBinaries is the list the panel cares about. Adding one here is
// enough for it to appear in the endpoint.
var capabilityBinaries = []string{
	"ttyd",       // web terminal (#1106)
	"uqmi",       // QMI modems (#1102)
	"umbim",      // MBIM modems
	"comgt",      // serial/PPP modems
	"acme.sh",    // ACME client (also checked by the acme package)
	"snmpwalk",   // SNMP switch read (#956)
	"snmpset",    // SNMP switch write
	"iw",         // Wi-Fi scan and survey
	"iwinfo",     // channel and client detail
	"wg",         // WireGuard
	"openvpn",    // OpenVPN
	"traceroute", // diagnostics
	"nslookup",   // DNS diagnostics
	"ethtool",    // link speed and EEE
	"tc",         // traffic shaping (#1047/#1051)
	"ubus",       // OpenWrt bus
	"logread",    // ACME log (#1154) and diagnostics
	"awg",        // AmneziaWG, if somebody replaced wg
	"usteer",     // roaming manager (alternative to dawn)
	"dawn",       // roaming manager
	"mwan3",      // multi-WAN failover
	"apk",        // package manager on 25.12+
	"opkg",       // package manager before 25.12
}

// capabilityFiles are the paths whose presence enables a feature.
var capabilityFiles = []string{
	"/etc/init.d/travelmate",             // travel repeater (#1101)
	"/etc/config/acme",                   // ACME package configured (#1104)
	"/etc/ssl/acme",                      // issued certificates live here
	"/etc/config/banip",                  // banIP (#1116)
	"/etc/config/adguardhome",            // AdGuard Home
	"/etc/config/wireguard",              // WireGuard interfaces
	"/etc/capabilities/adguardhome.json", // ujail capabilities file
	"/etc/nftables.d",                    // fw4 include directory
	"/sys/class/thermal",                 // thermal zones (#1138)
	"/sys/class/hwmon",                   // sensors and fan PWM
}

// Stat and LookPath seams: unit tests run off-router.
var (
	capLookPath = exec.LookPath
	capStat     = os.Stat
	capGlob     = filepath.Glob
)

// hasPWM reports whether any hwmon chip exposes a fan duty file, which is
// what the fan curve needs.
func hasPWM() bool {
	matches, _ := capGlob("/sys/class/hwmon/hwmon*/pwm1")
	return len(matches) > 0
}

// computeCapabilities is uncached and honest: it reports what is there now.
func computeCapabilities() Capabilities {
	caps := Capabilities{
		Binaries: map[string]bool{},
		Files:    map[string]bool{},
		Features: map[string]bool{},
	}
	for _, name := range capabilityBinaries {
		_, err := capLookPath(name)
		// umbim lives in /sbin; LookPath covers PATH, and the modems probe
		// already checks the absolute paths. This is the coarse answer.
		caps.Binaries[name] = err == nil
	}
	if !caps.Binaries["umbim"] {
		if _, err := capStat("/sbin/umbim"); err == nil {
			caps.Binaries["umbim"] = true
		}
	}
	for _, path := range capabilityFiles {
		_, err := capStat(path)
		caps.Files[path] = err == nil
	}
	caps.Features["hwmon_pwm"] = hasPWM()
	caps.Features["thermal"] = caps.Files["/sys/class/thermal"]
	// The package manager: one of the two, never both on a real router.
	// The binary may live outside PATH, so the absolute paths count too.
	if caps.Binaries["apk"] || pathExists("/sbin/apk") {
		caps.PM = "apk"
	} else if caps.Binaries["opkg"] || pathExists("/bin/opkg") || pathExists("/usr/bin/opkg") {
		caps.PM = "opkg"
	}
	return caps
}

// pathExists is a tiny wrapper so the PM check reads the absolute paths
// without repeating the Stat seam.
func pathExists(path string) bool {
	_, err := capStat(path)
	return err == nil
}

// capabilitiesTTL is short on purpose: installing a package must show up
// without a reboot, and the probe is a handful of stats.
const capabilitiesTTL = 5 * time.Second

// ProbeCapabilities answers from the read cache, so a page that needs it in
// several cards forks nothing.
func ProbeCapabilities() Capabilities {
	caps, err := CachedRead("capabilities", capabilitiesTTL, func() (Capabilities, error) {
		return computeCapabilities(), nil
	})
	if err != nil {
		return computeCapabilities()
	}
	return caps
}

// SetCapabilitySeamsForTest swaps LookPath/Stat and drops the cache entry.
func SetCapabilitySeamsForTest(t testT, lookPath func(string) (string, error), stat func(string) (os.FileInfo, error)) {
	t.Helper()
	oldLook, oldStat := capLookPath, capStat
	capLookPath, capStat = lookPath, stat
	InvalidateKey("capabilities")
	t.Cleanup(func() {
		capLookPath, capStat = oldLook, oldStat
		InvalidateKey("capabilities")
	})
}
