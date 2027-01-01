package modules

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/gnacho/netgrip/internal/executor"
)

// LANConfig is the read-only LAN + DHCP + reservation state.
type LANConfig struct {
	Applicable   bool          `json:"applicable"`
	IpAddr       string        `json:"ipaddr"`
	Netmask      string        `json:"netmask"`
	ApIsolation  bool          `json:"ap_isolation"`
	Dhcp         DHCPConfig    `json:"dhcp"`
	Reservations []Reservation `json:"reservations"`
}

// DHCPConfig is the per-LAN DHCP server settings.
type DHCPConfig struct {
	Enabled   bool   `json:"enabled"`
	Start     int    `json:"start"`
	Limit     int    `json:"limit"`
	LeaseTime int    `json:"lease_time"` // minutes
	Gateway   string `json:"gateway,omitempty"`
	DNS1      string `json:"dns1,omitempty"`
	DNS2      string `json:"dns2,omitempty"`
}

// Reservation is one static DHCP lease (MAC -> IP).
type Reservation struct {
	MAC  string `json:"mac"`
	IP   string `json:"ip"`
	Name string `json:"name,omitempty"`
	// Managed: la creó NetGrip y por tanto el botón de vaciar la toca. Las
	// que vienen de otro panel o de una migración se ven y se editan, pero no se
	// borran en bloque (#621).
	Managed bool `json:"managed"`
}

// lanReload reloads one of the services behind a LAN change. A var so tests
// run without init scripts.
var lanReload = func(service string) error {
	return executor.Run(executor.Op{Kind: "initd", Args: []string{service, "reload"}})
}

// SetLANReloadForTest swaps lanReload for fn for the duration of the test.
func SetLANReloadForTest(t testT, fn func(service string) error) {
	t.Helper()
	old := lanReload
	lanReload = fn
	t.Cleanup(func() { lanReload = old })
}

func lanApplicable() bool {
	if !serviceEnabledFn("dnsmasq") {
		return false
	}
	return uciGet("network.lan.proto") == "static"
}

// ProbeLAN reads the LAN, DHCP and reservation state.
func ProbeLAN() *LANConfig {
	c := &LANConfig{
		Applicable:   lanApplicable(),
		IpAddr:       uciGet("network.lan.ipaddr"),
		Netmask:      uciGet("network.lan.netmask"),
		Dhcp:         probeDHCP(),
		Reservations: probeReservations(),
	}
	c.ApIsolation = probeApIsolation()
	return c
}

func probeDHCP() DHCPConfig {
	d := DHCPConfig{
		Enabled:   uciGet("dhcp.lan.dhcpv4") == "server",
		LeaseTime: dhcpLeaseMinutes(),
	}
	if v, err := strconv.Atoi(uciGet("dhcp.lan.start")); err == nil {
		d.Start = v
	}
	if v, err := strconv.Atoi(uciGet("dhcp.lan.limit")); err == nil {
		d.Limit = v
	}
	values, _ := dhcpOptionValues()
	d.DNS1, d.DNS2, d.Gateway = parseDHCPOptionServers(values)
	return d
}

func probeApIsolation() bool {
	for _, section := range wifiIfaceSections() {
		if uciGet("wireless."+section+".isolate") == "1" {
			return true
		}
	}
	return false
}

// probeReservations reads every static lease from one `uci show dhcp`. The
// old version ran four `uci get` per host section, and a router with 118 of
// them spent 1.5 s forking uci before Local network could paint (#899).
func probeReservations() []Reservation {
	out, err := deadlineOutput("uci", "show", "dhcp")
	if err != nil {
		return []Reservation{}
	}
	return parseReservations(string(out))
}

// parseReservations turns a `uci show dhcp` dump into the reservation list,
// in the order the hosts are declared. Anonymous sections print as
// `dhcp.@host[0]`, and values come single-quoted.
func parseReservations(uciShow string) []Reservation {
	var order []string
	values := map[string]map[string]string{}
	for _, line := range strings.Split(uciShow, "\n") {
		head, val, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		pkg, rest, ok := strings.Cut(head, ".")
		if !ok || pkg != "dhcp" {
			continue
		}
		section, option, ok := strings.Cut(rest, ".")
		if !ok {
			// `dhcp.<section>=host|dnsmasq|...`: the section declaration.
			if option == "" && section != "" && strings.TrimSpace(val) == "host" {
				order = append(order, section)
			}
			continue
		}
		if section == "" || option == "" {
			continue
		}
		if values[section] == nil {
			values[section] = map[string]string{}
		}
		values[section][option] = unquoteUCI(val)
	}

	list := []Reservation{}
	for _, section := range order {
		mac := strings.ToLower(strings.TrimSpace(values[section]["mac"]))
		ip := values[section]["ip"]
		if mac == "" || ip == "" {
			continue
		}
		list = append(list, Reservation{
			MAC:     mac,
			IP:      ip,
			Name:    values[section]["name"],
			Managed: strings.HasPrefix(section, "netgrip_host_"),
		})
	}
	return list
}

