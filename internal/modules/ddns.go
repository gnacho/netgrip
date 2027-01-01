package modules

import (
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/gnacho/netgrip/internal/executor"
	"github.com/gnacho/netgrip/internal/ubus"
)

// ddnsEntryName maps a domain to a safe UCI section name.
func ddnsEntryName(domain string) string {
	// OpenWrt UCI section names only tolerate alphanumeric and underscore in
	// practice. Replace everything else with an underscore and collapse.
	safe := regexp.MustCompile(`[^a-zA-Z0-9]+`).ReplaceAllString(domain, "_")
	safe = strings.Trim(safe, "_")
	if safe == "" || (safe[0] >= '0' && safe[0] <= '9') {
		safe = "d" + safe
	}
	return safe
}

// DDNSConfig is the user-provided entry configuration. Password is write-only.
type DDNSConfig struct {
	Enabled     bool   `json:"enabled"`
	ServiceName string `json:"service_name"`
	Domain      string `json:"domain"`
	LookupHost  string `json:"lookup_host"`
	Username    string `json:"username"`
	Password    string `json:"password,omitempty"`
	UseIPv6     bool   `json:"use_ipv6"`
}

// DDNSEntry is a single DDNS service state.
type DDNSEntry struct {
	Section      string `json:"section"`
	Enabled      bool   `json:"enabled"`
	Running      bool   `json:"running"`
	ServiceName  string `json:"service_name"`
	Domain       string `json:"domain"`
	LookupHost   string `json:"lookup_host"`
	Username     string `json:"username"`
	UseIPv6      bool   `json:"use_ipv6"`
	RegisteredIP string `json:"registered_ip"`
	LastUpdate   string `json:"last_update"`
}

// DDNSProbe is the read-only DDNS state.
type DDNSProbe struct {
	Installed bool        `json:"installed"`
	Entries   []DDNSEntry `json:"entries"`
	// WanIP is the current WAN IPv4, shown next to the registered IP so the
	// UI can warn when they diverge.
	WanIP string `json:"wan_ip"`
	// WanIPv6 is the current global WAN IPv6, used when an entry updates IPv6.
	WanIPv6 string `json:"wan_ipv6"`
}

// validDDNSSection reports whether s is a safe UCI section name.
func validDDNSSection(s string) bool {
	return regexp.MustCompile(`^[a-zA-Z0-9_@:-]{1,64}$`).MatchString(s)
}

// ddnsSectionExists is a test seam for uciSectionExists (no uci binary in
// unit tests).
var ddnsSectionExists = uciSectionExists

// ddnsUpdaterPath is a test seam for the ddns-scripts updater (not present
// off the router).
var ddnsUpdaterPath = "/usr/lib/ddns/dynamic_dns_updater.sh"

// ddnsInstalled reports whether ddns-scripts is present.
func ddnsInstalled() bool {
	_, err := os.Stat("/etc/init.d/ddns")
	return err == nil
}

func ddnsServiceRunning(section string) bool {
	out, err := deadlineOutput("pgrep", "-f", "dynamic_dns_updater.sh.*"+section)
	return err == nil && len(strings.TrimSpace(string(out))) > 0
}

// ddnsSections returns the named ddns service sections currently configured.
func ddnsSections() []string {
	out, err := deadlineOutput("uci", "show", "ddns")
	if err != nil {
		return nil
	}
	var sections []string
	seen := make(map[string]bool)
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "ddns.") {
			continue
		}
		// Format: ddns.<section>.option=...
		rest := strings.TrimPrefix(line, "ddns.")
		idx := strings.IndexAny(rest, ".=")
		if idx == -1 {
			continue
		}
		section := rest[:idx]
		if section == "" || seen[section] {
			continue
		}
		seen[section] = true
		sections = append(sections, section)
	}
	return sections
}

func ddnsReadEntry(section string) *DDNSEntry {
	base := "ddns." + section
	if !uciSectionExists(base) {
		return nil
	}
	e := &DDNSEntry{Section: section}
	e.ServiceName = uciGet(base + ".service_name")
	e.Domain = uciGet(base + ".domain")
	e.LookupHost = uciGet(base + ".lookup_host")
	e.Username = uciGet(base + ".username")
	e.UseIPv6 = uciGet(base+".use_ipv6") == "1"
	e.Enabled = uciGet(base+".enabled") == "1"
	e.Running = ddnsServiceRunning(section)
	if data, err := os.ReadFile("/tmp/run/ddns/" + section + ".dat"); err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			if strings.HasPrefix(line, "registered_ip=") {
				e.RegisteredIP = strings.Trim(strings.TrimPrefix(line, "registered_ip="), "'\"")
			}
		}
		if st, err := os.Stat("/tmp/run/ddns/" + section + ".dat"); err == nil {
			e.LastUpdate = st.ModTime().Format(time.RFC3339)
		}
	}
	return e
}

