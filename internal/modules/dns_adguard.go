package modules

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/gnacho/netgrip/internal/executor"
)

// AdGuard DNS protection (#360): one toggle that hands the network DNS over
// to AdGuard Home and takes it back. Enabling points dnsmasq at the local
// AdGuard listener (127.0.0.1#<port>) with noresolv, after snapshotting the
// previous dnsmasq state to /etc/netgrip/adguard_dns_backup.json (same
// plain-file pattern as quotas.json); a failed healthcheck restores the
// snapshot and restarts dnsmasq. Disabling restores the snapshot, stops the
// adguardhome service and disables its rc.d entry, but keeps the package
// installed. The AdGuard config file is /etc/adguardhome.yaml per the init
// script's -c flag (verified on OpenWrt 24.10); when it does not exist yet
// (first launch, setup wizard pending) NetGrip writes a minimal one that
// keeps the admin UI on :3000 and moves the DNS listener to 5353 so it does
// not fight dnsmasq for :53.

const (
	adGuardDefaultDNSPort = 5353
	adGuardProbeDomain    = "example.com"
)

// Paths as variables so tests can pin them to a temp dir; production keeps
// the on-router locations (verified on OpenWrt 24.10 and 25.12).
var (
	adGuardBackupPath = "/etc/netgrip/adguard_dns_backup.json"
	adGuardConfigPath = "/etc/adguardhome.yaml"
)

// adGuardConfigPath25 is where OpenWrt 25.12 packages keep the config, in
// its own directory owned by the adguardhome user.
const adGuardConfigPath25 = "/etc/adguardhome/adguardhome.yaml"

// adGuardConfigPathNow resolves the config file AdGuard Home actually reads:
// the UCI config_file option when set (25.12 points it at the file's own
// directory), the 25.12 location when it exists, and the 24.10 one
// otherwise. Reads and writes alike go through here: hardcoding the 24.10
// path had the DoH rewrite editing a file the service never opened.
func adGuardConfigPathNow() string {
	if p := uciGet("adguardhome.config.config_file"); p != "" {
		return p
	}
	if _, err := os.Stat(adGuardConfigPath25); err == nil {
		return adGuardConfigPath25
	}
	return adGuardConfigPath
}

// adGuardDNSBackup is the snapshot of the dnsmasq state we take over.
type adGuardDNSBackup struct {
	Version     int      `json:"version"`
	Servers     []string `json:"servers"`      // previous dhcp.@dnsmasq[0].server list
	Noresolv    string   `json:"noresolv"`     // previous value ("" when unset)
	NoresolvSet bool     `json:"noresolv_set"` // whether the option existed at all
	Port        int      `json:"port"`         // AdGuard DNS port the handoff uses
	Created     int64    `json:"created"`
}

// dnsmasqState is the slice of the dnsmasq UCI config the handoff touches.
type dnsmasqState struct {
	servers     []string
	noresolv    string
	noresolvSet bool
}

var (
	reAdGuardForwarder = regexp.MustCompile(`^127\.0\.0\.1#\d+$`)
	reUCIShowLine      = regexp.MustCompile(`^dhcp\.[A-Za-z0-9_]+\.([a-zA-Z_]+)=(.*)$`)
	reQuoted           = regexp.MustCompile(`'([^']*)'`)
)

// parseDnsmasqShow extracts server list and noresolv from the output of
// `uci show dhcp.@dnsmasq[0]`. List options print as one line with one
// quoted value per entry.
func parseDnsmasqShow(out string) dnsmasqState {
	var st dnsmasqState
	for _, line := range strings.Split(out, "\n") {
		m := reUCIShowLine.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		switch m[1] {
		case "server":
			for _, q := range reQuoted.FindAllStringSubmatch(m[2], -1) {
				st.servers = append(st.servers, q[1])
			}
		case "noresolv":
			st.noresolvSet = true
			if q := reQuoted.FindStringSubmatch(m[2]); q != nil {
				st.noresolv = q[1]
			}
		}
	}
	if st.servers == nil {
		st.servers = []string{}
	}
	return st
}

