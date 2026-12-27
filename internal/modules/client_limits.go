package modules

import (
	"encoding/json"
	"fmt"
	"log"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/gnacho/netgrip/internal/ubus"
)

// Per-client speed limit. One device on the LAN, capped in both directions,
// in Mbit/s. The per-port limit caps a whole port; this caps the box itself,
// which is the common home request ("the TV is eating the line").
//
// How it is applied: on the LAN bridge, down (traffic to the device) is a
// classful htb qdisc with one class per limited device and a filter that
// matches the destination IP on egress; up (traffic from the device) is an
// ingress police filter that matches the source IP. This is the same pattern
// the per-port rate limit and storm control already use on the targets, so it
// needs no kmod-ifb.
//
// Two honest constraints, both surfaced in the probe rather than hidden:
//   - tc must exist. On OpenWrt 25.12 ip-tiny ships ip but not tc, and the
//     qdiscs are kernel modules. ShapingPackages below is the smallest set
//     that makes it work; the UI offers to install it.
//   - hardware flow offload bypasses the limit: its flowtable holds the ports
//     instead of the bridge, so the traffic never reaches the bridge qdiscs.
//     Software offload does not: its flowtable holds the bridge, and the
//     limit was measured to hold (#1047). The probe only warns for the first.
//
// Persistence: /etc/netgrip/client-limits.json, re-applied by the same boot
// hook that restores the per-port limits (netgrip-restore-rules).
//
// This replaces the earlier nftables "drop over rate" limit: dropping is not
// shaping, so a capped TCP flow retransmitted into the ceiling. Devices with a
// limit in the old file are migrated once on startup (see migrateNftQoSLimits).

// var so tests can point it at a temporary file.
var clientLimitsPath = "/etc/netgrip/client-limits.json"

// The priority of the first filter in each direction; the next ones count up.
const (
	prioClientDown = 10
	prioClientUp   = 20
)

// oldNftQoSFile is the file the removed nftables limiter wrote. It is read
// once to migrate its devices to tc and then removed.
const oldNftQoSFile = "/etc/netgrip/qos_limits.json"

// clientLimit is one device cap. Down and up are Mbit/s; zero means that
// direction is not capped.
type clientLimit struct {
	MAC  string `json:"mac"`
	IP   string `json:"ip"`
	Down int    `json:"down,omitempty"`
	Up   int    `json:"up,omitempty"`
	Name string `json:"name,omitempty"`
}

// ClientLimit is the probe row: a known client and whether it is capped.
type ClientLimit struct {
	MAC    string `json:"mac,omitempty"`
	Name   string `json:"name,omitempty"`
	IP     string `json:"ip"`
	Down   int    `json:"down"`
	Up     int    `json:"up"`
	Active bool   `json:"active"`
}

// ClientLimitsProbe is the API view.
type ClientLimitsProbe struct {
	Applicable bool `json:"applicable"`
	// TcInstalled: false means nothing can be shaped until ip-full is in.
	TcInstalled bool `json:"tc_installed"`
	// OffloadBypasses: hardware flow offload is on, so limits do not hold. The UI
	// must show it next to the controls instead of letting the operator
	// believe the cap is enforced.
	OffloadBypasses bool          `json:"offload_bypasses"`
	Bridge          string        `json:"bridge"`
	Limits          []ClientLimit `json:"limits"`
}

func isIPv4Literal(s string) bool {
	ip, err := netip.ParseAddr(s)
	return err == nil && ip.Is4()
}

// normalizeLimit validates and trims one row. It rejects an unknown direction
// rather than storing a cap that would silently do nothing.
func normalizeLimit(l clientLimit) (clientLimit, error) {
	l.MAC = strings.ToLower(strings.TrimSpace(l.MAC))
	l.IP = strings.TrimSpace(l.IP)
	if l.IP != "" && !isIPv4Literal(l.IP) {
		return l, fmt.Errorf("invalid address: %q", l.IP)
	}
	if l.Down < 0 || l.Up < 0 || l.Down > 100000 || l.Up > 100000 {
		return l, fmt.Errorf("invalid limit for %s: %d/%d Mbit/s", firstNonEmpty(l.IP, l.MAC), l.Down, l.Up)
	}
	if l.Down == 0 && l.Up == 0 {
		return l, fmt.Errorf("a limit needs at least one direction for %s", firstNonEmpty(l.IP, l.MAC))
	}
	return l, nil
}