// ProbeDDNS reads all configured DDNS entries. Never includes passwords.
// Only service sections with a domain are listed: the stock ddns-scripts
// example rows ship as service sections, but the global section (no domain)
// is noise (#204).
func ProbeDDNS() *DDNSProbe {
	p := &DDNSProbe{Installed: ddnsInstalled(), Entries: []DDNSEntry{}}
	if !p.Installed {
		return p
	}
	p.WanIP = wanIPv4()
	p.WanIPv6 = wanIPv6()
	for _, section := range ddnsSections() {
		if uciGet("ddns."+section) != "service" {
			continue
		}
		e := ddnsReadEntry(section)
		if e == nil || e.Domain == "" {
			continue
		}
		p.Entries = append(p.Entries, *e)
	}
	return p
}

// ForceDDNSUpdate triggers a one-shot ddns-scripts update for a single
// section and returns fresh DDNS state. ddns-scripts has no force flag: it
// sends an update when the registered IP differs from the current IP or when
// the last-update marker is missing, so removing the marker forces one. The
// updater is started fire-and-forget (the script sleeps check_interval before
// exiting, and procd respawns the instance it replaces).
func ForceDDNSUpdate(section string) (*DDNSProbe, error) {
	if !validDDNSSection(section) {
		return ProbeDDNS(), fmt.Errorf("invalid section name")
	}
	if !ddnsSectionExists("ddns." + section) {
		return ProbeDDNS(), fmt.Errorf("ddns section %q not found", section)
	}
	_ = os.Remove("/tmp/run/ddns/" + section + ".update")
	// Deliberately no deadline: this is fire-and-forget, so a CommandContext
	// would kill the updater when its budget expired (#1046). The child is
	// still waited for, or it would stay a zombie once it exits.
	cmd := exec.Command(ddnsUpdaterPath, "-S", section, "-v", "2")
	if err := cmd.Start(); err != nil {
		return ProbeDDNS(), fmt.Errorf("failed to start ddns updater: %w", err)
	}
	go func() { _ = cmd.Wait() }()
	return ProbeDDNS(), nil
}

func ddnsEntryByDomain(domain string) *DDNSEntry {
	section := ddnsEntryName(domain)
	if uciSectionExists("ddns." + section) {
		return ddnsReadEntry(section)
	}
	// Fallback: scan by domain value in case the naming convention changed.
	for _, s := range ddnsSections() {
		if e := ddnsReadEntry(s); e != nil && e.Domain == domain {
			return e
		}
	}
	return nil
}

// ddnsSnapshot captures /etc/config/ddns for rollback.
func ddnsSnapshot() string {
	if _, err := os.Stat("/etc/config/ddns"); err != nil {
		return ""
	}
	if s, err := executor.Snapshot("ddns"); err == nil {
		return s
	}
	return ""
}

func ddnsRollback(undo *undoLog, snap string) {
	if snap != "" {
		undo.restore("ddns", snap)
	}
	_ = executor.Run(executor.Op{Kind: "initd", Args: []string{"ddns", "reload"}})
}

// UpdateDDNS edits an existing entry in place. The section name is derived
// from the domain, so changing the domain moves it: the old section is
// deleted in the same batch, otherwise the entry would be duplicated and
// later toggles (which look it up by domain) would miss it (#641).
func UpdateDDNS(section string, cfg DDNSConfig) (_ *DDNSProbe, rolledBack bool, err error) {
	var undo undoLog
	defer undo.report(&rolledBack, &err)
	if !validDDNSSection(section) || !ddnsSectionExists("ddns."+section) {
		return ProbeDDNS(), false, fmt.Errorf("ddns section %q not found", section)
	}
	if cfg.Domain == "" || strings.TrimSpace(cfg.ServiceName) == "" {
		return ProbeDDNS(), false, fmt.Errorf("service_name and domain are required")
	}
	target := ddnsEntryName(cfg.Domain)
	if target != section && ddnsSectionExists("ddns."+target) {
		return ProbeDDNS(), false, fmt.Errorf("another entry already uses %s", cfg.Domain)
	}

	snap := ddnsSnapshot()
	ops, err := ddnsEntryOps(cfg, target, target == section || uciSectionExists("ddns."+target))
	if err != nil {
		return ProbeDDNS(), false, err
	}
	if target != section {
		ops = append([]executor.Op{
			{Kind: "uci_delete", Args: []string{"ddns." + section}},
		}, ops...)
	}
	if err := executor.Apply(ops, nil); err != nil {
		ddnsRollback(&undo, snap)
		return ProbeDDNS(), true, err
	}

	if target != section {
		ddnsStopUpdater(section)
	}
	for range 5 {
		probe := ProbeDDNS()
		if entry := findDDNSEntry(probe.Entries, cfg.Domain); entry != nil && entry.Enabled == cfg.Enabled {
			return ProbeDDNS(), false, nil
		}
		time.Sleep(time.Second)
	}
	ddnsRollback(&undo, snap)
	return ProbeDDNS(), true, fmt.Errorf("entry not present after edit, rolled back")
}