func unquoteUCI(v string) string {
	v = strings.TrimSpace(v)
	if len(v) >= 2 {
		if (v[0] == '\'' && v[len(v)-1] == '\'') || (v[0] == '"' && v[len(v)-1] == '"') {
			return v[1 : len(v)-1]
		}
	}
	return v
}

// dhcpLeaseMinutes reads leasetime the way dnsmasq does: a number with no unit
// is in seconds. An infinite lease is 0, and an absent or unreadable one is the
// 12 h that dnsmasq gets by default.
func dhcpLeaseMinutes() int {
	lt := strings.ToLower(uciGet("dhcp.lan.leasetime"))
	if lt == "infinite" {
		return 0
	}
	seconds := 1
	for unit, s := range map[string]int{"s": 1, "m": 60, "h": 3600, "d": 86400, "w": 604800} {
		if n, ok := strings.CutSuffix(lt, unit); ok {
			lt, seconds = n, s
			break
		}
	}
	n, err := strconv.Atoi(lt)
	if err != nil || n <= 0 {
		return 720
	}
	return max(n*seconds/60, 1)
}

// parseDHCPOptionServers picks the gateway and the DNS servers the form shows
// out of the dhcp_option values. The form has room for two servers. Pure for
// testability.
func parseDHCPOptionServers(values []string) (dns1, dns2, gw string) {
	for _, opt := range values {
		if parts := strings.Split(opt, ","); len(parts) == 2 && parts[0] == "3" {
			gw = parts[1]
		}
	}
	servers, _ := dhcpDNSServers(values)
	if len(servers) > 0 {
		dns1 = servers[0]
	}
	if len(servers) > 1 {
		dns2 = servers[1]
	}
	return dns1, dns2, gw
}

// dhcpDNSServers returns the DNS servers announced to every client, each once
// and in order, and the dhcp_option entries they come from.
func dhcpDNSServers(values []string) (servers, entries []string) {
	for _, v := range values {
		if !isDHCPServerEntry(v) {
			continue
		}
		entries = append(entries, v)
		for _, s := range strings.Split(v, ",")[1:] {
			if s != "" && !slices.Contains(servers, s) {
				servers = append(servers, s)
			}
		}
	}
	return servers, entries
}