func dnsmasqStateNow() dnsmasqState {
	out, err := deadlineOutput("uci", "show", "dhcp.@dnsmasq[0]")
	if err != nil {
		return dnsmasqState{servers: []string{}}
	}
	return parseDnsmasqShow(string(out))
}

// parseAdGuardDNSPort returns dns.port from an AdGuardHome yaml config, or 0
// when absent or unparseable. Only the dns: block is scanned, so an http:
// port elsewhere never leaks in.
func parseAdGuardDNSPort(data []byte) int {
	inDNS := false
	dnsIndent := -1
	for _, line := range strings.Split(string(data), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		indent := len(line) - len(strings.TrimLeft(line, " "))
		if trimmed == "dns:" {
			inDNS = true
			dnsIndent = indent
			continue
		}
		if !inDNS {
			continue
		}
		if indent <= dnsIndent {
			inDNS = false
			continue
		}
		if rest, ok := strings.CutPrefix(trimmed, "port:"); ok {
			if p, err := strconv.Atoi(strings.TrimSpace(rest)); err == nil && p > 0 && p < 65536 {
				return p
			}
		}
	}
	return 0
}

// adGuardResolvedPort returns the DNS port AdGuard Home listens on: the one
// in its yaml config when present, the conventional 5353 otherwise.
func adGuardResolvedPort() int {
	if data, err := os.ReadFile(adGuardConfigPathNow()); err == nil {
		if p := parseAdGuardDNSPort(data); p > 0 {
			return p
		}
	}
	return adGuardDefaultDNSPort
}

func adGuardMinimalYAML(port int) string {
	return fmt.Sprintf(`http:
  address: 0.0.0.0:3000
dns:
  bind_hosts:
    - 127.0.0.1
  port: %d
`, port)
}

// adGuardMinimalYAMLWithUsers is the config NetGrip writes on first enable:
// the minimal listener setup plus the provisioned web credential (#424), so
// the dashboard on :3000 never shows the setup wizard.
func adGuardMinimalYAMLWithUsers(port int, username, hash string) string {
	return adGuardMinimalYAML(port) + adGuardUsersBlock(username, hash)
}

// planServerListOps builds the UCI ops that turn the dnsmasq server list
// from prev into next. Values are deleted before being re-added so the
// result is exact even when the two lists overlap.
func planServerListOps(prev, next []string) []executor.Op {
	var ops []executor.Op
	for _, v := range prev {
		ops = append(ops, executor.Op{Kind: "uci_del_list", Args: []string{"dhcp.@dnsmasq[0].server", v}})
	}
	for _, v := range next {
		ops = append(ops, executor.Op{Kind: "uci_add_list", Args: []string{"dhcp.@dnsmasq[0].server", v}})
	}
	return ops
}

// planNoresolvOps builds the op that restores noresolv to a previous state.
func planNoresolvOps(st dnsmasqState) []executor.Op {
	if !st.noresolvSet {
		return []executor.Op{{Kind: "uci_delete", Args: []string{"dhcp.@dnsmasq[0].noresolv"}}}
	}
	return []executor.Op{{Kind: "uci_set", Args: []string{"dhcp.@dnsmasq[0].noresolv", st.noresolv}}}
}

func adGuardForwarders(servers []string) []string {
	var out []string
	for _, s := range servers {
		if reAdGuardForwarder.MatchString(s) {
			out = append(out, s)
		}
	}
	return out
}

// adGuardOtherForwarders returns the global dnsmasq servers that are not the
// local AdGuard listener. noresolv=1 only stops dnsmasq from reading
// /etc/resolv.conf: every explicit server is still used, so each of these
// sends part of the DNS traffic around AdGuard (#673). Domain-scoped entries
// (`/example.com/1.1.1.1`) are left alone: they only redirect that domain.
func adGuardOtherForwarders(servers []string) []string {
	out := []string{}
	for _, s := range servers {
		if strings.HasPrefix(s, "/") || reAdGuardForwarder.MatchString(s) {
			continue
		}
		out = append(out, s)
	}
	return out
}

// adGuardProtected reports whether dnsmasq already forwards to a local
// AdGuard listener.
func adGuardProtected(st dnsmasqState) bool {
	return len(adGuardForwarders(st.servers)) > 0
}