func loadClientLimits() []clientLimit {
	data, err := os.ReadFile(clientLimitsPath)
	if err != nil {
		return nil
	}
	var limits []clientLimit
	if err := json.Unmarshal(data, &limits); err != nil {
		return nil
	}
	sort.Slice(limits, func(i, j int) bool { return limits[i].IP < limits[j].IP })
	return limits
}

func saveClientLimits(limits []clientLimit) error {
	if err := os.MkdirAll(filepath.Dir(clientLimitsPath), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(limits, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(clientLimitsPath, data)
}

// ProbeClientLimits reads the current caps and the two constraints.
func ProbeClientLimits() ClientLimitsProbe {
	p := ClientLimitsProbe{
		Applicable:  hasUplink(),
		TcInstalled: tcInstalled(),
		Bridge:      LANBridge(),
		Limits:      []ClientLimit{},
	}
	p.OffloadBypasses = hardwareOffloadOn()
	limits := loadClientLimits()
	show := ""
	if len(limits) > 0 && p.TcInstalled && !RestrictionsSuspended() {
		show = tcQdiscShow(p.Bridge)
	}
	// The queue is shared, so each device is looked up by its own filter: one
	// of them can fail with the queue in place.
	var downPrefs, upPrefs map[int]bool
	downs, ups := countLimits(limits)
	if downs > 0 && ourClientLimitRoot(show) {
		downPrefs = clientLimitPrefs(p.Bridge, "1:")
	}
	if ups > 0 && strings.Contains(show, "qdisc ingress ffff:") {
		upPrefs = clientLimitPrefs(p.Bridge, "ffff:")
	}
	downPrio, upPrio := prioClientDown, prioClientUp
	for _, l := range limits {
		active := l.IP != ""
		if active && l.Down > 0 {
			active = downPrefs[downPrio]
			downPrio++
		}
		if l.IP != "" && l.Up > 0 {
			active = active && upPrefs[upPrio]
			upPrio++
		}
		p.Limits = append(p.Limits, ClientLimit{
			MAC: l.MAC, Name: l.Name, IP: l.IP, Down: l.Down, Up: l.Up, Active: active,
		})
	}
	return p
}

// clientLimitPrefs lists the filter priorities under one parent of the bridge,
// none when tc cannot read them.
func clientLimitPrefs(bridge, parent string) map[int]bool {
	out, err := tcRun("filter", "show", "dev", bridge, "parent", parent)
	if err != nil {
		return nil
	}
	return tcPrefs(string(out))
}

// hardwareOffloadOn reports whether the firewall was asked for hardware flow
// offloading, which only counts with the software one on.
func hardwareOffloadOn() bool {
	return defaultBool("firewall.@defaults[0].flow_offloading") && defaultBool("firewall.@defaults[0].flow_offloading_hw")
}

// countLimits returns how many devices are capped in each direction.
func countLimits(limits []clientLimit) (downs, ups int) {
	for _, l := range limits {
		if l.IP == "" {
			continue
		}
		if l.Down > 0 {
			downs++
		}
		if l.Up > 0 {
			ups++
		}
	}
	return downs, ups
}

// planClientLimits reads what is on the bridge and returns the tc commands
// that replace the caps in old with limits. Only what NetGrip put there is
// removed; a queue or an ingress filter from somebody else (SQM, a script) is
// an error when the new caps need its place.
func planClientLimits(bridge string, old, limits []clientLimit) ([]string, error) {
	downs, ups := countLimits(limits)
	out, err := tcRun("qdisc", "show", "dev", bridge)
	show := string(out)
	if err != nil {
		if downs+ups == 0 {
			return nil, nil // no bridge to read: nothing of ours to remove
		}
		return nil, fmt.Errorf("read the traffic queues of %s: %w (%s)", bridge, err, strings.TrimSpace(show))
	}
	var dels []string
	if ourClientLimitRoot(show) {
		dels = append(dels, "qdisc del dev "+bridge+" root")
	} else if downs > 0 && !factoryRoot(show) {
		return nil, foreignRootError(bridge, show)
	}
	if strings.Contains(show, "qdisc clsact ffff:") && ups > 0 {
		return nil, foreignIngressError(bridge)
	}
	if strings.Contains(show, "qdisc ingress ffff:") {
		filters, err := tcRun("filter", "show", "dev", bridge, "parent", "ffff:")
		if err != nil {
			return nil, fmt.Errorf("read the ingress filters of %s: %w (%s)", bridge, err, strings.TrimSpace(string(filters)))
		}
		prefs := tcPrefs(string(filters))
		_, oldUps := countLimits(old)
		var ours []string
		for prio := prioClientUp; prio < prioClientUp+oldUps; prio++ {
			if prefs[prio] {
				ours = append(ours, "filter del dev "+bridge+" parent ffff: prio "+strconv.Itoa(prio))
				delete(prefs, prio)
			}
		}
		switch {
		case len(prefs) == 0:
			dels = append(dels, "qdisc del dev "+bridge+" ingress")
		case ups > 0:
			return nil, foreignIngressError(bridge)
		default:
			dels = append(dels, ours...)
		}
	}
	return append(dels, clientLimitOps(bridge, defaultClassMbps(bridge), limits)...), nil
}

func foreignIngressError(bridge string) error {
	return fmt.Errorf("%s already has ingress filters that NetGrip did not set: remove them first", bridge)
}

// defaultClassMbps is the rate of the class for everything without a download
// cap: the speed of the fastest LAN port, or 10 Gbit when none can be read.
// The bridge also carries Wi-Fi, which has no speed to read, so a slow wired
// device alone on the LAN must not lower it below 1 Gbit.
func defaultClassMbps(bridge string) int {
	fastest := 0
	ports, _ := os.ReadDir(filepath.Join(sysClassNet, bridge, "brif"))
	for _, port := range ports {
		data, err := os.ReadFile(filepath.Join(sysClassNet, port.Name(), "speed"))
		if err != nil {
			continue
		}
		if v, err := strconv.Atoi(strings.TrimSpace(string(data))); err == nil {
			fastest = max(fastest, v)
		}
	}
	if fastest == 0 {
		return 10000
	}
	return max(fastest, 1000)
}

// clientLimitOps builds the tc commands that add the whole set on a bridge
// without caps. Pure, so the command shape is testable without a router.
func clientLimitOps(bridge string, defaultMbps int, limits []clientLimit) []string {
	var ops []string
	downs, ups := countLimits(limits)
	// Down: an htb root and one class per device. Without a download cap the
	// root stays as it is, its default class would only be one more shaper.
	if downs > 0 {
		rate := strconv.Itoa(defaultMbps) + "mbit"
		ops = append(ops,
			"qdisc add dev "+bridge+" root handle 1: htb default 9999",
			"class add dev "+bridge+" parent 1: classid 1:9999 htb rate "+rate+" ceil "+rate,
		)
	}
	prio := prioClientDown
	for _, l := range limits {
		if l.Down > 0 && l.IP != "" {
			class := "1:" + strconv.Itoa(prio)
			rate := strconv.Itoa(l.Down) + "mbit"
			ops = append(ops,
				"class add dev "+bridge+" parent 1: classid "+class+" htb rate "+rate+" ceil "+rate,
				// Destination IP on the way out of the bridge is upload to the
				// device from the LAN's point of view: bandwidth the device receives.
				"filter add dev "+bridge+" parent 1: protocol ip prio "+strconv.Itoa(prio)+
					" u32 match ip dst "+l.IP+"/32 flowid "+class,
			)
			prio++
		}
	}
	// Up: ingress police on the source IP, one filter per device. The ingress
	// qdisc is added once; the filters identify each device.
	if ups > 0 {
		ops = append(ops, "qdisc add dev "+bridge+" handle ffff: ingress")
	}
	prio = prioClientUp
	for _, l := range limits {
		if l.Up > 0 && l.IP != "" {
			rate := strconv.Itoa(l.Up) + "mbit"
			ops = append(ops,
				"filter add dev "+bridge+" parent ffff: protocol ip prio "+strconv.Itoa(prio)+
					" u32 match ip src "+l.IP+"/32 police rate "+rate+" burst "+policeBurst(l.Up*1000)+" drop",
			)
			prio++
		}
	}
	return ops
}

// ApplyClientLimits validates, stores and applies. It fails closed on a bad
// limit rather than writing half of them.
// tcReady is tcInstalled, swapped by tests so the guard can be checked on a
// machine that happens to have tc.
var tcReady = tcInstalled

func ApplyClientLimits(limits []clientLimit) (ClientLimitsProbe, bool, error) {
	if !tcReady() {
		return ProbeClientLimits(), false, fmt.Errorf("tc is not installed: shaping support has to be installed first")
	}
	clean := make([]clientLimit, 0, len(limits))
	for _, l := range limits {
		n, err := normalizeLimit(l)
		if err != nil {
			return ProbeClientLimits(), false, err
		}
		clean = append(clean, n)
	}
	release, suspended := beginRestriction()
	defer release()
	clientLimitsMu.Lock()
	defer clientLimitsMu.Unlock()
	return applyPlacedLimits(placeClientLimits(clean), suspended)
}

// applyPlacedLimits stores and applies limits that already have the current
// addresses. The caller holds clientLimitsMu and the restrictions lock.
func applyPlacedLimits(clean []clientLimit, suspended bool) (ClientLimitsProbe, bool, error) {
	sort.Slice(clean, func(i, j int) bool { return clean[i].IP < clean[j].IP })
	// Before storing: a cap that cannot be put in place is refused.
	var ops []string
	if !suspended {
		var err error
		if ops, err = planClientLimits(lanBridgeFn(), loadClientLimits(), clean); err != nil {
			return ProbeClientLimits(), false, err
		}
	}
	// Stored first: a limit that is applied but lost on reboot would lie.
	if err := saveClientLimits(clean); err != nil {
		return ProbeClientLimits(), false, err
	}
	if suspended {
		return ProbeClientLimits(), false, nil
	}
	failed := runClientLimitOps(ops)
	return ProbeClientLimits(), failed > 0, nil
}

var (
	// clientLimitsMu keeps the tick from writing back a list that a save from
	// the panel has just replaced. Taken after the restrictions lock.
	clientLimitsMu sync.Mutex
	// clientLimitsTickErr is the last failure logged, not to repeat it every
	// minute. Only the tick uses it.
	clientLimitsTickErr string
)

// placeClientLimits returns the limits with the address each device has now
// (#1782). With no lease the stored address stays, a reboot empties them,
// unless another device has it: then the address is empty and the limit waits
// for its device to come back. A limit without a MAC belongs to its address.
func placeClientLimits(limits []clientLimit) []clientLimit {
	leases, err := ubus.ReadLeases(leasesFilePath)
	if err != nil {
		return limits // no DHCP server here, or nothing leased yet
	}
	saved := make(map[string]string, len(limits))
	for _, l := range limits {
		saved[normalizeMac(l.MAC)] = l.IP
	}
	byMAC, byIP := leasedIPv4(leases, saved)
	placed := slices.Clone(limits)
	for i, l := range placed {
		mac := normalizeMac(l.MAC)
		if mac == "" {
			continue
		}
		if ip := byMAC[mac]; ip != "" {
			placed[i].IP = ip
		} else if byIP[l.IP] != "" {
			placed[i].IP = ""
		}
	}
	return placed
}

// clientLimitsTick moves the limits to the current addresses. tc is left alone
// when none changed.
func clientLimitsTick() {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("netgrip: client limits recovered: %v", r)
		}
	}()
	if len(loadClientLimits()) == 0 || !tcReady() || !hasUplink() {
		return
	}
	release, suspended := beginRestriction()
	defer release()
	if suspended {
		return
	}
	clientLimitsMu.Lock()
	defer clientLimitsMu.Unlock()
	limits := loadClientLimits()
	placed := placeClientLimits(limits)
	if slices.Equal(placed, limits) {
		return
	}
	msg := ""
	if _, failed, err := applyPlacedLimits(placed, false); err != nil {
		msg = err.Error() // nothing stored: the next tick tries again
	} else if failed {
		msg = "tc refused part of them"
	}
	if msg != "" && msg != clientLimitsTickErr {
		log.Printf("netgrip: client limits not moved to the current addresses: %s", msg)
	}
	clientLimitsTickErr = msg
}

