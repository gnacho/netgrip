package modules

import (
	"encoding/json"
	"fmt"

	"github.com/gnacho/netgrip/internal/executor"
)

// IPv6 passthrough (#1103). Behind another router, the useful setup is not a
// full DHCPv6 server: the LAN gets the upstream prefix through odhcpd's relay
// mode and the router stops pretending to be the IPv6 authority. GL.iNet's
// firmware ships it on by default and NetGrip did not offer it.
//
// Relay mode is odhcpd's: on the LAN, ra/dhcpv6/ndp set to "relay"; on the
// upstream interface, "master 1". Nothing else changes, so a disable returns
// to the DHCPv6 server settings this panel already writes.
type IPv6PassthroughProbe struct {
	// Available: there is an upstream network section to relay from.
	Available bool `json:"available"`
	// Enabled: the three LAN options are in relay mode and the upstream is
	// marked as master.
	Enabled  bool   `json:"enabled"`
	Upstream string `json:"upstream,omitempty"`
	// Prefix is the delegated prefix read from ubus, empty when the upstream
	// has none (yet): relay mode without a prefix gives the LAN nothing.
	Prefix string `json:"prefix,omitempty"`
}

// ipv6Upstream returns the section to mark as master: wan6 when it exists,
// the active uplink otherwise.
func ipv6Upstream() string {
	if uciSectionExists("network.wan6") {
		return "wan6"
	}
	if n := uplinkNetwork(); n != "" && uciSectionExists("network."+n) {
		return n
	}
	return ""
}

// passthroughEnabled is the pure part: relay mode is the three options on the
// LAN plus the upstream marked as master.
func passthroughEnabled(ra, dhcpv6, ndp, master string) bool {
	return ra == "relay" && dhcpv6 == "relay" && ndp == "relay" && master == "1"
}

// parseWan6Prefix digs the first IPv6 prefix out of a
// `ubus call network.interface.<x> status` payload.
func parseWan6Prefix(raw string) string {
	var st struct {
		PrefixAssignment []struct {
			Address string `json:"address"`
			Mask    int    `json:"mask"`
		} `json:"ipv6-prefix-assignment"`
		Prefix []struct {
			Address string `json:"address"`
			Mask    int    `json:"mask"`
		} `json:"ipv6-prefix"`
	}
	if err := json.Unmarshal([]byte(raw), &st); err != nil {
		return ""
	}
	for _, p := range st.PrefixAssignment {
		if p.Address != "" {
			return fmt.Sprintf("%s/%d", p.Address, p.Mask)
		}
	}
	for _, p := range st.Prefix {
		if p.Address != "" {
			if p.Mask > 0 {
				return fmt.Sprintf("%s/%d", p.Address, p.Mask)
			}
			return p.Address
		}
	}
	return ""
}

// ProbeIPv6Passthrough reads the relay state.
func ProbeIPv6Passthrough() IPv6PassthroughProbe {
	up := ipv6Upstream()
	probe := IPv6PassthroughProbe{Available: up != "", Upstream: up}
	if up == "" {
		return probe
	}
	probe.Enabled = passthroughEnabled(
		uciGet("dhcp.lan.ra"),
		uciGet("dhcp.lan.dhcpv6"),
		uciGet("dhcp.lan.ndp"),
		uciGet("dhcp."+up+".master"),
	)
	if out, err := deadlineOutput("ubus", "call", "network.interface."+up, "status"); err == nil {
		probe.Prefix = parseWan6Prefix(string(out))
	}
	return probe
}

// ipv6PassthroughOps is the write: relay on the LAN, master on the upstream.
// Disabling returns to the DHCPv6 server settings the IPv6 toggle writes, not
// to a blank config.
func ipv6PassthroughOps(upstream string, enable bool) []executor.Op {
	ops := []executor.Op{}
	set := func(key, value string) {
		ops = append(ops, executor.Op{Kind: "uci_set", Args: []string{key, value}})
	}
	if enable {
		set("network.lan.ipv6", "1")
		set("network."+upstream+".ipv6", "1")
		set("dhcp.lan.ra", "relay")
		set("dhcp.lan.dhcpv6", "relay")
		set("dhcp.lan.ndp", "relay")
		set("dhcp."+upstream+".master", "1")
	} else {
		set("dhcp.lan.ra", "server")
		set("dhcp.lan.dhcpv6", "server")
		set("dhcp.lan.ndp", "disabled")
		set("dhcp."+upstream+".master", "0")
	}
	ops = append(ops,
		executor.Op{Kind: "uci_commit", Args: []string{"network"}},
		executor.Op{Kind: "uci_commit", Args: []string{"dhcp"}},
		executor.Op{Kind: "initd", Args: []string{"odhcpd", "enable"}},
		executor.Op{Kind: "initd", Args: []string{"odhcpd", "start"}},
		executor.Op{Kind: "initd", Args: []string{"network", "reload"}},
	)
	if executor.ServiceRunning("dnsmasq") {
		ops = append(ops, executor.Op{Kind: "initd", Args: []string{"dnsmasq", "restart"}})
	}
	return ops
}

// SetIPv6Passthrough applies relay mode with snapshot, healthcheck and
// rollback, the same shape as the IPv6 toggle.
func SetIPv6Passthrough(enable bool) (_ *IPv6PassthroughProbe, rolledBack bool, err error) {
	var undo undoLog
	defer undo.report(&rolledBack, &err)
	InvalidateKey("ipv6")
	up := ipv6Upstream()
	if up == "" {
		return &IPv6PassthroughProbe{}, false, fmt.Errorf("no upstream interface for passthrough")
	}
	if !executor.ServiceEnabled("odhcpd") && !enable {
		return &IPv6PassthroughProbe{Available: true, Upstream: up}, false, fmt.Errorf("odhcpd is not enabled")
	}
	snapNetwork, err := executor.Snapshot("network")
	if err != nil {
		return nil, false, fmt.Errorf("snapshot network: %w", err)
	}
	snapDhcp, err := executor.Snapshot("dhcp")
	if err != nil {
		return nil, false, fmt.Errorf("snapshot dhcp: %w", err)
	}
	wasOdhcpdEnabled := executor.ServiceEnabled("odhcpd")
	wasOdhcpdRunning := executor.ServiceRunning("odhcpd")
	wasDnsmasqRunning := executor.ServiceRunning("dnsmasq")

	if err := executor.Apply(ipv6PassthroughOps(up, enable), nil); err != nil {
		rollbackIPv6(&undo, snapNetwork, snapDhcp, wasOdhcpdEnabled, wasOdhcpdRunning, wasDnsmasqRunning)
		probe := ProbeIPv6Passthrough()
		return &probe, true, err
	}
	probe := ProbeIPv6Passthrough()
	if probe.Enabled != enable {
		rollbackIPv6(&undo, snapNetwork, snapDhcp, wasOdhcpdEnabled, wasOdhcpdRunning, wasDnsmasqRunning)
		after := ProbeIPv6Passthrough()
		return &after, true, fmt.Errorf("passthrough did not reach the requested state, rolled back")
	}
	return &probe, false, nil
}
