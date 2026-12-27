package modules

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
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

// prioClientUp is the priority of the first upload policer; the next ones count up.
const prioClientUp = 20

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
	parts := strings.Split(s, ".")
	if len(parts) != 4 {
		return false
	}
	for _, part := range parts {
		n, err := strconv.Atoi(part)
		if err != nil || n < 0 || n > 255 {
			return false
		}
	}
	return true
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
	active := p.TcInstalled && !RestrictionsSuspended()
	for _, l := range loadClientLimits() {
		p.Limits = append(p.Limits, ClientLimit{
			MAC: l.MAC, Name: l.Name, IP: l.IP, Down: l.Down, Up: l.Up, Active: active,
		})
	}
	return p
}

// hardwareOffloadOn reports whether the firewall was asked for hardware flow
// offloading, which only counts with the software one on.
func hardwareOffloadOn() bool {
	return defaultBool("firewall.@defaults[0].flow_offloading") && defaultBool("firewall.@defaults[0].flow_offloading_hw")
}

// clientLimitOps builds the tc commands for the whole set. Pure, so the
// command shape is testable without a router.
func clientLimitOps(bridge string, limits []clientLimit) []string {
	// Down: a fresh htb root and one class per device, rebuilt from scratch on
	// every apply so a removed device leaves no class behind.
	ops := []string{
		"qdisc del dev " + bridge + " root",
		"qdisc del dev " + bridge + " ingress",
	}
	// Nothing to limit: the two deletes are the whole job. The root and its
	// default class used to follow them anyway, which left a 1000 Mbit shaper
	// on the bridge once the last limit was removed.
	limited := false
	for _, l := range limits {
		if l.IP != "" && (l.Down > 0 || l.Up > 0) {
			limited = true
		}
	}
	if !limited {
		return ops
	}
	ops = append(ops,
		"qdisc add dev "+bridge+" root handle 1: htb default 9999",
		"class add dev "+bridge+" parent 1: classid 1:9999 htb rate 1000mbit ceil 1000mbit",
	)
	prio := 10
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
	// Up: ingress police on the source IP, one filter per device. Any ingress
	// qdisc is added once; the filters identify each device.
	hasUp := false
	for _, l := range limits {
		if l.Up > 0 && l.IP != "" {
			hasUp = true
		}
	}
	if hasUp {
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
	sort.Slice(clean, func(i, j int) bool { return clean[i].IP < clean[j].IP })
	release, suspended := beginRestriction()
	defer release()
	// Stored first: a limit that is applied but lost on reboot would lie.
	if err := saveClientLimits(clean); err != nil {
		return ProbeClientLimits(), false, err
	}
	if suspended {
		return ProbeClientLimits(), false, nil
	}
	failed := runClientLimitOps(LANBridge(), clean)
	return ProbeClientLimits(), failed > 0, nil
}

// runClientLimitOps applies the set and returns how many commands failed.
func runClientLimitOps(bridge string, limits []clientLimit) int {
	failed := 0
	for _, op := range clientLimitOps(bridge, limits) {
		args := strings.Fields(op)
		// A "qdisc del" on a clean bridge fails with "not found"; that is the
		// expected first run, not an error. The ingress qdisc may already
		// exist from a previous apply, so "File exists" is fine too.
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
	_, _, _ = ApplyClientLimits(limits)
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
	avail := availablePackages(ShapingPackages)
	for _, p := range ShapingPackages {
		if !avail[p] {
			return InstallProgress{}, fmt.Errorf("%s is not available in this firmware's feeds", p)
		}
	}
	return StartInstallPackages(ShapingPackages), nil
}