// runClientLimitOps runs the commands and returns how many failed.
func runClientLimitOps(ops []string) int {
	failed := 0
	for _, op := range ops {
		args := strings.Fields(op)
		// Something else may have removed the queue in between, so a failed
		// "qdisc del" does not count, nor does "File exists".
		out, err := tcRun(args...)
		if err == nil {
			continue
		}
		if strings.HasPrefix(op, "qdisc del") || strings.Contains(string(out), "File exists") {
			continue
		}
		failed++
	}
	return failed
}

// ClientLimitsEntry is the request row the handler decodes.
type ClientLimitsEntry struct {
	MAC  string `json:"mac,omitempty"`
	IP   string `json:"ip"`
	Down int    `json:"down"`
	Up   int    `json:"up"`
	Name string `json:"name,omitempty"`
}

// ApplyClientLimitsPublic adapts the request shape to the internal one.
func ApplyClientLimitsPublic(entries []ClientLimitsEntry) (ClientLimitsProbe, bool, error) {
	limits := make([]clientLimit, 0, len(entries))
	for _, e := range entries {
		limits = append(limits, clientLimit{MAC: e.MAC, IP: e.IP, Down: e.Down, Up: e.Up, Name: e.Name})
	}
	return ApplyClientLimits(limits)
}

// ApplyClientLimitsAtBoot reapplies the persisted limits. Called by the boot
// hook path right after the per-port rules are restored.
func ApplyClientLimitsAtBoot() {
	// Primero la migracion: mueve los limites del fichero nftables retirado
	// al actual, asi que si queda algo por migrar, loadClientLimits no lo
	// veria todavia.
	migrateNftQoSLimits()
	limits := loadClientLimits()
	if len(limits) == 0 || RestrictionsSuspended() || !tcInstalled() || !hasUplink() {
		return
	}
	if _, _, err := ApplyClientLimits(limits); err != nil {
		log.Printf("netgrip: client limits not applied: %v", err)
	}
}