// SetLAN applies ipaddr/netmask, AP isolation and/or the DHCP settings (gateway
// only). A new address also goes into the DHCP options that held the old one.
// Whatever fails, all of it goes back.
func SetLAN(cfg struct {
	IpAddr      *string `json:"ipaddr,omitempty"`
	Netmask     *string `json:"netmask,omitempty"`
	ApIsolation *bool   `json:"ap_isolation,omitempty"`

	Dhcp *DHCPConfig `json:"dhcp,omitempty"`
}) (_ *LANConfig, rolledBack bool, err error) {
	var undo undoLog
	defer undo.report(&rolledBack, &err)
	if !lanApplicable() {
		return ProbeLAN(), false, fmt.Errorf("LAN settings only apply on the gateway (static IP + dnsmasq)")
	}
	snapNet, err := executor.Snapshot("network")
	if err != nil {
		return ProbeLAN(), false, fmt.Errorf("snapshot network: %w", err)
	}
	snapWifi, _ := executor.Snapshot("wireless")
	var snapDHCP string
	var dhcpOps []executor.Op
	moved := movedLANAddress(cfg.IpAddr)
	if cfg.Dhcp != nil || LANMoveChangesDHCP(cfg.IpAddr) {
		if snapDHCP, err = executor.Snapshot("dhcp"); err != nil {
			return ProbeLAN(), false, fmt.Errorf("snapshot dhcp: %w", err)
		}
		if cfg.Dhcp != nil {
			dhcpOps, err = dhcpSettingsOps(*cfg.Dhcp, moved)
		} else {
			current, scalar := dhcpOptionValues()
			_, optionOps := moveDHCPOptions(current, moved)
			dhcpOps = append(dhcpOptionListOps(current, scalar, optionOps),
				executor.Op{Kind: "uci_commit", Args: []string{"dhcp"}})
		}
		if err != nil {
			return ProbeLAN(), false, err
		}
	}
	rollback := func() {
		undo.restore("network", snapNet)
		if snapWifi != "" {
			undo.restore("wireless", snapWifi)
		}
		if len(dhcpOps) > 0 {
			undo.restore("dhcp", snapDHCP)
		}
		undo.reloaded(lanReload("network"))
		if len(dhcpOps) > 0 {
			undo.reloaded(lanReload("dnsmasq"))
		}
	}

	var ops []executor.Op
	changed := false
	if cfg.IpAddr != nil && *cfg.IpAddr != "" {
		ops = append(ops, executor.Op{Kind: "uci_set", Args: []string{"network.lan.ipaddr", *cfg.IpAddr}})
		changed = true
	}
	if cfg.Netmask != nil && *cfg.Netmask != "" {
		ops = append(ops, executor.Op{Kind: "uci_set", Args: []string{"network.lan.netmask", *cfg.Netmask}})
		changed = true
	}
	if changed {
		ops = append(ops, executor.Op{Kind: "uci_commit", Args: []string{"network"}})
	}
	ops = append(ops, dhcpOps...)
	if cfg.ApIsolation != nil {
		ops = append(ops, apIsolationOps(*cfg.ApIsolation)...)
		changed = true
	}
	if !changed && cfg.Dhcp == nil {
		return ProbeLAN(), false, fmt.Errorf("nothing to change")
	}

	if err := executor.Apply(ops, nil); err != nil {
		rollback()
		return ProbeLAN(), true, err
	}
	if changed {
		_ = lanReload("network")
	}
	if len(dhcpOps) > 0 {
		// After the network: dnsmasq works out the range from the LAN address.
		if err := lanReload("dnsmasq"); err != nil {
			rollback()
			return ProbeLAN(), true, err
		}
	}
	return ProbeLAN(), false, nil
}

func apIsolationOps(enabled bool) []executor.Op {
	var ops []executor.Op
	val := "0"
	if enabled {
		val = "1"
	}
	for _, section := range wifiIfaceSections() {
		ops = append(ops, executor.Op{Kind: "uci_set", Args: []string{"wireless." + section + ".isolate", val}})
	}
	ops = append(ops, executor.Op{Kind: "uci_commit", Args: []string{"wireless"}})
	for _, radio := range radiosForSections(wifiIfaceSections()) {
		ops = append(ops, executor.Op{Kind: "wifi_reload", Args: []string{radio}})
	}
	return ops
}

// SetDHCP applies the DHCP server settings (gateway only).
func SetDHCP(cfg DHCPConfig) (_ *LANConfig, rolledBack bool, err error) {
	var undo undoLog
	defer undo.report(&rolledBack, &err)
	if !lanApplicable() {
		return ProbeLAN(), false, fmt.Errorf("DHCP settings only apply on the gateway (static IP + dnsmasq)")
	}
	snap, err := executor.Snapshot("dhcp")
	if err != nil {
		return ProbeLAN(), false, err
	}
	rollback := func() {
		undo.restore("dhcp", snap)
		undo.reload(executor.Op{Kind: "initd", Args: []string{"dnsmasq", "reload"}})
	}

	ops, err := dhcpSettingsOps(cfg, lanMove{})
	if err != nil {
		return ProbeLAN(), false, err
	}
	ops = append(ops, executor.Op{Kind: "initd", Args: []string{"dnsmasq", "reload"}})
	if err := executor.Apply(ops, nil); err != nil {
		rollback()
		return ProbeLAN(), true, err
	}
	return ProbeLAN(), false, nil
}

// lanMove is a change of the router's LAN address. Both are empty without one.
type lanMove struct{ from, to string }

func movedLANAddress(ipaddr *string) lanMove {
	if ipaddr == nil || !isIPv4Literal(*ipaddr) {
		return lanMove{}
	}
	// It can carry the prefix length, and be a list.
	from, _, _ := strings.Cut(uciGet("network.lan.ipaddr"), " ")
	from, _, _ = strings.Cut(from, "/")
	if !isIPv4Literal(from) || from == *ipaddr {
		return lanMove{}
	}
	return lanMove{from, *ipaddr}
}

