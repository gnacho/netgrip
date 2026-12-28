package modules

import (
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/gnacho/netgrip/internal/executor"
)

// TimeProbe is the read-only clock state of the router (#822). Without a
// zone the image counts in UTC and every date the panel prints is off by
// the local offset.
type TimeProbe struct {
	Applicable bool   `json:"applicable"`
	Zone       string `json:"zone"`     // system.@system[0].zonename, "" when unset
	PosixTZ    string `json:"posix_tz"` // system.@system[0].timezone
	NTPServer  string `json:"ntp_server"`
	NTPEnabled bool   `json:"ntp_enabled"`
	// NTPUseDHCP: sysntpd also takes the servers DHCP hands out. Defaults to
	// on, as its init script does (#1681).
	NTPUseDHCP bool   `json:"ntp_use_dhcp"`
	NTPSynced  bool   `json:"ntp_synced"`
	LocalTime  string `json:"local_time"` // RFC3339 with offset, as the router sees it
	UTC        string `json:"utc"`
	Zones      []Zone `json:"zones"`
}

// Zone is one entry of the router's zone list: identifier (what UCI stores)
// plus the human label from zone.tab ("Europe/Madrid" and "Madrid").
type Zone struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

// Paths are vars so tests can point them elsewhere.
// execOps and execRun are seams (like uciExec) so tests exercise the whole
// apply path without a uci binary or init scripts. They default to the real
// executor.
var (
	execOps = executor.Apply
	execRun = executor.Run
)

var (
	zoneTabPath  = "/usr/share/zoneinfo/zone.tab"
	zoneInfoDir  = "/usr/share/zoneinfo"
	localtimeTgt = "/etc/localtime"
)