// migrateNftQoSLimits moves device limits from the removed nftables file to
// tc, once. The old caps stored download and upload in Mbit/s under "Download"
// and "Upload"; a zero direction stays uncapped. Anything already present in
// the new file wins, so a second run is a no-op.
func migrateNftQoSLimits() {
	data, err := os.ReadFile(oldNftQoSFile)
	if err != nil {
		return
	}
	var old []struct {
		MAC      string `json:"mac"`
		IP       string `json:"ip"`
		Download int    `json:"download"`
		Upload   int    `json:"upload"`
	}
	if err := json.Unmarshal(data, &old); err != nil {
		return
	}
	existing := loadClientLimits()
	seen := make(map[string]bool, len(existing))
	for _, l := range existing {
		seen[firstNonEmpty(l.IP, l.MAC)] = true
	}
	changed := false
	for _, o := range old {
		if o.Download <= 0 && o.Upload <= 0 {
			continue
		}
		key := firstNonEmpty(o.IP, o.MAC)
		if seen[key] {
			continue
		}
		existing = append(existing, clientLimit{MAC: o.MAC, IP: o.IP, Down: o.Download, Up: o.Upload})
		seen[key] = true
		changed = true
	}
	if changed {
		_ = saveClientLimits(existing)
	}
	_ = os.Remove(oldNftQoSFile)
	_ = os.Remove("/etc/netgrip/qos_limits.nft")
}