func loadAdGuardBackup() *adGuardDNSBackup {
	data, err := os.ReadFile(adGuardBackupPath)
	if err != nil {
		return nil
	}
	var b adGuardDNSBackup
	if json.Unmarshal(data, &b) != nil || b.Version != 1 {
		return nil
	}
	return &b
}

func saveAdGuardBackup(b *adGuardDNSBackup) error {
	if err := os.MkdirAll(filepath.Dir(adGuardBackupPath), 0o750); err != nil {
		return err
	}
	data, err := json.MarshalIndent(b, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(adGuardBackupPath, data, 0o600)
}

// dnsLookupWorks is the healthcheck: a real recursive query through the
// resolver that listens on 127.0.0.1:53 (dnsmasq), with a 5s timeout and a
// second try while dnsmasq settles after its restart.
func dnsLookupWorks() bool {
	for i := 0; i < 2; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		err := exec.CommandContext(ctx, "nslookup", adGuardProbeDomain, "127.0.0.1").Run()
		cancel()
		if err == nil {
			return true
		}
		if i == 0 {
			time.Sleep(time.Second)
		}
	}
	return false
}

// adGuardReady polls the healthcheck until AdGuard answers through dnsmasq.
// A cold AdGuardHome start takes ~17s on a mipsle router to reach the first
// DNS answer (auth module, filters, listeners), far beyond the single
// healthcheck window; without this wait the enable rolled back exactly when
// the service was about to come up. Bounded at ~60s, then the caller rolls
// back.
func adGuardReady() bool {
	for i := 0; i < 25; i++ {
		if dnsLookupWorks() {
			return true
		}
		time.Sleep(2 * time.Second)
	}
	return false
}

// adGuardApplyDNS commits a dnsmasq state and restarts the service; used for
// both the change itself and its rollback.
func adGuardApplyDNS(st dnsmasqState) error {
	cur := dnsmasqStateNow()
	ops := planServerListOps(cur.servers, st.servers)
	ops = append(ops, planNoresolvOps(st)...)
	ops = append(ops,
		executor.Op{Kind: "uci_commit", Args: []string{"dhcp"}},
		executor.Op{Kind: "initd", Args: []string{"dnsmasq", "restart"}},
	)
	return executor.Apply(ops, nil)
}

// AdGuardProtection enables or disables the full DNS handoff (#360). The
// confirm gate lives in the HTTP handler, like the banip uninstall.
func AdGuardProtection(enable bool) (*DNSConfig, bool, error) {
	if !dnsApplicable() {
		return ProbeDNS(), false, fmt.Errorf("DNS protection only applies on the gateway (dnsmasq)")
	}
	if !pkgInstalled("adguardhome") {
		return ProbeDNS(), false, fmt.Errorf("adguardhome is not installed")
	}
	if vpnOutEnabled() {
		return ProbeDNS(), false, fmt.Errorf("the outgoing VPN resolves the names now. Switch it off to change this")
	}
	st := dnsmasqStateNow()
	if enable {
		return adGuardEnable(st)
	}
	return adGuardDisable(st)
}

// AdGuardDropForwarders removes the dnsmasq global forwarders that are not the
// local AdGuard listener (#673). Without it the panel claims AdGuard filters
// everything while an explicit 1.1.1.1 in the list keeps taking queries.
func AdGuardDropForwarders() (*DNSConfig, bool, error) {
	if !dnsApplicable() {
		return ProbeDNS(), false, fmt.Errorf("DNS protection only applies on the gateway (dnsmasq)")
	}
	st := dnsmasqStateNow()
	if !adGuardProtected(st) {
		return ProbeDNS(), false, fmt.Errorf("dnsmasq does not forward to AdGuard yet")
	}
	extra := adGuardOtherForwarders(st.servers)
	if len(extra) == 0 {
		return ProbeDNS(), false, nil
	}

	restart := []executor.Op{
		{Kind: "uci_commit", Args: []string{"dhcp"}},
		{Kind: "initd", Args: []string{"dnsmasq", "restart"}},
	}
	var ops []executor.Op
	for _, v := range extra {
		ops = append(ops, executor.Op{Kind: "uci_del_list", Args: []string{"dhcp.@dnsmasq[0].server", v}})
	}
	ops = append(ops, restart...)

	if err := executor.Apply(ops, nil); err != nil {
		var undo []executor.Op
		for _, v := range extra {
			undo = append(undo, executor.Op{Kind: "uci_add_list", Args: []string{"dhcp.@dnsmasq[0].server", v}})
		}
		undo = append(undo, restart...)
		_ = executor.Apply(undo, nil)
		return ProbeDNS(), true, err
	}

	if st := dnsmasqStateNow(); len(adGuardOtherForwarders(st.servers)) > 0 {
		return ProbeDNS(), false, fmt.Errorf("dnsmasq still lists forwarders other than AdGuard")
	}
	return ProbeDNS(), false, nil
}

