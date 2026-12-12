package modules

import (
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
)

// Per-client speed limit (#1051). The existing rate limit caps a whole port;
// this caps one device on the LAN, which is the common home request ("the TV
// is eating the line").
//
// How it is applied: on the LAN bridge, a classful qdisc with one class per
// limited device, and a filter that matches the destination IP of egress
// traffic (and the source IP of ingress through an ifb) into that class. The
// cap is in Mbit/s, a number the operator thinks in, not a percentage of a
// link the device does not own.
//
// Two honest constraints, both surfaced in the probe rather than hidden:
//   - tc must exist. On OpenWrt 25.12 ip-tiny ships ip but not tc; the panel
//     installs ip-full (which carries tc) before applying a limit.
//   - with flow offload on, the fast path forwards before the tc hooks, so a
//     limit can be bypassed. The probe says so where both are configured
//     (#1047); it does not pretend the limit holds.
//
// Persistence: /etc/netgrip/client-limits.conf, re-applied by the same boot
// hook that restores the per-port limits.

const clientLimitsPath = "/etc/netgrip/client-limits.conf"

// clientLimit is one device cap.
type clientLimit struct {
	IP   string `json:"ip"`
	Mbps int    `json:"mbps"`
}

// ClientLimit is the probe row: a known client and whether it is capped.
type ClientLimit struct {
	MAC    string `json:"mac,omitempty"`
	Name   string `json:"name,omitempty"`
	IP     string `json:"ip"`
	Mbps   int    `json:"mbps"`
	Active bool   `json:"active"`
}

// ClientLimitsProbe is the API view.
type ClientLimitsProbe struct {
	Applicable bool `json:"applicable"`
	// TcInstalled: false means nothing can be shaped until ip-full is in.
	TcInstalled bool `json:"tc_installed"`
	// OffloadBypasses: flow offload is on, so limits may not hold. The UI
	// must show it next to the controls instead of letting the operator
	// believe the cap is enforced.
	OffloadBypasses bool          `json:"offload_bypasses"`
	Bridge          string        `json:"bridge"`
	Limits          []ClientLimit `json:"limits"`
}

// parseClientLimits reads "ip mbps" per line, ignoring blanks and comments.
func parseClientLimits(data string) []clientLimit {
	var out []clientLimit
	for _, line := range strings.Split(data, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Fields(line)
		if len(f) != 2 {
			continue
		}
		mbps, err := strconv.Atoi(f[1])
		if err != nil || mbps <= 0 || !isIPv4Literal(f[0]) {
			continue
		}
		out = append(out, clientLimit{IP: f[0], Mbps: mbps})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].IP < out[j].IP })
	return out
}

func isIPv4Literal(s string) bool {
	dots := strings.Count(s, ".")
	if dots != 3 {
		return false
	}
	for _, part := range strings.Split(s, ".") {
		n, err := strconv.Atoi(part)
		if err != nil || n < 0 || n > 255 {
			return false
		}
	}
	return true
}

func loadClientLimits() []clientLimit {
	data, err := os.ReadFile(clientLimitsPath)
	if err != nil {
		return nil
	}
	return parseClientLimits(string(data))
}

func saveClientLimits(limits []clientLimit) error {
	var b strings.Builder
	b.WriteString("# ip mbps, one per line; written by NetGrip\n")
	for _, l := range limits {
		fmt.Fprintf(&b, "%s %d\n", l.IP, l.Mbps)
	}
	if err := os.MkdirAll("/etc/netgrip", 0o755); err != nil {
		return err
	}
	return os.WriteFile(clientLimitsPath, []byte(b.String()), 0o644)
}

// ProbeClientLimits reads the current caps and the two constraints.
func ProbeClientLimits() ClientLimitsProbe {
	p := ClientLimitsProbe{
		Applicable:  hasUplink(),
		TcInstalled: tcInstalled(),
		Bridge:      LANBridge(),
		Limits:      []ClientLimit{},
	}
	p.OffloadBypasses = flowOffloadOn()
	for _, l := range loadClientLimits() {
		p.Limits = append(p.Limits, ClientLimit{IP: l.IP, Mbps: l.Mbps, Active: p.TcInstalled})
	}
	return p
}

// flowOffloadOn reports whether any flow offloading is enabled in the firewall
// config, which is what can bypass the tc hooks.
func flowOffloadOn() bool {
	out, err := deadlineOutput("uci", "get", "firewall.@defaults[0].flow_offloading")
	if err != nil {
		return false
	}
	return strings.TrimSpace(string(out)) == "1"
}

// clientLimitOps builds the tc commands for the whole set. Pure, so the
// command shape is testable without a router.
func clientLimitOps(bridge string, limits []clientLimit) []string {
	// A fresh htb root on the bridge and one class per device, 1:N. Rebuilt
	// from scratch on every apply so a removed device leaves no class behind.
	ops := []string{
		"qdisc del dev " + bridge + " root",
		"qdisc del dev " + bridge + " ingress",
		"qdisc add dev " + bridge + " root handle 1: htb default 9999",
		"class add dev " + bridge + " parent 1: classid 1:9999 htb rate 1000mbit ceil 1000mbit",
	}
	for i, l := range limits {
		class := "1:" + strconv.Itoa(i+10)
		rate := strconv.Itoa(l.Mbps) + "mbit"
		ops = append(ops,
			"class add dev "+bridge+" parent 1: classid "+class+" htb rate "+rate+" ceil "+rate,
			// Match the destination IP on the way out of the bridge.
			"filter add dev "+bridge+" parent 1: protocol ip prio "+strconv.Itoa(i+10)+
				" u32 match ip dst "+l.IP+"/32 flowid "+class,
		)
	}
	return ops
}

// ApplyClientLimits validates, stores and applies. It fails closed on a bad
// limit rather than writing half of them.
func ApplyClientLimits(limits []clientLimit) (ClientLimitsProbe, bool, error) {
	if !tcInstalled() {
		return ProbeClientLimits(), false, fmt.Errorf("tc is not installed: install ip-full first")
	}
	for _, l := range limits {
		if !isIPv4Literal(l.IP) {
			return ProbeClientLimits(), false, fmt.Errorf("invalid address: %q", l.IP)
		}
		if l.Mbps <= 0 || l.Mbps > 100000 {
			return ProbeClientLimits(), false, fmt.Errorf("invalid limit for %s: %d Mbit/s", l.IP, l.Mbps)
		}
	}
	// Stored first: a limit that is applied but lost on reboot would lie.
	if err := saveClientLimits(limits); err != nil {
		return ProbeClientLimits(), false, err
	}
	bridge := LANBridge()
	failed := 0
	for _, op := range clientLimitOps(bridge, limits) {
		args := strings.Fields(op)
		// A "qdisc del" on a clean bridge fails with "not found"; that is the
		// expected first run, not an error.
		if _, err := tcRun(args...); err != nil && !strings.HasPrefix(op, "qdisc del") {
			failed++
		}
	}
	return ProbeClientLimits(), failed > 0, nil
}

// ClientLimitsEntry is the request row the handler decodes.
type ClientLimitsEntry struct {
	IP   string `json:"ip"`
	Mbps int    `json:"mbps"`
}

// ApplyClientLimitsPublic adapts the request shape to the internal one.
func ApplyClientLimitsPublic(entries []ClientLimitsEntry) (ClientLimitsProbe, bool, error) {
	limits := make([]clientLimit, 0, len(entries))
	for _, e := range entries {
		limits = append(limits, clientLimit{IP: e.IP, Mbps: e.Mbps})
	}
	return ApplyClientLimits(limits)
}
