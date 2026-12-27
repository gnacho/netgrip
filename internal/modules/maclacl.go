package modules

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/vishvananda/netlink"
	"golang.org/x/sys/unix"
)

// Per-port MAC lists, enforced in `table netdev netgrip_acl` with one ingress
// chain per port. Up to #1687 they were written to `table bridge netgrip_acl`
// in chains without a hook, which the kernel accepts and never runs, so no
// list ever blocked anything. A hooked chain in the bridge family needs
// kmod-nft-bridge, which stock OpenWrt does not ship; netdev ingress needs
// nothing extra.
//
// The hook runs in the CPU. Traffic a hardware switch forwards between two of
// its own ports may never get there, and is not filtered.

// var so tests can point it at a temporary file.
var macAclPath = "/etc/netgrip/mac-acl.json"

const (
	macACLTable = "netgrip_acl"
	// Before the software flow offload, which hooks the same devices at 0 and
	// would keep forwarding the connections a blocked device already had.
	macACLPriority = -10
)

// macACLMu serialises the read-modify-write of the file. Taken after the
// restrictions lock, like every module mutex.
var macACLMu sync.Mutex

type MACACLPort struct {
	Port string   `json:"port"`
	Mode string   `json:"mode" tsenum:"off|allow|deny"`
	MACs []string `json:"macs"`
	// Pending: an allow list saved while the lists were not enforced. It
	// blocks nobody until the user saves it again.
	Pending bool `json:"pending"`
}

type MACACLProbe struct {
	Applicable bool         `json:"applicable"`
	Ports      []MACACLPort `json:"ports"`
}

type MACACLSetRequest struct {
	Port string   `json:"port"`
	Mode string   `json:"mode"`
	MACs []string `json:"macs"`
	// AcceptLockout saves a list that blocks the device asking for it.
	AcceptLockout bool `json:"accept_lockout"`
	// ClientIP comes from the connection, never from the body.
	ClientIP string `json:"-"`
}

// macACLEntry is one list in the file. Files from before #1687 have no
// Confirmed field. A deny list is applied anyway, because it only touches the
// devices somebody listed. An allow list cuts everybody else off, and it was
// saved when it had no effect, so it waits for the user.
type macACLEntry struct {
	Port      string   `json:"port"`
	Mode      string   `json:"mode"`
	MACs      []string `json:"macs"`
	Confirmed bool     `json:"confirmed,omitempty"`
}

func (e macACLEntry) pending() bool { return e.Mode == "allow" && !e.Confirmed }

// blocks tells whether the rules of this list drop what mac sends, by the same
// criteria as macACLRules: a pending list, or one without a valid address, is
// not applied.
func (e macACLEntry) blocks(mac string) bool {
	macs, _ := normalizeMACList(e.MACs)
	if len(macs) == 0 || e.pending() {
		return false
	}
	switch e.Mode {
	case "allow":
		return !slices.Contains(macs, mac)
	case "deny":
		return slices.Contains(macs, mac)
	}
	return false
}

// MACACLInputError is a request that cannot be saved as it is.
type MACACLInputError struct{ msg string }

func (e *MACACLInputError) Error() string { return e.msg }

// MACACLLockoutError is a list that would block the device asking for it.
type MACACLLockoutError struct{ MAC, Port string }

func (e *MACACLLockoutError) Error() string {
	return fmt.Sprintf("the list for %s blocks %s, the device this request comes from: send accept_lockout to save it anyway", e.Port, e.MAC)
}

// Seams for the tests: nft and the ports of a router are not on a dev machine.
var (
	applyMACACLRulesFn = applyMACACLRules
	macACLPortsFn      = macACLPorts
	macACLLivePortsFn  = bridgePortsOf
	netdevExistsFn     = func(name string) bool {
		_, err := os.Stat("/sys/class/net/" + name)
		return err == nil
	}
	macACLClientMACFn = neighbourMACForIP
)

// macACLPorts is the ports a list can be on: the ones the LAN bridge has in
// the configuration, which already counts at boot, before the bridge is up,
// and the ones it has now. A port an interface uses by itself is left out,
// since the running bridge still shows it for a moment after it becomes the
// WAN, and an allow list there would cut the uplink.
func macACLPorts() map[string]bool {
	sections := networkSections()
	bridge := LANBridge()
	ports := configuredBridgePorts(sections, bridge)
	for port := range macACLLivePortsFn(bridge) {
		if _, used := portUserInterface(sections, port, ""); !used {
			ports[port] = true
		}
	}
	return ports
}

func ProbeMACACL() MACACLProbe {
	portMap := macACLPortsFn()
	if len(portMap) == 0 {
		return MACACLProbe{Applicable: false, Ports: []MACACLPort{}}
	}
	saved := map[string]macACLEntry{}
	for _, e := range loadMACACLs() {
		saved[e.Port] = e
	}
	ports := make([]MACACLPort, 0, len(portMap))
	for port := range portMap {
		p := MACACLPort{Port: port, Mode: "off", MACs: []string{}}
		if e, ok := saved[port]; ok {
			p.Mode, p.Pending = e.Mode, e.pending()
			p.MACs = append(p.MACs, e.MACs...)
		}
		ports = append(ports, p)
	}
	sort.Slice(ports, func(i, j int) bool { return ports[i].Port < ports[j].Port })
	return MACACLProbe{Applicable: true, Ports: ports}
}

