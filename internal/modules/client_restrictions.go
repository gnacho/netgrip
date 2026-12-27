package modules

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/gnacho/netgrip/internal/ubus"
)

// What restricts one client at a given moment (#1685). The rules live in
// seven cards; this read walks all of them for one MAC and asks each module's
// own decision function, so the answer cannot drift from what is enforced.
//
// Three rules shape it:
//   - it never turns "could not tell" into "nothing": a source that fails to
//     read, or a rule that depends on something unknown (usage at another
//     time, the port of an absent device), is an entry with status "unknown";
//   - the plain loaders swallow read errors on purpose, because a scheduler
//     has nothing better to do with them. Here the error is the answer, so the
//     files are read here instead;
//   - while restrictions are suspended (#1684) a rule in scope is "suspended",
//     never "active": it is what a resume would bring back.

// Reads behind variables so tests run without a router.
var (
	restrictionsUciDir    = "/etc/config"
	restrictionsHasWan    = hasWan
	restrictionsHWFlows   = hwOffloadedFlows
	restrictionsLinkSpeed = linkSpeedMbps
)

// ClientRestrictionTimeLayout is the router wall-clock format of the endpoint,
// the one a datetime-local input produces.
const ClientRestrictionTimeLayout = "2006-01-02T15:04"

// clockFloorYear is the first year a set clock can read. A router without a
// battery boots in the past until NTP answers.
const clockFloorYear = 2025

// ClientRestriction is one rule that restricts the client, or that may.
type ClientRestriction struct {
	Type   string `json:"type" tsenum:"manual_block|parental|wifi_schedule|mac_acl|quota|client_limit|port_limit"`
	Effect string `json:"effect" tsenum:"block|slow"`
	// suspended: not applied until the restrictions are resumed.
	Status string `json:"status" tsenum:"active|unknown|suspended"`
	// Reason says why the status is unknown or, on a suspended rule, why its
	// return is not certain.
	Reason string `json:"reason,omitempty" tsenum:"read_error|clock|usage|no_wan|offload|address|port|network"`
	// Until is router local time; empty when the end is not known or there is
	// none.
	Until string `json:"until,omitempty"`
	// Paused marks a manual pause, which lasts until somebody lifts it.
	Paused   bool     `json:"paused,omitempty"`
	DownKbps int      `json:"down_kbps,omitempty"`
	UpKbps   int      `json:"up_kbps,omitempty"`
	Port     string   `json:"port,omitempty"`
	Network  string   `json:"network,omitempty"`
	Bands    []string `json:"bands,omitempty"`
	// Page is the panel page that holds the governing card.
	Page string `json:"page" tsenum:"clients|parental|wifi|ports"`
}

// ClientRestrictions is the answer for one client at one moment.
type ClientRestrictions struct {
	MAC string `json:"mac"`
	// At is the evaluated moment in router local time, empty when "now" was
	// asked and the clock could not be read.
	At  string `json:"at"`
	Now bool   `json:"now"`
	// ClockOK is false when the router clock is unreadable or clearly unset.
	ClockOK bool `json:"clock_ok"`
	// Suspended is true while `netgrip unlock` holds the restrictions back.
	Suspended    bool                `json:"suspended"`
	Restrictions []ClientRestriction `json:"restrictions"`
}

var restrictionPages = map[string]string{
	"manual_block":  "clients",
	"parental":      "parental",
	"wifi_schedule": "wifi",
	"mac_acl":       "ports",
	"quota":         "clients",
	"client_limit":  "ports",
	"port_limit":    "ports",
}

// clientPlace is where the client is attached right now.
type clientPlace struct {
	// port is the wired bridge port, "" when unknown or not wired.
	port string
	// section and ssid name the wifi network, "" when unknown or not on wifi.
	section, ssid string
	// wifi is true when the client is a station of this router.
	wifi bool
}

type restrictionCheck struct {
	mac string
	// at is wall-clock time carried in UTC, so that stepping through it does
	// not trip over the process zone's daylight saving.
	at    time.Time
	timed bool // at can be trusted
	now   bool
	// suspended does not reach the wifi schedules.
	suspended bool
	place     clientPlace
	out       []ClientRestriction
}