// reZoneID accepts what zone.tab and UCI carry: letters, digits, "/", "_",
// "-", "+". A zone identifier with anything else is refused before it can be
// written into UCI.
var reZoneID = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_+\-/]{1,63}$`)

// rePosixTZ accepts a POSIX TZ string such as CET-1CEST,M3.5.0,M10.5.0/3.
// Deliberately permissive on the rule part, strict on the characters: it ends
// up inside /etc/config/system.
var rePosixTZ = regexp.MustCompile(`^[A-Za-z0-9+\-:,./<>M]{1,80}$`)

// systemSection resolves the @system section the same way the rest of the
// panel does. Anonymous sections are addressed by index, so this stays
// stable while the config is read.
func systemSection() string {
	return "system.@system[0]"
}

// ntpSection is the `timeserver` section sysntpd loads. Its init script
// validates exactly this one (`validate_ntp_section ntp ...`) and takes
// `server` (a list) and `enabled` from it; nothing under @system[0] reaches
// ntpd (#1591).
const ntpSection = "system.ntp"

// factoryNTPServers is the list config_generate writes on first boot.
var factoryNTPServers = []string{
	"0.openwrt.pool.ntp.org",
	"1.openwrt.pool.ntp.org",
	"2.openwrt.pool.ntp.org",
	"3.openwrt.pool.ntp.org",
}

// customNTPServers turns the server list, as `uci get` prints it (one line,
// space separated), into what the card shows. The factory list in any order
// reads as "", because the card only suggests the pool of the time zone when
// nothing custom is set (#911). Any other list is shown whole.
func customNTPServers(list string) string {
	servers := strings.Fields(list)
	if len(servers) == len(factoryNTPServers) {
		sorted := append([]string(nil), servers...)
		sort.Strings(sorted)
		if strings.Join(sorted, " ") == strings.Join(factoryNTPServers, " ") {
			return ""
		}
	}
	return strings.Join(servers, " ")
}

// ntpClientEnabled reads `enabled` the way sysntpd validates it: a bool that
// defaults to on, so only an explicit "no" turns the client off.
func ntpClientEnabled(v string) bool {
	switch v {
	case "0", "off", "false", "no", "disabled":
		return false
	}
	return true
}

// ntpStartsAtBoot is the other switch of the client, the one LuCI uses: it
// disables the service and leaves the option alone. A var for the tests.
var ntpStartsAtBoot = func() bool { return executor.ServiceEnabled("sysntpd") }

// ntpUseDHCP reads `use_dhcp` the way sysntpd does: config_get defaults it to
// 1, so only an explicit no turns the DHCP servers off.
func ntpUseDHCP(v string) bool {
	switch v {
	case "0", "off", "false", "no", "disabled":
		return false
	}
	return true
}

// ProbeTime reads the clock state.
func ProbeTime() *TimeProbe {
	p := &TimeProbe{
		Applicable: true,
		Zone:       uciGet(systemSection() + ".zonename"),
		PosixTZ:    uciGet(systemSection() + ".timezone"),
		NTPServer:  customNTPServers(uciGet(ntpSection + ".server")),
		NTPEnabled: ntpClientEnabled(uciGet(ntpSection+".enabled")) && ntpStartsAtBoot(),
		NTPUseDHCP: ntpUseDHCP(uciGet(ntpSection + ".use_dhcp")),
		NTPSynced:  executor.ServiceRunning("sysntpd"),
		Zones:      timeZones(),
	}
	if p.Zone == "" {
		// A zone without zonename still counts: busybox honours the POSIX
		// string, and showing it is better than pretending there is none.
		p.Zone = zoneFromPosix(p.PosixTZ, p.Zones)
	}
	now := time.Now()
	p.LocalTime = now.Format(time.RFC3339)
	p.UTC = now.UTC().Format(time.RFC3339)
	return p
}

// zoneFromPosix finds the zone whose name matches a POSIX TZ string. Only
// used to label a router whose zonename is empty.
func zoneFromPosix(posix string, zones []Zone) string {
	if posix == "" {
		return ""
	}
	for _, z := range zones {
		if posixTZFor(z.ID) == posix {
			return z.ID
		}
	}
	return ""
}

// timeZones reads the zone list the router actually ships. Empty when
// zoneinfo is not installed (the package is optional), and the panel then
// offers a small built-in list instead of nothing.
func timeZones() []Zone {
	data, err := os.ReadFile(zoneTabPath)
	if err != nil {
		return fallbackZones()
	}
	var zones []Zone
	seen := map[string]bool{}
	for _, line := range strings.Split(string(data), "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Split(line, "\t")
		if len(fields) < 3 {
			continue
		}
		id := strings.TrimSpace(fields[2])
		if !reZoneID.MatchString(id) || seen[id] {
			continue
		}
		seen[id] = true
		label := id
		if i := strings.LastIndex(id, "/"); i >= 0 {
			label = strings.ReplaceAll(id[i+1:], "_", " ") + " (" + id[:i] + ")"
		}
		zones = append(zones, Zone{ID: id, Label: label})
	}
	if len(zones) == 0 {
		return fallbackZones()
	}
	sort.Slice(zones, func(i, j int) bool { return zones[i].ID < zones[j].ID })
	return zones
}

// fallbackZones covers a router without the zoneinfo package, so the panel
// still has something to offer. Spain and its neighbours first, since that is
// what this panel is used for.
func fallbackZones() []Zone {
	return []Zone{
		{ID: "Europe/Madrid", Label: "Madrid (Europe)"},
		{ID: "Atlantic/Canary", Label: "Canary (Atlantic)"},
		{ID: "Europe/Lisbon", Label: "Lisbon (Europe)"},
		{ID: "Europe/Paris", Label: "Paris (Europe)"},
		{ID: "Europe/London", Label: "London (Europe)"},
		{ID: "UTC", Label: "UTC"},
	}
}

// posixTZFor derives the POSIX string for a zone identifier. The panel
// needs it because first-generation OpenWrt images read `timezone` and not
// `zonename`; writing both is what makes the clock right after a reboot on
// either generation.
func posixTZFor(zone string) string {
	if zone == "UTC" || zone == "" {
		return "UTC0"
	}
	path := zoneInfoDir + "/" + zone
	if data, err := os.ReadFile(path); err == nil {
		if tz := posixTZFromTZif(data); tz != "" {
			return tz
		}
	}
	// Without reading the TZif footer, fall back to letting the loader do it
	// and leave `timezone` empty: `zonename` alone is enough on images that
	// read it, and an empty value is ignored by the ones that do not.
	return ""
}

// posixTZFromTZif extracts the POSIX TZ string a TZif file carries in its
// footer: a line starting with a newline, the string, and a closing newline.
// That string is exactly what UCI stores in `timezone`. Empty when the
// footer is missing.
func posixTZFromTZif(data []byte) string {
	s := string(data)
	s = strings.TrimSuffix(s, "\n")
	i := strings.LastIndex(s, "\n")
	if i < 0 {
		return ""
	}
	tz := strings.TrimSpace(s[i+1:])
	if rePosixTZ.MatchString(tz) {
		return tz
	}
	return ""
}

// SetTimeZone applies a zone identifier: zonename plus its POSIX string,
// the localtime symlink, and a reload of the clock stack. Destructive only
// in the sense that it relinks /etc/localtime, so the previous target is
// restored on failure.
func SetTimeZone(zone string) (*TimeProbe, error) {
	zone = strings.TrimSpace(zone)
	if !reZoneID.MatchString(zone) {
		return ProbeTime(), fmt.Errorf("invalid time zone %q", zone)
	}
	zones := timeZones()
	known := false
	for _, z := range zones {
		if z.ID == zone {
			known = true
			break
		}
	}
	if !known && zone != "UTC" {
		return ProbeTime(), fmt.Errorf("unknown time zone %q", zone)
	}

	oldTZ := uciGet(systemSection() + ".timezone")
	oldZone := uciGet(systemSection() + ".zonename")
	oldTgt, _ := os.Readlink(localtimeTgt)

	posix := posixTZFor(zone)
	ops := []executor.Op{
		{Kind: "uci_set", Args: []string{systemSection() + ".zonename", zone}},
	}
	if posix != "" {
		ops = append(ops, executor.Op{Kind: "uci_set", Args: []string{systemSection() + ".timezone", posix}})
	}
	ops = append(ops,
		executor.Op{Kind: "uci_commit", Args: []string{"system"}},
	)
	if err := execOps(ops, nil); err != nil {
		return ProbeTime(), err
	}

	// busybox and glibc both honour the symlink; on a missing zone file the
	// clock would silently stay UTC, so it is checked before linking.
	if err := linkLocaltime(zone); err != nil {
		restoreTimeZone(oldZone, oldTZ, oldTgt)
		return ProbeTime(), err
	}

	InvalidateKey("time")
	_ = execRun(executor.Op{Kind: "initd", Args: []string{"system", "reload"}})
	// restart also starts a service that is disabled at boot, as LuCI's
	// Startup page can leave it (#1780).
	if ntpStartsAtBoot() {
		_ = execRun(executor.Op{Kind: "initd", Args: []string{"sysntpd", "restart"}})
	}
	return ProbeTime(), nil
}

func restoreTimeZone(zone, posix, symlink string) {
	ops := []executor.Op{{Kind: "uci_set", Args: []string{systemSection() + ".zonename", zone}}}
	if posix != "" {
		ops = append(ops, executor.Op{Kind: "uci_set", Args: []string{systemSection() + ".timezone", posix}})
	}
	ops = append(ops, executor.Op{Kind: "uci_commit", Args: []string{"system"}})
	_ = execOps(ops, nil)
	if symlink != "" {
		_ = os.Remove(localtimeTgt)
		_ = os.Symlink(symlink, localtimeTgt)
	}
	_ = execRun(executor.Op{Kind: "initd", Args: []string{"system", "reload"}})
}

// linkLocaltime points /etc/localtime at the zone file, replacing whatever
// was there. Refuses a zone without a file, which is what would leave the
// router counting in UTC after a reboot.
func linkLocaltime(zone string) error {
	target := zoneInfoDir + "/" + zone
	if zone == "UTC" {
		target = zoneInfoDir + "/UTC"
	}
	if _, err := os.Stat(target); err != nil {
		return fmt.Errorf("the router has no zone data for %q (install zoneinfo-core)", zone)
	}
	if err := os.Remove(localtimeTgt); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("replace %s: %w", localtimeTgt, err)
	}
	if err := os.Symlink(target, localtimeTgt); err != nil {
		return fmt.Errorf("link %s: %w", localtimeTgt, err)
	}
	return nil
}

// SetNTPServer points the router clock at an NTP server ("" keeps the pool).
// The list is replaced rather than appended to: with "" it goes back to the
// factory pool, since an empty list leaves sysntpd without a server to start
// with. `enabled` is only forced on when a server is named.
func SetNTPServer(server string) (*TimeProbe, error) {
	server = strings.TrimSpace(server)
	if server != "" && !reHostnameOrIP(server) {
		return ProbeTime(), fmt.Errorf("%q is not a valid server name or address", server)
	}
	servers := factoryNTPServers
	if server != "" {
		servers = []string{server}
	}
	ops := []executor.Op{
		// Declares the section on a config that lost it; a no-op otherwise.
		{Kind: "uci_set", Args: []string{ntpSection, "timeserver"}},
		{Kind: "uci_delete", Args: []string{ntpSection + ".server"}},
	}
	for _, s := range servers {
		ops = append(ops, executor.Op{Kind: "uci_add_list", Args: []string{ntpSection + ".server", s}})
	}
	if server != "" {
		ops = append(ops, executor.Op{Kind: "uci_set", Args: []string{ntpSection + ".enabled", "1"}})
	}
	ops = append(ops,
		// Earlier versions wrote the server here, where OpenWrt never read
		// it. It is not carried over (that would change the router's NTP on
		// its own); it is just dropped.
		executor.Op{Kind: "uci_delete", Args: []string{systemSection() + ".ntpserver"}},
		executor.Op{Kind: "uci_commit", Args: []string{"system"}},
	)
	if server != "" {
		// Without this, a client turned off from LuCI starts now and is off
		// again after a reboot.
		ops = append(ops, executor.Op{Kind: "initd", Args: []string{"sysntpd", "enable"}})
	}
	// Naming a server has just enabled the service, so restarting it is what
	// was asked for. Clearing one must not: `restart` starts a service that is
	// disabled at boot, which is a state LuCI's Startup page can leave and the
	// panel has no business undoing - same reason as #1780 for the time zone.
	if server != "" || ntpStartsAtBoot() {
		ops = append(ops, executor.Op{Kind: "initd", Args: []string{"sysntpd", "restart"}})
	}
	if err := execOps(ops, nil); err != nil {
		return ProbeTime(), err
	}
	InvalidateKey("time")
	return ProbeTime(), nil
}

// reHostnameOrIP accepts what an NTP field can carry: a DNS name, an IPv4 or
// a literal IPv6 (with brackets dropped, as UCI stores them).
var reHost = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9._:\-]{0,252}[A-Za-z0-9])?$`)

func reHostnameOrIP(s string) bool {
	return reHost.MatchString(s) && !strings.ContainsAny(s, " ")
}