// LANMoveChangesDHCP reports whether moving the router to ipaddr also rewrites
// DHCP options, so that the caller can undo both.
func LANMoveChangesDHCP(ipaddr *string) bool {
	move := movedLANAddress(ipaddr)
	if move.from == "" {
		return false
	}
	current, _ := dhcpOptionValues()
	_, ops := moveDHCPOptions(current, move)
	return len(ops) > 0
}

// moveDHCPOptions points the options that announce the router's old address
// (gateway, DNS, NTP...) at the new one: with the old one, clients lose their
// gateway when the lease renews (#1718). uci can only append, so everything
// from the first change on is written again to keep the order, unless an entry
// could not be written back.
func moveDHCPOptions(current []string, move lanMove) (list []string, ops []executor.Op) {
	if move.from == "" {
		return current, nil
	}
	list = slices.Clone(current)
	first := -1
	for i, v := range list {
		parts := strings.Split(v, ",")
		for j := 1; j < len(parts); j++ {
			if parts[j] == move.from {
				parts[j] = move.to
			}
		}
		if list[i] = strings.Join(parts, ","); list[i] != v && first < 0 {
			first = i
		}
	}
	if first < 0 {
		return current, nil
	}
	var del, add []executor.Op
	for i, v := range list[first:] {
		op := executor.Op{Kind: "uci_add_list", Args: []string{"dhcp.lan.dhcp_option", v}}
		if executor.Validate(op) != nil {
			return moveDHCPOptionsAppending(current, list)
		}
		add = append(add, op)
		if old := current[first+i]; !slices.Contains(current[first:first+i], old) {
			del = append(del, executor.Op{Kind: "uci_del_list", Args: []string{"dhcp.lan.dhcp_option", old}})
		}
	}
	return list, append(del, add...)
}

// moveDHCPOptionsAppending replaces only the entries that differ between
// current and moved. They end up last.
func moveDHCPOptionsAppending(current, moved []string) (list []string, ops []executor.Op) {
	var changed []string
	for i, v := range current {
		if moved[i] == v {
			list = append(list, v)
		} else if !slices.Contains(changed, moved[i]) {
			changed = append(changed, moved[i])
			ops = append(ops,
				executor.Op{Kind: "uci_del_list", Args: []string{"dhcp.lan.dhcp_option", v}},
				executor.Op{Kind: "uci_add_list", Args: []string{"dhcp.lan.dhcp_option", moved[i]}})
		}
	}
	return append(list, changed...), ops
}

// moveDHCPForm does the same for the servers in the form that still show what
// was stored. The old address typed on purpose stays: another router can be
// taking it over.
func moveDHCPForm(cfg DHCPConfig, current []string, move lanMove) DHCPConfig {
	if move.from == "" {
		return cfg
	}
	dns1, dns2, gw := parseDHCPOptionServers(current)
	for _, f := range []struct {
		value  *string
		stored string
	}{{&cfg.DNS1, dns1}, {&cfg.DNS2, dns2}, {&cfg.Gateway, gw}} {
		if *f.value == move.from && f.stored == move.from {
			*f.value = move.to
		}
	}
	return cfg
}

// dhcpSettingsOps plans the write of the DHCP server settings, commit included.
func dhcpSettingsOps(cfg DHCPConfig, move lanMove) ([]executor.Op, error) {
	if cfg.Start < 0 || cfg.Start > 254 || cfg.Limit < 0 || cfg.Limit > 255 || cfg.Start+cfg.Limit > 255 {
		return nil, fmt.Errorf("invalid DHCP range (start 0-254, limit, start+limit <= 255)")
	}
	ops := []executor.Op{
		{Kind: "uci_set", Args: []string{"dhcp.lan.dhcpv4", dhcpv4State(cfg.Enabled)}},
		{Kind: "uci_set", Args: []string{"dhcp.lan.start", strconv.Itoa(cfg.Start)}},
		{Kind: "uci_set", Args: []string{"dhcp.lan.limit", strconv.Itoa(cfg.Limit)}},
	}
	leaseOps, err := dhcpLeaseOps(cfg.LeaseTime)
	if err != nil {
		return nil, err
	}
	ops = append(ops, leaseOps...)
	current, scalar := dhcpOptionValues()
	list, optionOps := moveDHCPOptions(current, move)
	formOps, err := dhcpServerOptions(list, moveDHCPForm(cfg, current, move))
	if err != nil {
		return nil, err
	}
	ops = append(ops, dhcpOptionListOps(current, scalar, append(optionOps, formOps...))...)
	return append(ops, executor.Op{Kind: "uci_commit", Args: []string{"dhcp"}}), nil
}