// ProbeClientRestrictions evaluates every restriction for mac. An empty at
// means now; otherwise it is ClientRestrictionTimeLayout in router local time.
func ProbeClientRestrictions(mac, at string) (*ClientRestrictions, error) {
	mac = normalizeMac(mac)
	if mac == "" {
		return nil, errors.New("invalid mac")
	}
	clock, readable := routerLocalNow()
	clock = wallClock(clock)
	c := &restrictionCheck{mac: mac, at: clock, timed: readable, now: true, suspended: RestrictionsSuspended(), out: []ClientRestriction{}}
	if at != "" {
		asked, err := time.Parse(ClientRestrictionTimeLayout, at)
		if err != nil {
			return nil, fmt.Errorf("invalid time, expected %s", ClientRestrictionTimeLayout)
		}
		c.now = readable && asked.Equal(clock)
		c.at, c.timed = asked, true
	}
	c.place = locateClient(mac)

	c.manualBlock()
	c.parental()
	c.wifiSchedule()
	c.macACL()
	c.quota()
	c.clientLimit()
	c.portLimit()

	res := &ClientRestrictions{
		MAC: mac, Now: c.now, Suspended: c.suspended, Restrictions: c.out,
		ClockOK: readable && clock.Year() >= clockFloorYear,
	}
	if c.timed {
		res.At = c.at.Format(ClientRestrictionTimeLayout)
	}
	return res, nil
}

func wallClock(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), 0, 0, time.UTC)
}

// add files an entry. Manual blocks are the exception to the suspension: one
// can outlive it, so manualBlock sets their status itself.
func (c *restrictionCheck) add(r ClientRestriction) {
	r.Page = restrictionPages[r.Type]
	if r.Status == "" {
		r.Status = "active"
	}
	if c.suspended && r.Type != "wifi_schedule" && r.Type != "manual_block" {
		r.Status = "suspended"
	}
	c.out = append(c.out, r)
}

func (c *restrictionCheck) unknown(typ, effect, reason string) {
	c.add(ClientRestriction{Type: typ, Effect: effect, Status: "unknown", Reason: reason})
}

// locateClient finds the network or the port of the client. Anything
// ambiguous (two networks, two ports, a wireless read that failed) is left
// empty: a rule is only attributed to a place that is certain.
func locateClient(mac string) clientPlace {
	radios, err := ubus.DefaultBackend.WirelessStatus()
	if err != nil {
		return clientPlace{}
	}
	var place clientPlace
	stations := 0
	wifiPorts := map[string]bool{}
	for _, radio := range radios {
		for _, iface := range radio.Interfaces {
			wifiPorts[iface.Ifname] = true
			for _, wc := range iface.Clients {
				if strings.EqualFold(wc.MAC, mac) {
					stations++
					place = clientPlace{wifi: true, section: iface.RFaceName, ssid: iface.SSID}
				}
			}
		}
	}
	if stations == 1 {
		return place
	}
	if stations > 1 {
		return clientPlace{wifi: true}
	}
	var ports []string
	for port, macs := range bridgeFdbRead() {
		if wifiPorts[port] {
			continue
		}
		for _, m := range macs {
			if strings.EqualFold(m, mac) {
				ports = append(ports, port)
				break
			}
		}
	}
	if len(ports) == 1 {
		return clientPlace{port: ports[0]}
	}
	return clientPlace{}
}

// flipsAt returns when a weekly decision that holds at c.at stops holding, or
// "" when it holds for the whole week. It asks the decision function minute by
// minute instead of working out the window edges a second time.
func (c *restrictionCheck) flipsAt(holds func(time.Time) bool) string {
	for m := 1; m <= 8*24*60; m++ {
		if t := c.at.Add(time.Duration(m) * time.Minute); !holds(t) {
			return t.Format(ClientRestrictionTimeLayout)
		}
	}
	return ""
}

// manualBlock reads what the router enforces, so a block that a suspension
// could not or would not lift (a deny entry made in LuCI) still counts. The
// ones it did lift come from its own record: the wifi ones are gone from the
// deny list, the wired ones stay in place with `enabled 0`.
func (c *restrictionCheck) manualBlock() {
	const typ = "manual_block"
	block := func(status string, bands []string) {
		c.add(ClientRestriction{Type: typ, Effect: "block", Status: status, Bands: bands})
	}
	failed := false
	lifted, err := loadLifted()
	if err != nil {
		failed = c.suspended
	}

	if _, ok := uciShowCached("wireless"); !ok {
		failed = failed || !uciPackageMissing("wireless")
	} else {
		live, _ := blockedBands()
		configured, _ := configuredBlockedBands()
		waiting := map[string]bool{}
		for band := range configured[c.mac] {
			if c.suspended && !live[c.mac][band] {
				waiting[band] = true
			}
		}
		// The scheduler shares the deny list: an entry it owns is the
		// parental rule, not a manual block.
		ledger := map[string]bool{}
		if len(live[c.mac])+len(waiting) > 0 {
			if err := readJSONFile(parentalAppliedPath, &ledger); err != nil {
				failed = true
				ledger[c.mac] = true
			}
		}
		if len(live[c.mac]) > 0 && !ledger[c.mac] {
			block("active", bandsList(live[c.mac]))
		}
		if len(waiting) > 0 && !ledger[c.mac] {
			block("suspended", bandsList(waiting))
		}
	}

	if show, ok := uciShowCached("firewall"); !ok {
		failed = failed || !uciPackageMissing("firewall")
	} else if status := c.cableBlock(show, lifted.Cable); status != "" {
		block(status, nil)
	}
	if failed {
		c.unknown(typ, "block", "read_error")
	}
}