func adGuardEnable(st dnsmasqState) (*DNSConfig, bool, error) {
	if adGuardProtected(st) {
		return ProbeDNS(), false, fmt.Errorf("DNS protection is already active")
	}
	port := adGuardResolvedPort()

	// The AdGuard config may not exist yet (first launch defers to the web
	// wizard, which cannot finish because dnsmasq owns :53). Write a minimal
	// config that moves the DNS listener to the handoff port, with the web
	// credential provisioned so the dashboard skips its setup wizard (#424).
	cfgPath := adGuardConfigPathNow()
	wroteYAML := false
	removeCred := false
	var restoreYAML []byte
	if _, err := os.Stat(cfgPath); os.IsNotExist(err) {
		_ = executor.Run(executor.Op{Kind: "initd", Args: []string{"adguardhome", "stop"}})
		password, err := randomAdGuardPassword()
		if err != nil {
			return ProbeDNS(), false, err
		}
		hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
		if err != nil {
			return ProbeDNS(), false, err
		}
		if err := os.MkdirAll(filepath.Dir(cfgPath), 0o700); err != nil {
			return ProbeDNS(), false, fmt.Errorf("creating %s: %w", filepath.Dir(cfgPath), err)
		}
		if err := os.WriteFile(cfgPath, []byte(adGuardMinimalYAMLWithUsers(port, adGuardAdminUser, string(hash))), 0o600); err != nil {
			return ProbeDNS(), false, fmt.Errorf("writing %s: %w", cfgPath, err)
		}
		if err := saveAdGuardCred(&adGuardCredFile{Username: adGuardAdminUser, Password: password}); err != nil {
			_ = os.Remove(cfgPath)
			return ProbeDNS(), false, fmt.Errorf("storing the AdGuard credential: %w", err)
		}
		wroteYAML = true
		removeCred = true
	} else if data, err := os.ReadFile(cfgPath); err == nil && len(parseAdGuardUsers(data)) == 0 {
		// Pre-existing config with no credentials: written by an older
		// NetGrip, or an AdGuard that never finished its setup wizard.
		// Provision into it, keeping the previous content for the rollback.
		_ = executor.Run(executor.Op{Kind: "initd", Args: []string{"adguardhome", "stop"}})
		if _, err := adGuardProvisionUsers(); err != nil {
			return ProbeDNS(), false, fmt.Errorf("provisioning AdGuard credentials: %w", err)
		}
		restoreYAML = data
		removeCred = true
	}

	backup := &adGuardDNSBackup{
		Version:     1,
		Servers:     st.servers,
		Noresolv:    st.noresolv,
		NoresolvSet: st.noresolvSet,
		Port:        port,
		Created:     time.Now().Unix(),
	}
	if err := saveAdGuardBackup(backup); err != nil {
		return ProbeDNS(), false, fmt.Errorf("saving dnsmasq backup: %w", err)
	}

	ops := []executor.Op{
		{Kind: "initd", Args: []string{"adguardhome", "enable"}},
		{Kind: "initd", Args: []string{"adguardhome", "start"}},
	}
	ops = append(ops, planServerListOps(st.servers, []string{fmt.Sprintf("127.0.0.1#%d", port)})...)
	ops = append(ops,
		executor.Op{Kind: "uci_set", Args: []string{"dhcp.@dnsmasq[0].noresolv", "1"}},
		executor.Op{Kind: "uci_commit", Args: []string{"dhcp"}},
		executor.Op{Kind: "initd", Args: []string{"dnsmasq", "restart"}},
	)
	if err := executor.Apply(ops, nil); err != nil {
		adGuardEnableRollback(st, wroteYAML, restoreYAML, removeCred)
		return ProbeDNS(), true, err
	}
	if !adGuardReady() {
		adGuardEnableRollback(st, wroteYAML, restoreYAML, removeCred)
		return ProbeDNS(), true, fmt.Errorf("dns healthcheck failed, restored the previous DNS config")
	}
	return ProbeDNS(), false, nil
}