func dhcpv4State(enabled bool) string {
	if enabled {
		return "server"
	}
	return "disabled"
}

// dhcpLeaseOps plans the write of the lease time. The value the form already
// shows is not written, so saving another field keeps "infinite" or a number of
// seconds as they are. Zero is how an infinite lease reads, it cannot be set.
func dhcpLeaseOps(minutes int) ([]executor.Op, error) {
	if minutes == dhcpLeaseMinutes() {
		return nil, nil
	}
	if minutes <= 0 {
		return nil, fmt.Errorf("invalid lease time %d (minutes, 1 or more)", minutes)
	}
	return []executor.Op{{Kind: "uci_set", Args: []string{"dhcp.lan.leasetime", dhcpLeaseString(minutes)}}}, nil
}

func dhcpLeaseString(minutes int) string {
	if minutes > 0 && minutes%1440 == 0 {
		return fmt.Sprintf("%dh", minutes/60)
	}
	return fmt.Sprintf("%dm", minutes)
}

// dhcpServerOptions plans the dhcp_option changes for the gateway and DNS
// servers in cfg. An option whose values are already the ones asked for is left
// alone; when one changes, only its own entries are replaced. The list also
// holds options the form never shows, so it is never deleted: of those, only
// identical copies go.
//
// dnsmasq hands out only the last entry of an option, so the DNS servers go
// together in one `6,<ip>,<ip>`, also when they were stored one per entry.
func dhcpServerOptions(current []string, cfg DHCPConfig) ([]executor.Op, error) {
	dns1, dns2, gw := parseDHCPOptionServers(current)
	var ops []executor.Op
	list := slices.Clone(current) // what the ops so far leave
	replace := func(entries []string, code string, servers []string) {
		for _, v := range entries {
			// uci del_list drops every copy of a value, so one op each.
			if slices.Contains(list, v) {
				ops = append(ops, executor.Op{Kind: "uci_del_list", Args: []string{"dhcp.lan.dhcp_option", v}})
				list = slices.DeleteFunc(list, func(l string) bool { return l == v })
			}
		}
		if len(servers) > 0 {
			v := code + "," + strings.Join(servers, ",")
			ops = append(ops, executor.Op{Kind: "uci_add_list", Args: []string{"dhcp.lan.dhcp_option", v}})
			list = append(list, v)
		}
	}
	if cfg.Gateway != gw {
		wanted, err := dhcpServerList(cfg.Gateway)
		if err != nil {
			return nil, err
		}
		var entries []string
		for _, v := range current {
			if parts := strings.Split(v, ","); len(parts) == 2 && parts[0] == "3" {
				entries = append(entries, v)
			}
		}
		replace(entries, "3", wanted)
	}
	servers, entries := dhcpDNSServers(current)
	if cfg.DNS1 != dns1 || cfg.DNS2 != dns2 {
		wanted, err := dhcpServerList(cfg.DNS1, cfg.DNS2)
		if err != nil {
			return nil, err
		}
		// The form only shows two: a third one set by hand stays behind them,
		// unless a field is left empty, or it would show up there.
		if cfg.DNS1 != "" && cfg.DNS2 != "" && len(servers) > 2 {
			for _, s := range servers[2:] {
				if isIPv4Literal(s) && !slices.Contains(wanted, s) {
					wanted = append(wanted, s)
				}
			}
		}
		replace(entries, "6", wanted)
	} else if len(entries) > 1 {
		// A value dnsmasq would not take stays as it is: this save is about
		// something else.
		if wanted, err := dhcpServerList(servers...); err == nil {
			replace(entries, "6", wanted)
		}
	}
	return append(ops, dropRepeatedDHCPOptions(list)...), nil
}

// dhcpServerList returns the servers that are set, each once.
func dhcpServerList(servers ...string) ([]string, error) {
	var list []string
	for _, s := range servers {
		if s == "" || slices.Contains(list, s) {
			continue
		}
		if !isIPv4Literal(s) {
			return nil, fmt.Errorf("invalid gateway or DNS server %q (IPv4 address expected)", s)
		}
		list = append(list, s)
	}
	return list, nil
}