// cableBlock tells whether the wired block of the client is in force ("active"),
// waiting for a resume ("suspended") or not there (""). A rule somebody else
// switched off blocks nothing and does not come back.
func (c *restrictionCheck) cableBlock(show string, lifted []string) string {
	status := ""
	for name, sec := range parseUCIShow(show, "firewall") {
		if !strings.HasPrefix(name, "netgrip_block_") || !strings.EqualFold(sec.Option("src_mac"), c.mac) {
			continue
		}
		if sec.Option("enabled") != "0" {
			return "active"
		}
		if c.suspended && slices.Contains(lifted, name) {
			status = "suspended"
		}
	}
	return status
}

// uciPackageMissing tells "there is no such config" (a wired-only router has
// no wireless package, a switch may have no firewall) from a failed read: uci
// exits with the same error for both.
func uciPackageMissing(pkg string) bool {
	_, err := os.Stat(filepath.Join(restrictionsUciDir, pkg))
	return errors.Is(err, fs.ErrNotExist)
}

func (c *restrictionCheck) parental() {
	const typ = "parental"
	rules := map[string]ParentalRule{}
	if err := readJSONFile(parentalPath, &rules); err != nil {
		c.unknown(typ, "block", "read_error")
		return
	}
	for mac, rule := range rules {
		if !strings.EqualFold(mac, c.mac) {
			continue
		}
		c.weekly(ClientRestriction{Type: typ, Paused: rule.Paused}, rule.Enabled,
			func(t time.Time) bool { return parentalBlocksAt(t, rule) })
	}
}

// weekly adds a schedule rule when it holds. A pause does not depend on the
// time, so it is certain even with an unreadable clock.
func (c *restrictionCheck) weekly(r ClientRestriction, enabled bool, holds func(time.Time) bool) {
	r.Effect = "block"
	switch {
	case r.Paused:
		c.add(r)
	case !enabled:
	case !c.timed:
		r.Status, r.Reason = "unknown", "clock"
		c.add(r)
	case holds(c.at):
		r.Until = c.flipsAt(holds)
		c.add(r)
	}
}

func (c *restrictionCheck) wifiSchedule() {
	const typ = "wifi_schedule"
	if c.place.port != "" {
		return
	}
	show, ok := uciShowCached("netgrip")
	if !ok {
		if !uciPackageMissing("netgrip") {
			c.unknown(typ, "block", "read_error")
		}
		return
	}
	if c.place.section == "" {
		// Only worth saying when some network can go off at all.
		for name, sec := range parseUCIShow(show, "netgrip") {
			if strings.HasPrefix(name, "wifisec_") && (sec.Option("enabled") == "1" || sec.Option("paused") == "1") {
				c.unknown(typ, "block", "network")
				return
			}
		}
		return
	}
	sched, ok := loadWifiSchedule(c.place.section)
	if !ok {
		return
	}
	c.weekly(ClientRestriction{Type: typ, Paused: sched.Paused, Network: c.place.ssid}, sched.Enabled,
		func(t time.Time) bool { return wifiScheduleOffAt(t, sched) })
}

// macACL reads the per-port MAC lists. The filter drops the frames before the
// bridge learns them, so a blocked device soon has no known port: it is then
// reported as undetermined on the ports whose list blocks it.
func (c *restrictionCheck) macACL() {
	const typ = "mac_acl"
	if c.place.wifi {
		return
	}
	var acls []macACLEntry
	if err := readJSONFile(macAclPath, &acls); err != nil {
		c.unknown(typ, "block", "read_error")
		return
	}
	if len(acls) == 0 {
		return
	}
	lan := macACLPortsFn()
	var ports []string
	for _, e := range acls {
		if e.blocks(c.mac) && lan[e.Port] && netdevExistsFn(e.Port) {
			ports = append(ports, e.Port)
		}
	}
	switch {
	case slices.Contains(ports, c.place.port):
		c.add(ClientRestriction{Type: typ, Effect: "block", Port: c.place.port})
	case c.place.port == "" && len(ports) > 0:
		sort.Strings(ports)
		c.add(ClientRestriction{Type: typ, Effect: "block", Status: "unknown", Reason: "port", Port: strings.Join(ports, ", ")})
	}
}