// adGuardEnableRollback puts dnsmasq back to the state captured in st and
// undoes whatever the enable did to the AdGuard side: the config NetGrip
// created is removed again, users provisioned into a pre-existing config are
// reverted from the saved content, and the stored credential goes with them,
// so the router is exactly where it started.
func adGuardEnableRollback(st dnsmasqState, removeYAML bool, restoreYAML []byte, removeCred bool) {
	_ = adGuardApplyDNS(st)
	cfgPath := adGuardConfigPathNow()
	if removeYAML {
		_ = os.Remove(cfgPath)
	} else if restoreYAML != nil {
		_ = os.WriteFile(cfgPath, restoreYAML, 0o600)
	}
	if removeCred {
		_ = os.Remove(adGuardCredPath)
	}
	_ = executor.Run(executor.Op{Kind: "initd", Args: []string{"adguardhome", "stop"}})
	_ = os.Remove(adGuardBackupPath)
}

func adGuardDisable(st dnsmasqState) (*DNSConfig, bool, error) {
	backup := loadAdGuardBackup()
	if backup == nil && !adGuardProtected(st) {
		return ProbeDNS(), false, fmt.Errorf("DNS protection is not active")
	}

	// Target dnsmasq state: the backup when we took one; otherwise drop only
	// the local AdGuard forwarders and the noresolv we would have set.
	target := dnsmasqState{servers: []string{}}
	if backup != nil {
		target.servers = backup.Servers
		target.noresolv = backup.Noresolv
		target.noresolvSet = backup.NoresolvSet
	} else {
		for _, s := range st.servers {
			if !reAdGuardForwarder.MatchString(s) {
				target.servers = append(target.servers, s)
			}
		}
	}

	// Restore DNS first, then take AdGuard itself out; the network keeps
	// resolving throughout.
	if err := adGuardApplyDNS(target); err != nil {
		return ProbeDNS(), true, err
	}
	// #671: the client redirect points at AdGuard, so it has to go before the
	// service stops or every client is left asking a dead resolver.
	if fw := adguardClientsFirewallShow(); fw != "" {
		sections := parseUCIShow(fw, "firewall")
		_, hasRedirect := sections[adguardClientsRedirect]
		_, hasAllow := sections[adguardClientsAllow]
		if rm := adGuardClientsOps(false, adGuardResolvedPort(), "", hasRedirect, hasAllow); len(rm) > 0 {
			if err := executor.Apply(rm, nil); err != nil {
				_ = adGuardApplyDNS(st)
				return ProbeDNS(), true, err
			}
		}
	}
	ops := []executor.Op{
		{Kind: "initd", Args: []string{"adguardhome", "stop"}},
		{Kind: "initd", Args: []string{"adguardhome", "disable"}},
	}
	if err := executor.Apply(ops, nil); err != nil {
		_ = adGuardApplyDNS(st)
		return ProbeDNS(), true, err
	}
	if !dnsLookupWorks() {
		_ = adGuardApplyDNS(st)
		_ = executor.Run(executor.Op{Kind: "initd", Args: []string{"adguardhome", "start"}})
		_ = executor.Run(executor.Op{Kind: "initd", Args: []string{"adguardhome", "enable"}})
		return ProbeDNS(), true, fmt.Errorf("dns healthcheck failed, protection restored")
	}
	// Only drop the backup once the restore has passed the healthcheck.
	_ = os.Remove(adGuardBackupPath)
	return ProbeDNS(), false, nil
}