// macACLEntryFrom checks a request and returns what it saves. Nothing else of
// the request reaches the file or nft.
func macACLEntryFrom(req MACACLSetRequest) (macACLEntry, error) {
	e := macACLEntry{Port: req.Port, Mode: req.Mode, Confirmed: true}
	if req.Port == "" {
		return e, &MACACLInputError{"port required"}
	}
	if req.Mode != "off" && req.Mode != "allow" && req.Mode != "deny" {
		return e, &MACACLInputError{"mode must be off, allow or deny"}
	}
	if req.Mode == "off" {
		return e, nil // only removes, also a port that is gone
	}
	if !validNetdevName(req.Port) || !macACLPortsFn()[req.Port] {
		return e, &MACACLInputError{fmt.Sprintf("%q is not a port of the LAN bridge", req.Port)}
	}
	macs, err := normalizeMACList(req.MACs)
	if err != nil {
		return e, &MACACLInputError{err.Error()}
	}
	if len(macs) == 0 {
		return e, &MACACLInputError{"the list has no MAC addresses"}
	}
	e.MACs = macs
	return e, nil
}

// normalizeMACList returns the valid addresses once each, and an error about
// the ones that are not.
func normalizeMACList(in []string) ([]string, error) {
	var out []string
	var errs []error
	seen := map[string]bool{}
	for _, raw := range in {
		mac, err := normalizePortMAC(raw)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if mac != "" && !seen[mac] {
			seen[mac] = true
			out = append(out, mac)
		}
	}
	return out, errors.Join(errs...)
}

func SetMACACL(req MACACLSetRequest) error {
	entry, err := macACLEntryFrom(req)
	if err != nil {
		return err
	}
	if !req.AcceptLockout {
		if mac := macACLLocksOut(entry, req.ClientIP); mac != "" {
			return &MACACLLockoutError{MAC: mac, Port: entry.Port}
		}
	}

	release, suspended := beginRestriction()
	defer release()
	macACLMu.Lock()
	defer macACLMu.Unlock()
	previous := loadMACACLs()
	acls := make([]macACLEntry, 0, len(previous)+1)
	for _, e := range previous {
		if e.Port != entry.Port {
			acls = append(acls, e)
		}
	}
	if entry.Mode != "off" {
		acls = append(acls, entry)
	}

	if err := saveMACACLs(acls); err != nil {
		return err
	}
	if suspended {
		return nil
	}
	if err := applyMACACLRulesFn(acls); err != nil {
		// The file and the rules go back together: a saved ACL whose rules
		// never applied would read as enforced while nothing is.
		return fmt.Errorf("apply rules: %w (reverted)",
			errors.Join(err, saveMACACLs(previous), applyMACACLRulesFn(previous)))
	}
	return nil
}

// macACLLocksOut returns the MAC of the device at clientIP when the list
// blocks it. A device known to be on another port is not affected; one whose
// port nobody knows may be, so it counts, and so does one on the network of the
// WAN side: one question too many. Without a MAC (a VPN, a routed network) the
// device does not come in through a LAN port and there is nothing to say.
func macACLLocksOut(e macACLEntry, clientIP string) string {
	if e.Mode == "off" || clientIP == "" {
		return ""
	}
	mac := strings.ToLower(macACLClientMACFn(clientIP))
	if mac == "" {
		return ""
	}
	listed := false
	for _, m := range e.MACs {
		listed = listed || m == mac
	}
	if listed == (e.Mode == "allow") {
		return ""
	}
	elsewhere := false
	for port, macs := range bridgeFdb() {
		for _, m := range macs {
			if strings.EqualFold(m, mac) {
				if port == e.Port {
					return mac
				}
				elsewhere = true
			}
		}
	}
	if elsewhere {
		return ""
	}
	return mac
}

// neighbourMACForIP is clientMACForIP for IPv6 too: the ARP table only has
// IPv4, and a browser on the LAN may well have come in over IPv6.
func neighbourMACForIP(ip string) string {
	if mac := clientMACForIP(ip); mac != "" {
		return mac
	}
	addr, _, _ := strings.Cut(ip, "%")
	want := net.ParseIP(addr)
	if want == nil || want.To4() != nil {
		return ""
	}
	neighs, err := netlink.NeighList(0, unix.AF_INET6)
	if err != nil && !errors.Is(err, netlink.ErrDumpInterrupted) {
		return ""
	}
	for _, n := range neighs {
		if n.IP.Equal(want) && len(n.HardwareAddr) == 6 {
			return n.HardwareAddr.String()
		}
	}
	return ""
}

func loadMACACLs() []macACLEntry {
	data, err := os.ReadFile(macAclPath)
	if err != nil {
		return nil
	}
	var acls []macACLEntry
	if err := json.Unmarshal(data, &acls); err != nil {
		log.Printf("netgrip: mac acl: %s: %v", macAclPath, err)
		return nil
	}
	return acls
}