func (c *restrictionCheck) quota() {
	const typ = "quota"
	quotas := map[string]Quota{}
	state := map[string]*quotaStateEntry{}
	if err := readJSONFile(quotaConfigFile, &quotas); err != nil {
		c.unknown(typ, "slow", "read_error")
		return
	}
	q, ok := quotas[c.mac]
	// A notify quota tells, it never slows anything down.
	if !ok || q.Action != "throttle" || q.ThrottleKbps <= 0 {
		return
	}
	r := ClientRestriction{Type: typ, Effect: "slow", DownKbps: q.ThrottleKbps, UpKbps: q.ThrottleKbps}
	unknown := func(reason string) {
		r.Status, r.Reason = "unknown", reason
		c.add(r)
	}
	if !c.now {
		unknown("usage")
		return
	}
	if err := readJSONFile(quotaStateFile, &state); err != nil {
		unknown("read_error")
		return
	}
	if !quotaUsageFor(quotas, state)[c.mac].Throttled {
		return
	}
	switch {
	case !restrictionsHasWan():
		unknown("no_wan")
		return
	case !c.timed:
		// The scheduler does not move without a clock, so the throttle is
		// still in place; only its end is unknown.
	case state[c.mac].PeriodKey != quotaPeriodKey(c.at, q.Period):
		// The period is over and the next tick is about to reset it.
		unknown("usage")
		return
	default:
		r.Until = quotaPeriodEnd(c.at, q.Period).Format(ClientRestrictionTimeLayout)
	}
	if !c.actsOn(q.IP) {
		unknown("address")
		return
	}
	c.add(r)
}

// quotaPeriodEnd is the first midnight that belongs to another period.
func quotaPeriodEnd(t time.Time, period string) time.Time {
	key := quotaPeriodKey(t, period)
	day := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
	for quotaPeriodKey(day, period) == key {
		day = day.AddDate(0, 0, 1)
	}
	return day
}

// address is the client's current IPv4, "" when unknown.
func (c *restrictionCheck) address() string {
	if ip := localArp()[c.mac]; ip != "" {
		return ip
	}
	leases, _, _ := leasesForClients()
	for _, l := range leases {
		if strings.EqualFold(l.MAC, c.mac) {
			return l.IP
		}
	}
	return ""
}

// actsOn reports whether a rule that is stored for this MAC but enforced by
// address still points at it. An address nobody knows is not held against it.
func (c *restrictionCheck) actsOn(ip string) bool {
	current := c.address()
	return current == "" || current == ip
}

func (c *restrictionCheck) clientLimit() {
	const typ = "client_limit"
	var limits []clientLimit
	if err := readJSONFile(clientLimitsPath, &limits); err != nil {
		c.unknown(typ, "slow", "read_error")
		return
	}
	if len(limits) == 0 {
		return
	}
	current := c.address()
	for _, l := range limits {
		// tc matches the address and nothing else: without one the limit is
		// stored and does nothing.
		if l.IP == "" || (l.Down <= 0 && l.Up <= 0) {
			continue
		}
		mine := strings.EqualFold(l.MAC, c.mac)
		if !mine && l.IP != current {
			continue
		}
		if !tcReady() {
			return
		}
		r := ClientRestriction{Type: typ, Effect: "slow", DownKbps: l.Down * 1000, UpKbps: l.Up * 1000}
		switch {
		case current != "" && l.IP != current:
			r.Status, r.Reason = "unknown", "address"
		case hardwareOffloadOn():
			r.Status, r.Reason = "unknown", "offload"
		}
		c.add(r)
	}
}

func (c *restrictionCheck) portLimit() {
	const typ = "port_limit"
	if c.place.wifi {
		return
	}
	data, err := os.ReadFile(rateConfPath)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		c.unknown(typ, "slow", "read_error")
		return
	}
	configs := parseRateConfigs(string(data))
	if c.place.port == "" {
		ports := make([]string, 0, len(configs))
		for port, cfg := range configs {
			if cfg.ingress > 0 || cfg.egress > 0 {
				ports = append(ports, port)
			}
		}
		if len(ports) > 0 && tcReady() {
			sort.Strings(ports)
			c.add(ClientRestriction{Type: typ, Effect: "slow", Status: "unknown", Reason: "port", Port: strings.Join(ports, ", ")})
		}
		return
	}
	cfg := configs[c.place.port]
	if (cfg.ingress <= 0 && cfg.egress <= 0) || !tcReady() {
		return
	}
	// What enters the port is what the client sends.
	speed := restrictionsLinkSpeed(c.place.port)
	r := ClientRestriction{
		Type: typ, Effect: "slow", Port: c.place.port,
		DownKbps: ratePercentToKbps(speed, cfg.egress),
		UpKbps:   ratePercentToKbps(speed, cfg.ingress),
	}
	if restrictionsHWFlows() {
		r.Status, r.Reason = "unknown", "offload"
	}
	c.add(r)
}