// dhcpOptionListOps makes ops work when dhcp_option is a scalar `option`: uci
// del_list does nothing on one, and add_list keeps its whole value as a single
// entry that dnsmasq rejects. It becomes a list first. Without ops it is left
// alone, dnsmasq reads it fine.
func dhcpOptionListOps(current []string, scalar bool, ops []executor.Op) []executor.Op {
	if !scalar || len(ops) == 0 {
		return ops
	}
	list := []executor.Op{{Kind: "uci_delete", Args: []string{"dhcp.lan.dhcp_option"}}}
	for _, v := range current {
		list = append(list, executor.Op{Kind: "uci_add_list", Args: []string{"dhcp.lan.dhcp_option", v}})
	}
	return append(list, ops...)
}

// dropRepeatedDHCPOptions plans the removal of identical dhcp_option entries.
// dnsmasq hands out the last value of an option, so the last copy is the one
// that stays, and in its place: uci can only drop every copy and append, so
// everything from the first repeated entry on is written again in order.
func dropRepeatedDHCPOptions(list []string) []executor.Op {
	from := slices.IndexFunc(list, func(v string) bool {
		return slices.Contains(list[slices.Index(list, v)+1:], v)
	})
	if from < 0 {
		return nil
	}
	var del, add []executor.Op
	for i, v := range list[from:] {
		if slices.Contains(list[from+i+1:], v) {
			continue
		}
		op := executor.Op{Kind: "uci_add_list", Args: []string{"dhcp.lan.dhcp_option", v}}
		if executor.Validate(op) != nil {
			return nil // it could not be written back: better repeated than lost
		}
		add = append(add, op)
		del = append(del, executor.Op{Kind: "uci_del_list", Args: op.Args})
	}
	return append(del, add...)
}

// isDHCPServerEntry reports whether v announces DNS servers to every client:
// "6,<ip>[,<ip>...]" or the same option by name. A tagged entry is for some
// clients only.
func isDHCPServerEntry(v string) bool {
	code, _, _ := strings.Cut(v, ",")
	return code == "6" || code == "option:dns-server"
}

// SetReservation adds, edits or removes a static DHCP reservation.
func SetReservation(mac, ip, name string, reserved bool) (_ *LANConfig, rolledBack bool, err error) {
	var undo undoLog
	defer undo.report(&rolledBack, &err)
	if !lanApplicable() {
		return ProbeLAN(), false, fmt.Errorf("reservations only apply on the gateway (static IP + dnsmasq)")
	}
	mac = strings.ToLower(mac)
	if !reMac.MatchString(mac) || (reserved && ip != "" && !isIPv4Literal(ip)) {
		return ProbeLAN(), false, fmt.Errorf("invalid mac/ip")
	}
	if reserved && ip == "" && strings.TrimSpace(name) == "" {
		return ProbeLAN(), false, fmt.Errorf("invalid mac/ip")
	}
	snap, err := executor.Snapshot("dhcp")
	if err != nil {
		return ProbeLAN(), false, err
	}
	rollback := func() {
		undo.restore("dhcp", snap)
		undo.reload(executor.Op{Kind: "initd", Args: []string{"dnsmasq", "reload"}})
	}
	// Si esa MAC ya tiene reserva (en otro panel o herramienta) se edita la
	// suya: crear otra dejaria dos entradas para el mismo aparato (#621).
	section := reservationSectionForMAC(mac)
	if section == "" {
		section = "netgrip_host_" + strings.ReplaceAll(mac, ":", "")
	}
	base := "dhcp." + section
	var ops []executor.Op
	if reserved {
		ops = append(ops,
			executor.Op{Kind: "uci_set", Args: []string{base, "host"}},
			executor.Op{Kind: "uci_set", Args: []string{base + ".mac", mac}},
		)
		// An empty ip keeps a name-only host alias: no fixed address, and an
		// existing reservation keeps its IP when only the name changes.
		if ip != "" {
			ops = append(ops, executor.Op{Kind: "uci_set", Args: []string{base + ".ip", ip}})
		}
		if name != "" {
			ops = append(ops, executor.Op{Kind: "uci_set", Args: []string{base + ".name", name}})
		}
	} else if uciSectionExists(base) {
		ops = append(ops, executor.Op{Kind: "uci_delete", Args: []string{base}})
	}
	ops = append(ops,
		executor.Op{Kind: "uci_commit", Args: []string{"dhcp"}},
		executor.Op{Kind: "initd", Args: []string{"dnsmasq", "reload"}},
	)
	if err := executor.Apply(ops, nil); err != nil {
		rollback()
		return ProbeLAN(), true, err
	}
	return ProbeLAN(), false, nil
}