func saveMACACLs(acls []macACLEntry) error {
	if err := os.MkdirAll(filepath.Dir(macAclPath), 0755); err != nil {
		return err
	}
	if acls == nil {
		acls = []macACLEntry{}
	}
	data, err := json.MarshalIndent(acls, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(macAclPath, data)
}

// RestoreMACACL applies the saved lists, at boot and whenever the ports of the
// bridge change.
func RestoreMACACL() error {
	if _, err := os.Stat(macAclPath); err != nil {
		return nil // never used
	}
	release, suspended := beginRestriction()
	defer release()
	if suspended {
		return nil
	}
	macACLMu.Lock()
	defer macACLMu.Unlock()
	return applyMACACLRulesFn(loadMACACLs())
}

// SyncMACACL is RestoreMACACL for the callers that can only log the error.
func SyncMACACL() {
	if err := RestoreMACACL(); err != nil {
		log.Printf("netgrip: mac acl: %v", err)
	}
}

// macACLRules renders the lists as one nft transaction: the old table goes and
// the new one comes in the same commit, so there is no moment without rules,
// and a file nft rejects changes nothing. It returns "" when no list is to be
// applied, and what it left out: one device that does not exist makes nft
// reject the file with the lists of all the others.
func macACLRules(acls []macACLEntry, ports map[string]bool, exists func(string) bool) (rules string, skipped []string) {
	var chains strings.Builder
	done := map[string]bool{}
	for _, e := range acls {
		if (e.Mode != "allow" && e.Mode != "deny") || len(e.MACs) == 0 || done[e.Port] {
			continue
		}
		done[e.Port] = true
		switch {
		case e.pending():
			skipped = append(skipped, e.Port+": the allow list is waiting to be confirmed in the panel")
			continue
		case !validNetdevName(e.Port) || !ports[e.Port]:
			skipped = append(skipped, fmt.Sprintf("%q is not a port of the LAN bridge", e.Port))
			continue
		case !exists(e.Port):
			skipped = append(skipped, e.Port+": there is no such port")
			continue
		}
		macs, err := normalizeMACList(e.MACs)
		if err != nil {
			skipped = append(skipped, fmt.Sprintf("%s: %v", e.Port, err))
		}
		if len(macs) == 0 {
			continue
		}
		match := "=="
		if e.Mode == "allow" {
			match = "!="
		}
		fmt.Fprintf(&chains, "\tchain %s {\n", macACLChain(e.Port))
		fmt.Fprintf(&chains, "\t\ttype filter hook ingress device \"%s\" priority %d; policy accept;\n", e.Port, macACLPriority)
		fmt.Fprintf(&chains, "\t\tether saddr %s { %s } drop\n\t}\n", match, strings.Join(macs, ", "))
	}
	if chains.Len() == 0 {
		return "", skipped
	}
	table := "table netdev " + macACLTable
	return "add " + table + "\ndelete " + table + "\n" + table + " {\n" + chains.String() + "}\n", skipped
}

// macACLChain names the chain of a port. Whatever is not a letter or a digit
// is written as its code, so "lan1.1" and "lan1_1" cannot end up sharing one.
func macACLChain(port string) string {
	var b strings.Builder
	b.WriteString("acl_")
	for _, c := range []byte(port) {
		if c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "_%02x", c)
		}
	}
	return b.String()
}

func applyMACACLRules(acls []macACLEntry) error {
	rules, skipped := macACLRules(acls, macACLPortsFn(), netdevExistsFn)
	for _, s := range skipped {
		log.Printf("netgrip: mac acl: not applied: %s", s)
	}
	if rules == "" {
		if _, err := dropNftTable("netdev", macACLTable); err != nil {
			return err
		}
	} else if out, err := deadlineStdin(deadlineAction, rules, "nft", "-f", "-"); err != nil {
		return fmt.Errorf("%w (%s)", err, strings.TrimSpace(string(out)))
	}
	// The table of the versions before #1687. It never filtered anything, so
	// one that stays behind is not a reason to undo the change.
	if _, err := dropNftTable("bridge", macACLTable); err != nil {
		log.Printf("netgrip: mac acl: old table: %v", err)
	}
	return nil
}

// dropNftTable deletes a table and reports whether there was one. No table, or
// no nft, is nothing to do.
func dropNftTable(family, table string) (found bool, err error) {
	if _, err := exec.LookPath("nft"); err != nil {
		return false, nil
	}
	if out, err := deadlineCombined(deadlineAction, "nft", "list", "table", family, table); err != nil {
		if strings.Contains(string(out), "No such file or directory") {
			return false, nil
		}
		return false, fmt.Errorf("%w (%s)", err, strings.TrimSpace(string(out)))
	}
	if out, err := deadlineCombined(deadlineAction, "nft", "delete", "table", family, table); err != nil {
		return true, fmt.Errorf("%w (%s)", err, strings.TrimSpace(string(out)))
	}
	return true, nil
}
