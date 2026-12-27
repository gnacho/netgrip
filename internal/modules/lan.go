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

func lanApplicable() bool {
	if !executor.ServiceEnabled("dnsmasq") {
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
	d.DNS1, d.DNS2, d.Gateway = dhcpOptionServers()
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

func dhcpLeaseMinutes() int {
	lt := uciGet("dhcp.lan.leasetime")
	for _, unit := range []struct {
		pfx  string
		mult int
	}{
		{"m", 1}, {"h", 60}, {"d", 1440}, {"w", 10080},
	} {
		if strings.HasSuffix(lt, unit.pfx) {
			if n, err := strconv.Atoi(strings.TrimSuffix(lt, unit.pfx)); err == nil {
				return n * unit.mult
			}
		}
	}
	if n, err := strconv.Atoi(lt); err == nil {
		return n
	}
	return 720
}

// dhcpOptionServers extracts DHCP options 3 (gateway) and 6 (DNS) from
// dhcp.lan.dhcp_option, encoded as the GL portal does (e.g. "3,192.168.1.1").
func dhcpOptionServers() (dns1, dns2, gw string) {
	out, err := deadlineOutput("sh", "-c", "uci -q get dhcp.lan.dhcp_option")
	if err != nil {
		return "", "", ""
	}
	return parseDHCPOptionServers(strings.Fields(string(out)))
}

// parseDHCPOptionServers picks the gateway and the DNS servers the form shows
// out of the dhcp_option values. Pure for testability.
func parseDHCPOptionServers(values []string) (dns1, dns2, gw string) {
	for _, opt := range values {
		parts := strings.Split(opt, ",")
		if len(parts) != 2 {
			continue
		}
		switch parts[0] {
		case "3":
			gw = parts[1]
		case "6":
			if dns1 == "" {
				dns1 = parts[1]
			} else {
				dns2 = parts[1]
			}
		}
	}
	return dns1, dns2, gw
}

// SetLAN applies ipaddr/netmask and/or AP isolation (gateway only).
func SetLAN(cfg struct {
	IpAddr      *string `json:"ipaddr,omitempty"`
	Netmask     *string `json:"netmask,omitempty"`
	ApIsolation *bool   `json:"ap_isolation,omitempty"`
}) (*LANConfig, bool, error) {
	if !lanApplicable() {
		return ProbeLAN(), false, fmt.Errorf("LAN settings only apply on the gateway (static IP + dnsmasq)")
	}
	snapNet, err := executor.Snapshot("network")
	if err != nil {
		return ProbeLAN(), false, fmt.Errorf("snapshot network: %w", err)
	}
	snapWifi, _ := executor.Snapshot("wireless")
	rollback := func() {
		_ = executor.Restore("network", snapNet)
		if snapWifi != "" {
			_ = executor.Restore("wireless", snapWifi)
		}
		_ = executor.Run(executor.Op{Kind: "initd", Args: []string{"network", "reload"}})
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
	if cfg.ApIsolation != nil {
		ops = append(ops, apIsolationOps(*cfg.ApIsolation)...)
		changed = true
	}
	if !changed {
		return ProbeLAN(), false, fmt.Errorf("nothing to change")
	}

	if err := executor.Apply(ops, nil); err != nil {
		rollback()
		return ProbeLAN(), true, err
	}
	if changed {
		_ = executor.Run(executor.Op{Kind: "initd", Args: []string{"network", "reload"}})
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
func SetDHCP(cfg DHCPConfig) (*LANConfig, bool, error) {
	if !lanApplicable() {
		return ProbeLAN(), false, fmt.Errorf("DHCP settings only apply on the gateway (static IP + dnsmasq)")
	}
	snap, err := executor.Snapshot("dhcp")
	if err != nil {
		return ProbeLAN(), false, err
	}
	rollback := func() {
		_ = executor.Restore("dhcp", snap)
		_ = executor.Run(executor.Op{Kind: "initd", Args: []string{"dnsmasq", "reload"}})
	}

	if cfg.Start < 0 || cfg.Start > 254 || cfg.Limit < 0 || cfg.Limit > 255 || cfg.Start+cfg.Limit > 255 {
		return ProbeLAN(), false, fmt.Errorf("invalid DHCP range (start 0-254, limit, start+limit <= 255)")
	}
	ops := []executor.Op{
		{Kind: "uci_set", Args: []string{"dhcp.lan.dhcpv4", dhcpv4State(cfg.Enabled)}},
		{Kind: "uci_set", Args: []string{"dhcp.lan.start", strconv.Itoa(cfg.Start)}},
		{Kind: "uci_set", Args: []string{"dhcp.lan.limit", strconv.Itoa(cfg.Limit)}},
		{Kind: "uci_set", Args: []string{"dhcp.lan.leasetime", dhcpLeaseString(cfg.LeaseTime)}},
	}
	optionOps, err := dhcpServerOptions(dhcpOptionValues(), cfg)
	if err != nil {
		return ProbeLAN(), false, err
	}
	ops = append(ops, optionOps...)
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

func dhcpv4State(enabled bool) string {
	if enabled {
		return "server"
	}
	return "disabled"
}

func dhcpLeaseString(minutes int) string {
	if minutes > 0 && minutes%1440 == 0 {
		return fmt.Sprintf("%dh", minutes/60)
	}
	return fmt.Sprintf("%dm", minutes)
}

// dhcpServerOptions plans the dhcp_option changes for the gateway and DNS
// servers in cfg. An option whose values are already the ones asked for is left
// alone; when one changes, only its own `<code>,<value>` entries are replaced.
// The list also holds options the form never shows, so it is never deleted.
func dhcpServerOptions(current []string, cfg DHCPConfig) ([]executor.Op, error) {
	// A scalar option holds several entries in one value, split like the form does.
	dns1, dns2, gw := parseDHCPOptionServers(strings.Fields(strings.Join(current, " ")))
	var ops []executor.Op
	replace := func(code string, servers ...string) error {
		var gone []string
		for _, v := range current {
			// uci del_list drops every copy of a value, so one op each.
			if parts := strings.Split(v, ","); len(parts) == 2 && parts[0] == code && !slices.Contains(gone, v) {
				gone = append(gone, v)
				ops = append(ops, executor.Op{Kind: "uci_del_list", Args: []string{"dhcp.lan.dhcp_option", v}})
			}
		}
		var added []string
		for _, s := range servers {
			if s == "" || slices.Contains(added, s) {
				continue
			}
			if !isIPv4Literal(s) {
				return fmt.Errorf("invalid gateway or DNS server %q (IPv4 address expected)", s)
			}
			added = append(added, s)
			ops = append(ops, executor.Op{Kind: "uci_add_list", Args: []string{"dhcp.lan.dhcp_option", code + "," + s}})
		}
		return nil
	}
	if cfg.Gateway != gw {
		if err := replace("3", cfg.Gateway); err != nil {
			return nil, err
		}
	}
	if cfg.DNS1 != dns1 || cfg.DNS2 != dns2 {
		if err := replace("6", cfg.DNS1, cfg.DNS2); err != nil {
			return nil, err
		}
	}
	return ops, nil
}

// SetReservation adds, edits or removes a static DHCP reservation.
func SetReservation(mac, ip, name string, reserved bool) (*LANConfig, bool, error) {
	if !lanApplicable() {
		return ProbeLAN(), false, fmt.Errorf("reservations only apply on the gateway (static IP + dnsmasq)")
	}
	mac = strings.ToLower(mac)
	if !reMac.MatchString(mac) || (reserved && ip != "" && !reIPv4.MatchString(ip)) {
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
		_ = executor.Restore("dhcp", snap)
		_ = executor.Run(executor.Op{Kind: "initd", Args: []string{"dnsmasq", "reload"}})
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
func UpdateReservation(oldMAC, mac, ip, name string) (*LANConfig, bool, error) {
	if !lanApplicable() {
		return ProbeLAN(), false, fmt.Errorf("reservations only apply on the gateway (static IP + dnsmasq)")
	}
	oldMAC = strings.ToLower(strings.TrimSpace(oldMAC))
	mac = strings.ToLower(strings.TrimSpace(mac))
	if !reMac.MatchString(mac) || !reIPv4.MatchString(ip) || !reMac.MatchString(oldMAC) {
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
		_ = executor.Restore("dhcp", snap)
		_ = executor.Run(executor.Op{Kind: "initd", Args: []string{"dnsmasq", "reload"}})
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
func ClearReservations() (*LANConfig, bool, error) {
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
		_ = executor.Restore("dhcp", snap)
		_ = executor.Run(executor.Op{Kind: "initd", Args: []string{"dnsmasq", "reload"}})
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