// SetDDNS creates or updates a single DDNS entry identified by its domain.
func SetDDNS(cfg DDNSConfig) (_ *DDNSProbe, rolledBack bool, err error) {
	var undo undoLog
	defer undo.report(&rolledBack, &err)
	if cfg.Domain == "" {
		return ProbeDDNS(), false, fmt.Errorf("domain is required")
	}

	section := ddnsEntryName(cfg.Domain)
	hadConfig := uciSectionExists("ddns." + section)
	if !hadConfig {
		if existing := ddnsEntryByDomain(cfg.Domain); existing != nil {
			section = existing.Section
			hadConfig = true
		}
	}
	if cfg.Enabled && cfg.ServiceName == "" && !hadConfig {
		return ProbeDDNS(), false, fmt.Errorf("service_name and domain are required")
	}

	snap := ddnsSnapshot()

	ops, err := ddnsEntryOps(cfg, section, hadConfig)
	if err != nil {
		return ProbeDDNS(), false, err
	}
	if err := executor.Apply(ops, nil); err != nil {
		ddnsRollback(&undo, snap)
		return ProbeDDNS(), true, err
	}

	if !cfg.Enabled {
		ddnsStopUpdater(section)
	}

	ok := func() bool {
		for range 5 {
			probe := ProbeDDNS()
			entry := findDDNSEntry(probe.Entries, cfg.Domain)
			if cfg.Enabled {
				if entry != nil && entry.Enabled && entry.Running {
					return true
				}
			} else if entry == nil || (!entry.Enabled && !entry.Running) {
				return true
			}
			time.Sleep(time.Second)
		}
		return false
	}
	if !ok() {
		ddnsRollback(&undo, snap)
		return ProbeDDNS(), true, fmt.Errorf("healthcheck failed after apply (enabled=%v), rolled back", cfg.Enabled)
	}
	return ProbeDDNS(), false, nil
}

func findDDNSEntry(entries []DDNSEntry, domain string) *DDNSEntry {
	for i, e := range entries {
		if e.Domain == domain {
			return &entries[i]
		}
	}
	return nil
}

// DeleteDDNSSection removes one DDNS entry by its unique section id (#204).
func DeleteDDNSSection(section string) (_ *DDNSProbe, rolledBack bool, err error) {
	var undo undoLog
	defer undo.report(&rolledBack, &err)
	if !validDDNSSection(section) {
		return ProbeDDNS(), false, fmt.Errorf("invalid section name")
	}
	if !uciSectionExists("ddns." + section) {
		return ProbeDDNS(), false, fmt.Errorf("ddns section %q not found", section)
	}
	snap := ddnsSnapshot()
	ops := []executor.Op{
		{Kind: "uci_delete", Args: []string{"ddns." + section}},
		{Kind: "uci_commit", Args: []string{"ddns"}},
		{Kind: "initd", Args: []string{"ddns", "reload"}},
	}
	if err := executor.Apply(ops, nil); err != nil {
		ddnsRollback(&undo, snap)
		return ProbeDDNS(), true, err
	}
	return ProbeDDNS(), false, nil
}