// UpdateReservation edits an existing reservation in place: destination IP,
// name and even the MAC. The section keeps its name, so nothing that points at
// it breaks; only the options change (#622).
func UpdateReservation(oldMAC, mac, ip, name string) (_ *LANConfig, rolledBack bool, err error) {
	var undo undoLog
	defer undo.report(&rolledBack, &err)
	if !lanApplicable() {
		return ProbeLAN(), false, fmt.Errorf("reservations only apply on the gateway (static IP + dnsmasq)")
	}
	oldMAC = strings.ToLower(strings.TrimSpace(oldMAC))
	mac = strings.ToLower(strings.TrimSpace(mac))
	if !reMac.MatchString(mac) || !isIPv4Literal(ip) || !reMac.MatchString(oldMAC) {
		return ProbeLAN(), false, fmt.Errorf("invalid mac/ip")
	}
	section := reservationSectionForMAC(oldMAC)
	if section == "" {
		return ProbeLAN(), false, fmt.Errorf("reservation not found")
	}
	if mac != oldMAC && reservationSectionForMAC(mac) != "" {
		return ProbeLAN(), false, fmt.Errorf("that device already has a reservation")
	}

	snap, err := executor.Snapshot("dhcp")
	if err != nil {
		return ProbeLAN(), false, err
	}
	rollback := func() {
		undo.restore("dhcp", snap)
		undo.reload(executor.Op{Kind: "initd", Args: []string{"dnsmasq", "reload"}})
	}

	base := "dhcp." + section
	ops := []executor.Op{
		{Kind: "uci_set", Args: []string{base + ".mac", mac}},
		{Kind: "uci_set", Args: []string{base + ".ip", ip}},
	}
	if strings.TrimSpace(name) == "" {
		ops = append(ops, executor.Op{Kind: "uci_delete", Args: []string{base + ".name"}})
	} else {
		ops = append(ops, executor.Op{Kind: "uci_set", Args: []string{base + ".name", strings.TrimSpace(name)}})
	}
	ops = append(ops,
		executor.Op{Kind: "uci_commit", Args: []string{"dhcp"}},
		executor.Op{Kind: "initd", Args: []string{"dnsmasq", "reload"}},
	)
	if err := executor.Apply(ops, nil); err != nil {
		rollback()
		return ProbeLAN(), true, err
	}
	for _, r := range probeReservations() {
		if r.MAC == mac && r.IP == ip {
			return ProbeLAN(), false, nil
		}
	}
	rollback()
	return ProbeLAN(), true, fmt.Errorf("reservation not present after edit, rolled back")
}

// ClearReservations removes every netgrip_* reservation (gateway only).
func ClearReservations() (_ *LANConfig, rolledBack bool, err error) {
	var undo undoLog
	defer undo.report(&rolledBack, &err)
	if !lanApplicable() {
		return ProbeLAN(), false, fmt.Errorf("reservations only apply on the gateway (static IP + dnsmasq)")
	}
	// Solo las que creó NetGrip: el resto son configuracion del usuario.
	var sections []string
	for _, s := range hostSections() {
		if strings.HasPrefix(s, "netgrip_host_") {
			sections = append(sections, s)
		}
	}
	if len(sections) == 0 {
		return ProbeLAN(), false, nil
	}
	snap, err := executor.Snapshot("dhcp")
	if err != nil {
		return ProbeLAN(), false, err
	}
	rollback := func() {
		undo.restore("dhcp", snap)
		undo.reload(executor.Op{Kind: "initd", Args: []string{"dnsmasq", "reload"}})
	}
	var ops []executor.Op
	for _, s := range sections {
		ops = append(ops, executor.Op{Kind: "uci_delete", Args: []string{"dhcp." + s}})
	}
	ops = append(ops,
		executor.Op{Kind: "uci_commit", Args: []string{"dhcp"}},
		executor.Op{Kind: "initd", Args: []string{"dnsmasq", "reload"}},
	)
	if err := executor.Apply(ops, nil); err != nil {
		rollback()
		return ProbeLAN(), true, err
	}
	return ProbeLAN(), false, nil
}