// init applies the persisted limits once the daemon starts. It runs on the
// same boot that starts netgrip, after the bridge exists, so the caps are in
// place without waiting for a manual apply. The restore hook is the second
// path (it also covers the case where the binary starts before the bridge).
// The one-time nftables migration runs first so a device capped with the old
// limiter keeps its cap after the switch to tc.

// ShapingPackages is what an OpenWrt 25.12 box needs for per-device shaping,
// verified against openwrt-25.12/package/kernel/linux/modules/netsupport.mk:
// tc-tiny provides the tc binary, kmod-sched-core builds sch_htb, sch_ingress
// and cls_u32 in, and act_police (the ingress policer used for the upload
// cap) is its own package. ip-full would also carry tc, but it is 150 KiB
// bigger and replaces the ip the firmware already ships.
var ShapingPackages = []string{"tc-tiny", "kmod-sched-core", "kmod-sched-act-police"}

// StartShapingInstall installs the shaping support asynchronously, the same
// job the optional-package flows use. Availability is checked first so the
// answer is a reason instead of a half-installed router.
func StartShapingInstall() (InstallProgress, error) {
	if err := PackagesBusy(); err != nil {
		return InstallProgress{}, err
	}
	avail := availablePackages(ShapingPackages)
	for _, p := range ShapingPackages {
		if !avail[p] {
			return InstallProgress{}, fmt.Errorf("%s is not available in this firmware's feeds", p)
		}
	}
	return StartInstallPackages(ShapingPackages)
}