// DeleteDDNS removes every DDNS entry matching a domain (compat path).
func DeleteDDNS(domain string) (_ *DDNSProbe, rolledBack bool, err error) {
	var undo undoLog
	defer undo.report(&rolledBack, &err)
	if domain == "" {
		return ProbeDDNS(), false, fmt.Errorf("domain is required")
	}
	var sections []string
	for _, s := range ddnsSections() {
		if e := ddnsReadEntry(s); e != nil && e.Domain == domain {
			sections = append(sections, s)
		}
	}
	if len(sections) == 0 {
		return ProbeDDNS(), false, fmt.Errorf("ddns entry not found for domain %q", domain)
	}
	snap := ddnsSnapshot()
	var ops []executor.Op
	for _, section := range sections {
		ops = append(ops, executor.Op{Kind: "uci_delete", Args: []string{"ddns." + section}})
	}
	ops = append(ops,
		executor.Op{Kind: "uci_commit", Args: []string{"ddns"}},
		executor.Op{Kind: "initd", Args: []string{"ddns", "reload"}},
	)
	if err := executor.Apply(ops, nil); err != nil {
		ddnsRollback(&undo, snap)
		return ProbeDDNS(), true, err
	}
	return ProbeDDNS(), false, nil
}

// ddnsStopUpdater kills a per-service updater process (best effort).
func ddnsStopUpdater(section string) {
	data, err := os.ReadFile("/tmp/run/ddns/" + section + ".pid")
	if err != nil {
		return
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || pid <= 0 {
		return
	}
	if proc, err := os.FindProcess(pid); err == nil {
		_ = proc.Kill()
	}
}

// uplinkIPv6Network resolves the OpenWrt interface carrying the active IPv6
// default route via ubus, falling back to "wan6" or the primary uplink.
func uplinkIPv6Network() string {
	if n := ubus.ActiveWANIPv6InterfaceName(); n != "" {
		return n
	}
	if uciSectionExists("network.wan6") {
		return "wan6"
	}
	if hasUplink() {
		return uplinkNetwork()
	}
	return ""
}

func ddnsEntryOps(cfg DDNSConfig, section string, hadConfig bool) ([]executor.Op, error) {
	var ops []executor.Op
	set := func(key, value string) {
		ops = append(ops, executor.Op{Kind: "uci_set", Args: []string{key, value}})
	}
	base := "ddns." + section

	if !cfg.Enabled && cfg.ServiceName == "" {
		if hadConfig {
			set(base+".enabled", "0")
			ops = append(ops, executor.Op{Kind: "uci_commit", Args: []string{"ddns"}})
		}
		return ops, nil
	}

	if !ddnsInstalled() {
		ops = append(ops, executor.Op{Kind: "pkg_add", Args: []string{"ddns-scripts"}})
	}
	// Toggling an existing entry back on without sending full form fields keeps
	// its existing provider, IPv6, and HTTPS settings intact.
	if hadConfig && cfg.ServiceName == "" {
		set(base+".enabled", "1")
		ops = append(ops,
			executor.Op{Kind: "uci_commit", Args: []string{"ddns"}},
			executor.Op{Kind: "initd", Args: []string{"ddns", "enable"}},
			executor.Op{Kind: "initd", Args: []string{"ddns", "start"}},
		)
		return ops, nil
	}

	set(base, "service")
	set(base+".service_name", cfg.ServiceName)
	set(base+".domain", cfg.Domain)
	set(base+".username", cfg.Username)
	if cfg.Password != "" {
		set(base+".password", cfg.Password)
	}
	if cfg.LookupHost != "" {
		set(base+".lookup_host", cfg.LookupHost)
	}
	if strings.Contains(strings.ToLower(cfg.ServiceName), "cloudflare") {
		set(base+".use_https", "1")
		set(base+".cacert", "/etc/ssl/certs")
	}
	var netName, fallbackURL string
	if cfg.UseIPv6 {
		set(base+".use_ipv6", "1")
		netName, fallbackURL = uplinkIPv6Network(), "https://api6.ipify.org"
	} else {
		if hadConfig {
			set(base+".use_ipv6", "0")
		}
		if hasUplink() {
			netName = uplinkNetwork()
		}
		fallbackURL = "http://checkip.dyndns.org"
	}
	if netName != "" {
		set(base+".ip_source", "network")
		set(base+".ip_network", netName)
		set(base+".interface", netName)
	} else {
		set(base+".ip_source", "web")
		set(base+".ip_url", fallbackURL)
	}
	if cfg.Enabled {
		set(base+".enabled", "1")
	} else {
		set(base+".enabled", "0")
	}
	ops = append(ops,
		executor.Op{Kind: "uci_commit", Args: []string{"ddns"}},
		executor.Op{Kind: "initd", Args: []string{"ddns", "enable"}},
	)
	if cfg.Enabled {
		ops = append(ops, executor.Op{Kind: "initd", Args: []string{"ddns", "start"}})
	} else {
		ops = append(ops, executor.Op{Kind: "initd", Args: []string{"ddns", "reload"}})
	}
	return ops, nil
}
