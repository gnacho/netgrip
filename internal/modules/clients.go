package modules

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/gnacho/netgrip/internal/executor"
	"github.com/gnacho/netgrip/internal/ubus"
)

// Client is one network client in the clients table.
type Client struct {
	Name       string   `json:"name"`
	IP         string   `json:"ip,omitempty"`
	MAC        string   `json:"mac"`
	Type       string   `json:"type" tsenum:"wifi24|wifi5|wifi6|cable"`
	DeviceType string   `json:"device_type,omitempty"` // user-assigned: pc | phone | ...
	Iface      string   `json:"iface,omitempty"`
	SSID       string   `json:"ssid,omitempty"`    // Wi-Fi network the station is on
	Network    string   `json:"network,omitempty"` // UCI network of that SSID: lan, iot, guest...
	Signal     int      `json:"signal,omitempty"`
	RxBytes    int64    `json:"rx_bytes"` // client upload (AP rx)
	TxBytes    int64    `json:"tx_bytes"` // client download (AP tx)
	Self       bool     `json:"self"`
	Reserved   bool     `json:"reserved"`
	Reservable bool     `json:"reservable"`
	Blocked    bool     `json:"blocked"`
	BlockedOn  []string `json:"blocked_on,omitempty"` // bands with a deny entry (partial blocks)
	Blockable  bool     `json:"blockable"`
	// Parental schedule state (#304): blocked now by a schedule/pause, and the
	// next "HH:MM" block start still ahead today (manual block is separate).
	ParentalBlocked bool   `json:"parental_blocked"`
	ParentalNext    string `json:"parental_next,omitempty"`
	LeaseExpiry     int64  `json:"lease_expiry,omitempty"`
	LeaseSource     string `json:"lease_source,omitempty" tsenum:"local|gateway"`
	IPSource        string `json:"ip_source,omitempty" tsenum:"arp|reservation"` // no DHCP lease to take it from (#212)
	// NameSource is set when the name does not come from a DHCP lease:
	// "reservation" = the name pinned in /etc/config/dhcp, which is all a
	// device with a fixed address of its own ever gets.
	NameSource string `json:"name_source,omitempty" tsenum:"reservation"`
	// Data quota (#308): current-period usage vs the configured cap, empty
	// when the client has no quota.
	QuotaUsed      int64  `json:"quota_used,omitempty"`
	QuotaLimit     int64  `json:"quota_limit,omitempty"`
	QuotaRemaining int64  `json:"quota_remaining,omitempty"`
	QuotaPeriod    string `json:"quota_period,omitempty" tsenum:"daily|monthly"`
	QuotaThrottled bool   `json:"quota_throttled,omitempty"`
	QuotaExceeded  bool   `json:"quota_exceeded,omitempty"`
	// Via says how this client is reached when the medium Type implies is not
	// what is happening. "wireless-ap" means it is a wireless client of
	// another node: it only appears in this router's bridge FDB because it
	// sits behind that node's uplink, so calling it wired is wrong. Type
	// stays "cable" on purpose, because blocking it from here goes through
	// the firewall and that is the mechanism that actually works for a
	// client the router does not terminate itself (#1243).
	Via string `json:"via,omitempty" tsenum:"wireless-ap"`
	// ViaBand is the band that other node sees it on ("2g" / "5g" / "6g").
	ViaBand string `json:"via_band,omitempty"`
}

var reMac = regexp.MustCompile(`^([0-9a-fA-F]{2}:){5}[0-9a-fA-F]{2}$`)

// ListClients builds the clients table: wireless stations (with byte
// counters for rates/totals), wired devices from the bridge FDB, DHCP
// leases for names/IPs, reservation and block states, and the caller's
// own device flagged as self.
// clientTypeForBand maps a radio band to the client type the panel shows.
// 6 GHz used to fall into wifi24 and read as 2.4 GHz (#1671).
func clientTypeForBand(band string) string {
	switch band {
	case "5g":
		return "wifi5"
	case "6g":
		return "wifi6"
	}
	return "wifi24"
}

func ListClients(requesterIP string) []Client {
	leases, leaseSource, _ := leasesForClients()
	byMac := map[string]ubus.Lease{}
	for _, l := range leases {
		byMac[strings.ToLower(l.MAC)] = l
	}
	// Static wired clients have no lease; their current IP still shows up
	// in the neighbor table (#212). On APs the authoritative ARP table is
	// the gateway's, same as leases.
	arp := localArp()
	if leaseSource == "gateway" {
		if out, err := gatewaySSH("cat /proc/net/arp"); err == nil {
			arp = mergeArp(arp, parseProcArp(out))
		}
	}
	reservations := dhcpReservations()
	denied, availBands := configuredBlockedBands()
	// Parental schedule (#304): which MACs are blocked now by a schedule/pause
	// (distinct from the manual block), and the wifi MACs the scheduler owns in
	// the shared macfilter deny list (to keep manual pills clean).
	parentalActive, parentalNext := parentalActiveNow()
	parentalApplied := loadParentalLedger()
	isAP := probeModeFn().Mode == "ap"

	var clients []Client

	radios, _ := ubus.DefaultBackend.WirelessStatus()
	for _, radio := range radios {
		typ := clientTypeForBand(radio.Band)
		for _, iface := range radio.Interfaces {
			for _, wc := range iface.Clients {
				mac := strings.ToLower(wc.MAC)
				c := Client{
					MAC:       mac,
					Type:      typ,
					Iface:     iface.Ifname,
					Signal:    wc.Signal,
					RxBytes:   wc.RxBytes,
					TxBytes:   wc.TxBytes,
					SSID:      iface.SSID,
					Network:   strings.Join(iface.Networks, ", "),
					Blockable: true,
				}
				if !parentalApplied[mac] {
					if on := denied[mac]; len(on) > 0 {
						c.BlockedOn = bandsList(on)
						c.Blocked = blockedEverywhere(on, availBands)
					}
				}
				fillIdentity(&c, mac, requesterIP, leaseSource, byMac, arp, reservations)
				res, hasRes := reservations[mac]
				c.Reserved = hasRes && res.IP != ""
				c.Reservable = c.IP != ""
				clients = append(clients, c)
			}
		}
	}

	// Wired clients from the FDB (no byte counters available). On an AP the
	// bridge learns the whole upstream LAN through the uplink port, so only
	// show wired clients when the router is the gateway (router mode); a dumb
	// AP's clients are its wireless associates.
	if !isAP {
		// Whether blocking is possible is a property of the router, not of
		// each client, but it was being asked once per client — and
		// `/etc/init.d/firewall enabled` costs ~120 ms, because it sources
		// OpenWrt's whole init framework. On a router with fifty clients
		// that turned a listing into six seconds of CPU, every time.
		firewallOn := serviceEnabledFn("firewall")
		wifiPorts := map[string]bool{}
		for _, radio := range radios {
			for _, iface := range radio.Interfaces {
				wifiPorts[iface.Ifname] = true
			}
		}
		fdb := bridgeFdbRead()
		// Ports in a stable order, one row per device: a MAC learned on two
		// ports would otherwise land on whichever port the map happened to
		// yield first and flip between refreshes.
		fdbPorts := make([]string, 0, len(fdb))
		for port := range fdb {
			fdbPorts = append(fdbPorts, port)
		}
		sort.Strings(fdbPorts)
		cableBlk := cableBlockedFn()
		// A wireless client of another node is learned on the port towards
		// that node, so the FDB alone makes it look wired. usteer knows every
		// association in the network, so it can say which MACs are wireless
		// and on which band (#1243).
		wifiElsewhere := map[string]string{}
		if !isAP {
			wifiElsewhere = usteerWirelessByBand()
		}
		seenWired := map[string]bool{}
		for _, port := range fdbPorts {
			if wifiPorts[port] {
				continue
			}
			for _, mac := range fdb[port] {
				mac = strings.ToLower(mac)
				if seenWired[mac] {
					continue
				}
				seenWired[mac] = true
				c := Client{MAC: mac, Type: "cable", Iface: port, Blocked: len(denied[mac]) > 0 || cableBlk[mac]}
				if band, ok := wifiElsewhere[mac]; ok {
					c.Via = "wireless-ap"
					c.ViaBand = band
				}
				fillIdentity(&c, mac, requesterIP, leaseSource, byMac, arp, reservations)
				res, hasRes := reservations[mac]
				c.Reserved = hasRes && res.IP != ""
				c.Reservable = c.IP != ""
				c.Blockable = firewallOn
				clients = append(clients, c)
			}
		}

		// Wired devices that stay quiet age out of the FDB after the bridge
		// ageing time (300 s) and vanished from the list while still up: a
		// managed switch talks to the gateway rarely (#1467). See
		// idleWiredMACs for what qualifies.
		wireless := map[string]bool{}
		for _, c := range clients {
			if c.Type != "cable" {
				wireless[c.MAC] = true
			}
		}
		for _, mac := range idleWiredMACs(lanBridgeFn(), seenWired, wireless) {
			c := Client{MAC: mac, Type: "cable", Blocked: len(denied[mac]) > 0 || cableBlk[mac]}
			if band, ok := wifiElsewhere[mac]; ok {
				c.Via = "wireless-ap"
				c.ViaBand = band
			}
			fillIdentity(&c, mac, requesterIP, leaseSource, byMac, arp, reservations)
			res, hasRes := reservations[mac]
			c.Reserved = hasRes && res.IP != ""
			c.Reservable = c.IP != ""
			c.Blockable = firewallOn
			clients = append(clients, c)
		}
	}

	// One row per device (#1002). A station reported by more than one hostapd
	// object at the same time (it roams) used to render as several identical
	// rows with the same address and MAC.
	clients = collapseByMAC(clients)

	// Apply user-assigned metadata (custom name + device type) overrides.
	meta := clientMeta()
	quotaUsage := QuotaUsageForClients()
	for i, c := range clients {
		if m, ok := meta[strings.ToLower(c.MAC)]; ok {
			// The reservation is the single source for the name. The old
			// per-node custom name only fills devices that have none, so a
			// renamed client is the same in every node.
			if m.Name != "" && clients[i].NameSource != "reservation" {
				clients[i].Name = m.Name
			}
			clients[i].DeviceType = m.DeviceType
		}
		clients[i].ParentalBlocked = parentalActive[strings.ToLower(c.MAC)]
		clients[i].ParentalNext = parentalNext[strings.ToLower(c.MAC)]
		if u, ok := quotaUsage[strings.ToLower(c.MAC)]; ok {
			clients[i].QuotaUsed = u.Used
			clients[i].QuotaLimit = u.Limit
			clients[i].QuotaRemaining = u.Remaining
			clients[i].QuotaPeriod = u.Period
			clients[i].QuotaThrottled = u.Throttled
			clients[i].QuotaExceeded = u.Exceeded
		}
	}

	// Self first, then by name.
	for i, c := range clients {
		if c.Self && i != 0 {
			clients = append([]Client{c}, append(clients[:i], clients[i+1:]...)...)
			break
		}
	}
	if clients == nil {
		return []Client{}
	}
	return clients
}

// invalidateClients drops every cached read the clients views depend on.
// All clients write paths (reserve, block, meta, parental, quota) call it
// so a change is never served stale: the listing is polled every 3s and
// cached for 2s (#356).
func invalidateClients() {
	InvalidatePrefix("clients")
	InvalidateKey("ucishow|dhcp")
	InvalidateKey("ucishow|wireless")
	InvalidateKey("ucishow|firewall")
}

// gatewayAddr resolves the default gateway address (the DHCP server for
// the LAN on dumb APs).
func gatewayAddr() string {
	out, err := deadlineOutput("sh", "-c", "ip route show default | awk '{print $3}' | head -1")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// gatewaySSHHome is where the panel keeps the ssh client state. procd starts
// the service with HOME=/, so dropbear read /.ssh/known_hosts: a gateway that
// was reflashed left a stale host key there and every read failed with a host
// key mismatch, even with -y. A private HOME with an empty known_hosts makes
// -y do what it says.
const gatewaySSHHome = "/tmp/netgrip-ssh"

func runGatewaySSH(ctx context.Context, key, gw, command string) ([]byte, error) {
	home := gatewaySSHHome
	_ = os.MkdirAll(home+"/.ssh", 0o700)
	kh := home + "/.ssh/known_hosts"
	if _, err := os.Stat(kh); err != nil {
		_ = os.WriteFile(kh, nil, 0o600)
	}
	cmd := exec.CommandContext(ctx, "ssh", "-y", "-i", key, "root@"+gw, command)
	cmd.Env = append(os.Environ(), "HOME="+home)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return out, fmt.Errorf("gateway ssh: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return out, nil
}

// gatewaySSH runs a command on the gateway with the dedicated netgrip_ro key.
// dropbear's ssh client needs -y to accept the host key and does not support
// -o BatchMode/ConnectTimeout. This is used both for read-only lease lookups
// and for writing DHCP reservations on the gateway when the local device is an AP.
// gatewaySSHRead runs a read-only command on the gateway over SSH. It is a
// variable (seam, like ubus.DefaultBackend or uciExec) so tests on the
// clients path can answer without a gateway: this dev machine can actually
// SSH to the home gateway, which made an early device-free test leak real
// LAN data through the fallback.
var gatewaySSHRead = func(command string) (string, error) {
	gw := gatewayAddr()
	if gw == "" {
		return "", fmt.Errorf("no default gateway")
	}
	// #161: routers set up before the rename keep the key under the old
	// owpanel_ro filename; use it when the netgrip_ro key is not there.
	key := "/root/.ssh/netgrip_ro"
	if _, err := os.Stat(key); err != nil {
		if _, errLegacy := os.Stat("/root/.ssh/owpanel_ro"); errLegacy == nil {
			key = "/root/.ssh/owpanel_ro"
		} else {
			// Sin la clave no hay lectura del gateway. Lanzar ssh igualmente
			// acababa conectando al gateway del entorno de quien ejecuta el
			// panel (o del host de test) con otra identidad.
			return "", fmt.Errorf("no read-only key for the gateway")
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	out, err := runGatewaySSH(ctx, key, gw, command)
	if err != nil {
		return "", err
	}
	return string(out), nil
}

func gatewaySSH(command string) (string, error) { return gatewaySSHRead(command) }

// SetGatewaySSHForTest swaps gatewaySSHRead for fn for the duration of the
// test and restores the previous one on cleanup. Regular file (not
// _test.go) so other packages' tests can use it, like SetUciExecForTest.
func SetGatewaySSHForTest(t testT, fn func(command string) (string, error)) {
	t.Helper()
	old := gatewaySSHRead
	gatewaySSHRead = fn
	t.Cleanup(func() { gatewaySSHRead = old })
}

// leasesForClients reads DHCP leases locally; on dumb APs without local
// dnsmasq it falls back to the gateway's lease file over SSH.
func leasesForClients() ([]ubus.Lease, string, error) {
	leases, _ := ubus.ReadLeases(leasesFilePath)
	if len(leases) > 0 {
		return leases, "local", nil
	}
	out, err := gatewaySSH("cat /tmp/dhcp.leases")
	if err != nil {
		// Sin este aviso, un AP sin nombres parece un problema de dnsmasq.
		log.Printf("netgrip: gateway leases unavailable: %v", err)
		return []ubus.Lease{}, "", fmt.Errorf("gateway leases: %w", err)
	}
	return ubus.ParseLeases(out), "gateway", nil
}

// localArp reads this router's neighbor table.
func localArp() map[string]string {
	raw, err := os.ReadFile(arpFilePath)
	if err != nil {
		return map[string]string{}
	}
	return parseProcArp(string(raw))
}

// parseProcArp parses /proc/net/arp content into a MAC -> IP map. Only
// resolved entries count: incomplete rows (flags 0x0) and failed lookups
// (all-zero MAC) are skipped, MACs come out lowercase.
func parseProcArp(content string) map[string]string {
	arp := map[string]string{}
	for i, line := range strings.Split(content, "\n") {
		if i == 0 || line == "" {
			continue // header
		}
		fields := strings.Fields(line)
		if len(fields) < 6 {
			continue
		}
		ip, flags, mac := fields[0], fields[2], strings.ToLower(fields[3])
		if flags == "0x0" || !reMac.MatchString(mac) || mac == "00:00:00:00:00:00" {
			continue
		}
		arp[mac] = ip
	}
	return arp
}

// idleWiredMACs returns, sorted, the devices that belong in the list as
// wired although the bridge FDB has forgotten them (#1467).
//
// The FDB entry of a quiet device ages out after 300 s; its neighbor entry
// outlives it. So a device qualifies when it has a resolved ARP entry on the
// LAN bridge:
//
//   - a DHCP lease is not the signal: it outlives the device by hours.
//     Measured on the house gateway, 16 leases belonged to devices that were
//     off (none answered ping), and listing leases - what LuCI's lease table
//     does - would have put all of them back as connected;
//   - a resolved ARP entry is what says the device is still there: dead ones
//     go to flags 0x0 (failed) or leave the table, and parseProcArp drops
//     0x0. On the same gateway, none of the 16 had a resolved entry;
//   - the device column has to be the LAN bridge: a phone that just left the
//     guest Wi-Fi keeps an entry on br-guest, and the upstream router has one
//     on the WAN;
//   - no lease is required, so an idle device with a static address stays
//     listed too, as it does while it is in the FDB (#212).
//
// Already-listed MACs (in the FDB, or wireless here) are skipped.
func idleWiredMACs(lanBridge string, inFDB, wireless map[string]bool) []string {
	raw, err := os.ReadFile(arpFilePath)
	if err != nil {
		return nil
	}
	var out []string
	for mac := range parseProcArpOnDevice(string(raw), lanBridge) {
		if inFDB[mac] || wireless[mac] {
			continue
		}
		out = append(out, mac)
	}
	sort.Strings(out)
	return out
}

// parseProcArpOnDevice is parseProcArp restricted to one device column.
func parseProcArpOnDevice(content, device string) map[string]string {
	if device == "" {
		return map[string]string{}
	}
	var kept []string
	for i, line := range strings.Split(content, "\n") {
		fields := strings.Fields(line)
		if i == 0 || (len(fields) >= 6 && fields[5] == device) {
			kept = append(kept, line)
		}
	}
	return parseProcArp(strings.Join(kept, "\n"))
}

// mergeArp fills gaps in base with entries from extra (base wins on
// conflicts), leaving both inputs untouched.
func mergeArp(base, extra map[string]string) map[string]string {
	merged := make(map[string]string, len(base)+len(extra))
	for m, ip := range base {
		merged[m] = ip
	}
	for m, ip := range extra {
		if _, ok := merged[m]; !ok {
			merged[m] = ip
		}
	}
	return merged
}

// fillIdentity fills name, IP, lease data and the self flag for one
// client from the lease map, falling back to the ARP table for the IP
// when the device has no DHCP lease (#212).
func fillIdentity(c *Client, mac, requesterIP, leaseSource string, byMac map[string]ubus.Lease,
	arp map[string]string, reservations map[string]dhcpReservation) {
	if l, ok := byMac[mac]; ok {
		c.Name = l.Hostname
		c.IP = l.IP
		c.Self = requesterIP != "" && l.IP == requesterIP
		c.LeaseExpiry = l.Expires.Unix()
		c.LeaseSource = leaseSource
	}
	// The name the admin pinned in /etc/config/dhcp. It wins over the lease
	// hostname: it is the single name for the device across the whole
	// network, and it is what the user edits when renaming a client.
	res, hasRes := reservations[mac]
	if hasRes && res.Name != "" {
		c.Name = res.Name
		c.NameSource = "reservation"
	}
	if c.IP == "" {
		if ip, ok := arp[mac]; ok {
			c.IP = ip
			c.IPSource = "arp"
			c.Self = requesterIP != "" && ip == requesterIP
		}
	}
	// Last resort for the address: what the reservation promises. The device
	// may be off or silent, so ARP knows nothing about it yet.
	if c.IP == "" && hasRes && res.IP != "" {
		c.IP = res.IP
		c.IPSource = "reservation"
		c.Self = requesterIP != "" && res.IP == requesterIP
	}
	if c.Name == "" || c.Name == "*" {
		c.Name = mac
	}
}

// dhcpReservation is one `config host` entry of /etc/config/dhcp: the name
// and address an admin pinned to a MAC. Both are optional.
type dhcpReservation struct {
	Name string
	IP   string
}

// dhcpReservations maps each reserved MAC to its entry, locally or, on dumb
// APs, from the gateway's dhcp config (read-only). A host entry can carry
// several MACs (GL firmware stores mac as a list), and they all share the
// entry's name and address.
func dhcpReservations() map[string]dhcpReservation {
	res := map[string]dhcpReservation{}
	// One read of the whole config, parsed here. Listing the sections and
	// then asking `uci get` for each name, address and MAC meant three
	// forks per reservation — a quarter of a second on a router with a
	// couple of dozen of them, on a listing that is polled every few
	// seconds. Memoized 2s so the wireless probe polling the same burst
	// does not fork the same show again (#356).
	if out, ok := uciShowCached("dhcp"); ok {
		for section, sec := range parseUCIShow(out, "dhcp") {
			if sec.Type != "host" {
				continue
			}
			_ = section
			entry := dhcpReservation{Name: sec.Option("name"), IP: sec.Option("ip")}
			// The MAC option can be a list (the GL firmware writes one),
			// and `uci show` prints a list on a single line.
			for _, raw := range sec.Options["mac"] {
				for _, mac := range strings.Fields(strings.ToLower(strings.ReplaceAll(raw, "'", " "))) {
					if mac != "" {
						res[mac] = entry
					}
				}
			}
		}
		if len(res) > 0 {
			return res
		}
	}
	// Fallback: parse the gateway's /etc/config/dhcp host blocks.
	out, err := gatewaySSH("cat /etc/config/dhcp")
	if err != nil {
		return res
	}
	var macs []string
	var entry dhcpReservation
	flush := func() {
		for _, mac := range macs {
			res[mac] = entry
		}
		macs, entry = nil, dhcpReservation{}
	}
	inHost := false
	value := func(line string) string {
		parts := strings.Fields(line)
		if len(parts) < 3 {
			return ""
		}
		return strings.Trim(strings.Join(parts[2:], " "), "'\"")
	}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "config ") {
			flush()
			inHost = strings.HasPrefix(line, "config host")
			continue
		}
		if !inHost {
			continue
		}
		switch {
		case strings.HasPrefix(line, "option mac"), strings.HasPrefix(line, "list mac"):
			if mac := strings.ToLower(value(line)); reMac.MatchString(mac) {
				macs = append(macs, mac)
			}
		case strings.HasPrefix(line, "option name"):
			entry.Name = value(line)
		case strings.HasPrefix(line, "option ip"):
			entry.IP = value(line)
		}
	}
	flush()
	return res
}

// blockedBands maps each denied MAC to the set of bands whose wifi-iface
// carries a macfilter=deny entry for it (#160). Available bands come from
// every wifi-iface, so a deny on all bands (what the in-app block action
// writes) can be told apart from a single-band deny (e.g. steering bans).
func blockedBands() (denied map[string]map[string]bool, avail map[string]bool) {
	denied = map[string]map[string]bool{}
	avail = map[string]bool{}
	// One read of the whole config: asking `uci get` for the radio, the
	// band, the filter mode and the list of each wireless interface meant
	// four forks per interface, on a listing polled every few seconds.
	// Memoized 2s (#356): the wireless probe asks for the same show within
	// the same polling burst.
	out, ok := uciShowCached("wireless")
	if !ok {
		return denied, avail
	}
	sections := parseUCIShow(out, "wireless")
	for _, sec := range sections {
		if sec.Type != "wifi-iface" {
			continue
		}
		radio := sec.Option("device")
		if radio == "" {
			continue
		}
		band := sections[radio].Option("band")
		if band == "" {
			continue
		}
		avail[band] = true
		if sec.Option("macfilter") != "deny" {
			continue
		}
		for _, mac := range strings.Fields(strings.ToLower(strings.ReplaceAll(strings.Join(sec.Options["maclist"], " "), "'", " "))) {
			if !reMac.MatchString(mac) {
				continue
			}
			if denied[mac] == nil {
				denied[mac] = map[string]bool{}
			}
			denied[mac][band] = true
		}
	}
	return denied, avail
}

// bandsList flattens a band set into a stable order.
func bandsList(set map[string]bool) []string {
	list := make([]string, 0, len(set))
	for b := range set {
		list = append(list, b)
	}
	sort.Strings(list)
	return list
}

// blockedEverywhere reports whether the deny covers every available band.
func blockedEverywhere(set, avail map[string]bool) bool {
	if len(avail) == 0 || len(set) < len(avail) {
		return false
	}
	for b := range avail {
		if !set[b] {
			return false
		}
	}
	return true
}

func hostSections() []string {
	out, err := deadlineOutput("uci", "show", "dhcp")
	if err != nil {
		return []string{}
	}
	return parseHostSections(string(out))
}

// parseHostSections returns every section declared as a dhcp host, whoever
// created it. NetGrip used to list only its own (netgrip_host_*) and a router
// with reservations made elsewhere or by a migration showed an empty card
// (#621).
func parseHostSections(uciShow string) []string {
	var sections []string
	for _, line := range strings.Split(uciShow, "\n") {
		head, kind, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok || kind != "host" {
			continue
		}
		pkg, section, ok := strings.Cut(head, ".")
		if !ok || pkg != "dhcp" || section == "" {
			continue
		}
		sections = append(sections, section)
	}
	return sections
}

// macInList reports whether mac appears in a dnsmasq mac option, which can
// list several addresses separated by spaces.
func macInList(list, mac string) bool {
	for _, m := range strings.Fields(strings.ToLower(list)) {
		if m == mac {
			return true
		}
	}
	return false
}

// reservationSectionForMAC finds the host section that already reserves mac,
// so an edit updates it in place instead of adding a second entry.
func reservationSectionForMAC(mac string) string {
	for _, section := range hostSections() {
		if macInList(uciGet("dhcp."+section+".mac"), mac) {
			return section
		}
	}
	return ""
}

// reservationSectionForIP finds the host section that already reserves ip,
// ignoring except. dnsmasq refuses to start when two host sections share an
// IP (#1170), so a new reservation must not reuse one.
func reservationSectionForIP(ip, except string) string {
	ip = strings.TrimSpace(ip)
	for _, section := range hostSections() {
		if section == except {
			continue
		}
		if strings.TrimSpace(uciGet("dhcp."+section+".ip")) == ip {
			return section
		}
	}
	return ""
}

// gatewaySSHOutput runs a command on the gateway and returns its stdout. Used
// for the write operations (DHCP reservations) when the local device is an AP.
func gatewaySSHOutput(command string) ([]byte, error) {
	gw := gatewayAddr()
	if gw == "" {
		return nil, fmt.Errorf("no default gateway")
	}
	key := "/root/.ssh/netgrip_ro"
	if _, err := os.Stat(key); err != nil {
		if _, errLegacy := os.Stat("/root/.ssh/owpanel_ro"); errLegacy == nil {
			key = "/root/.ssh/owpanel_ro"
		} else {
			return nil, fmt.Errorf("no read-only key for the gateway")
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := runGatewaySSH(ctx, key, gw, command)
	if err != nil {
		return nil, fmt.Errorf("gateway ssh %q: %w", command, err)
	}
	return out, nil
}

// gatewaySSHExec runs a command on the gateway and discards its output.
func gatewaySSHExec(command string) error {
	_, err := gatewaySSHOutput(command)
	return err
}

// reservationConflictIn scans `uci show dhcp` output for a host section other
// than except that already reserves mac or ip. Returns the section that holds
// each, or "" when there is none. dnsmasq will not start with two hosts
// sharing an IP (#1170).
func reservationConflictIn(uciShow, mac, ip, except string) (macSection, ipSection string) {
	for _, line := range strings.Split(uciShow, "\n") {
		key, val, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		parts := strings.Split(key, ".")
		if len(parts) != 3 || parts[0] != "dhcp" {
			continue
		}
		section, field := parts[1], parts[2]
		if section == except {
			continue
		}
		val = strings.Trim(val, "'\"")
		switch field {
		case "mac":
			if macInList(val, mac) {
				macSection = section
			}
		case "ip":
			if strings.TrimSpace(val) == ip {
				ipSection = section
			}
		}
	}
	return macSection, ipSection
}

// SetClientReservation adds or removes a DHCP reservation for a MAC.
// On the gateway itself it uses local dnsmasq/UCI. On APs it delegates the
// same UCI operations to the gateway over SSH (#192).
func SetClientReservation(mac, ip string, reserved bool) (_ *[]Client, rolledBack bool, err error) {
	var undo undoLog
	defer undo.report(&rolledBack, &err)
	invalidateClients()
	mac = strings.ToLower(mac)
	if !reMac.MatchString(mac) || (reserved && !isIPv4Literal(ip)) {
		return nil, false, fmt.Errorf("invalid mac/ip")
	}
	localDnsmasq := executor.ServiceRunning("dnsmasq")
	if !localDnsmasq {
		// AP path: write the reservation on the gateway.
		return setGatewayClientReservation(mac, ip, reserved)
	}

	snap, err := executor.Snapshot("dhcp")
	if err != nil {
		return nil, false, err
	}
	rollback := func() {
		undo.restore("dhcp", snap)
		_ = executor.Run(executor.Op{Kind: "initd", Args: []string{"dnsmasq", "reload"}})
	}
	section := "netgrip_host_" + strings.ReplaceAll(mac, ":", "")
	var ops []executor.Op
	if reserved {
		// Never add a second host for the same MAC, and never share an IP with
		// another host: dnsmasq refuses to start on `duplicate dhcp-host IP`
		// and takes DNS/DHCP down for the whole LAN (#1170).
		if existing := reservationSectionForMAC(mac); existing != "" && existing != section {
			return nil, false, fmt.Errorf("this device already has a DHCP reservation (%q); edit or remove it first", existing)
		}
		if other := reservationSectionForIP(ip, section); other != "" {
			return nil, false, fmt.Errorf("%s is already reserved by %q", ip, other)
		}
		ops = append(ops,
			executor.Op{Kind: "uci_set", Args: []string{"dhcp." + section, "host"}},
			executor.Op{Kind: "uci_set", Args: []string{"dhcp." + section + ".mac", mac}},
			executor.Op{Kind: "uci_set", Args: []string{"dhcp." + section + ".ip", ip}},
		)
	} else {
		// Unreserving removes only the fixed IP. Keep the host entry when it
		// carries a name, so a named client does not lose its name (#1363).
		existing := reservationSectionForMAC(mac)
		if existing == "" {
			existing = section
		}
		base := "dhcp." + existing
		if uciSectionExists(base) {
			if strings.TrimSpace(uciGet(base+".name")) != "" {
				if strings.TrimSpace(uciGet(base+".ip")) != "" {
					ops = append(ops, executor.Op{Kind: "uci_delete", Args: []string{base + ".ip"}})
				}
			} else {
				ops = append(ops, executor.Op{Kind: "uci_delete", Args: []string{base}})
			}
		}
	}
	ops = append(ops,
		executor.Op{Kind: "uci_commit", Args: []string{"dhcp"}},
		executor.Op{Kind: "initd", Args: []string{"dnsmasq", "reload"}},
	)
	if err := executor.Apply(ops, nil); err != nil {
		rollback()
		return nil, true, err
	}
	return nil, false, nil
}

// setGatewayClientReservation applies a DHCP reservation on the gateway via SSH.
// It intentionally does not snapshot/rollback over SSH; failures are surfaced to the UI.
func setGatewayClientReservation(mac, ip string, reserved bool) (*[]Client, bool, error) {
	invalidateClients()
	if err := gatewaySSHExec("/etc/init.d/dnsmasq running"); err != nil {
		return nil, false, fmt.Errorf("DHCP reservations on the gateway need a running dnsmasq")
	}
	section := "netgrip_host_" + strings.ReplaceAll(mac, ":", "")
	var commands []string
	if reserved {
		// Refuse duplicates on the gateway too (#1170): read its dhcp config
		// and check for an existing host with this MAC or IP before adding one.
		out, err := gatewaySSHOutput("uci show dhcp")
		if err != nil {
			return nil, false, err
		}
		if ms, is := reservationConflictIn(string(out), mac, ip, section); ms != "" || is != "" {
			if ms != "" {
				return nil, false, fmt.Errorf("this device already has a DHCP reservation (%q); edit or remove it first", ms)
			}
			return nil, false, fmt.Errorf("%s is already reserved by %q", ip, is)
		}
		commands = append(commands,
			"uci set dhcp."+section+"=host",
			"uci set dhcp."+section+".mac="+mac,
			"uci set dhcp."+section+".ip="+ip,
		)
	} else {
		// Unreserving keeps a host entry that still carries a name (#1363).
		script := fmt.Sprintf(`sec=$(uci show dhcp | grep -i "mac=.*%s" | head -1 | sed "s/^dhcp\.\([^.]*\)\..*/\1/"); [ -z "$sec" ] && sec=%s; if uci -q get dhcp.$sec >/dev/null 2>&1; then if [ -n "$(uci -q get dhcp.$sec.name)" ]; then uci -q delete dhcp.$sec.ip || true; else uci delete dhcp.$sec 2>/dev/null || true; fi; fi`, mac, section)
		commands = append(commands, script)
	}
	commands = append(commands,
		"uci commit dhcp",
		"/etc/init.d/dnsmasq reload",
	)
	if err := gatewaySSHExec(strings.Join(commands, " && ")); err != nil {
		return nil, false, err
	}
	return nil, false, nil
}

// SetClientBlocked blocks or unblocks a client. WiFi clients go into the
// macfilter deny list of every wireless iface (with a radio reload);
// wired clients need a firewall REJECT rule (gateway/firewall only).
// band selects the scope for WiFi: "" (all bands), "2g", "5g" or "6g";
// unblocking with band "" removes every deny entry (#163).
func SetClientBlocked(mac, typ, band string, blocked bool) (_ *[]Client, rolledBack bool, err error) {
	var undo undoLog
	defer undo.report(&rolledBack, &err)
	invalidateClients()
	mac = strings.ToLower(mac)
	if !reMac.MatchString(mac) {
		return nil, false, fmt.Errorf("invalid mac")
	}
	release, suspended := beginRestriction()
	defer release()
	if typ == "cable" {
		return setCableBlocked(mac, blocked, suspended)
	}

	snap, err := executor.Snapshot("wireless")
	if err != nil {
		return nil, false, err
	}
	rollback := func() {
		undo.restore("wireless", snap)
		_ = executor.Run(executor.Op{Kind: "wifi_reconf", Args: []string{}})
	}

	sections := wifiIfaceSections()
	sections, err = sectionsForBand(sections, band, ifaceBand)
	if err != nil {
		return nil, false, err
	}
	if sections, err = denyListSections(sections, mac, blocked); err != nil {
		return nil, false, err
	}
	if blocked && suspended {
		return nil, false, saveSuspendedWifiBlock(mac, sections)
	}
	var ops []executor.Op
	var added []string
	for _, section := range sections {
		base := "wireless." + section
		if blocked {
			filtering := uciGet(base+".macfilter") == "deny"
			if !filtering {
				ops = append(ops, executor.Op{Kind: "uci_set", Args: []string{base + ".macfilter", "deny"}})
			}
			present := false
			for _, m := range strings.Fields(strings.ToLower(uciGet(base + ".maclist"))) {
				if m == mac {
					present = true
				}
			}
			if !present {
				ops = append(ops, executor.Op{Kind: "uci_add_list", Args: []string{base + ".maclist", mac}})
			}
			if !present || !filtering {
				added = append(added, section)
			}
		} else {
			for _, m := range strings.Fields(strings.ToLower(uciGet(base + ".maclist"))) {
				if m == mac {
					ops = append(ops, executor.Op{Kind: "uci_del_list", Args: []string{base + ".maclist", mac}})
				}
			}
		}
	}
	if len(ops) == 0 {
		if blocked {
			return nil, false, nil
		}
		return nil, false, noteWifiBlock(mac, sections, false)
	}
	if blocked {
		// Noted first: a block nobody can prove is ours could not be lifted by
		// `netgrip unlock`.
		if err := noteWifiBlock(mac, added, true); err != nil {
			return nil, false, err
		}
	}
	ops = append(ops, executor.Op{Kind: "uci_commit", Args: []string{"wireless"}})
	// Use wifi reconf to apply MAC ACL changes without tearing down the
	// BSS and disconnecting every other station on the radio (#183).
	radios := radiosForSections(sections)
	for _, radio := range radios {
		ops = append(ops, executor.Op{Kind: "wifi_reconf", Args: []string{radio}})
	}
	if err := executor.Apply(ops, nil); err != nil {
		rollback()
		if blocked {
			err = errors.Join(err, noteWifiBlock(mac, added, false))
		}
		return nil, true, err
	}
	if blocked {
		return nil, false, nil
	}
	return nil, false, noteWifiBlock(mac, sections, false)
}

// wiredForwardSuffix marks the second rule of a wired block. The readers match
// on the section prefix and src_mac, so both rules count as one client.
const wiredForwardSuffix = "_fwd"

// wiredRejectSetOps is the pair of firewall REJECT rules that cut one wired
// client off. fw4 picks the chain from dest: without it the rule lands in
// input (the router itself: DNS, the panel), with it in forward (everything
// the router routes), so it takes one of each (#1608). src is every zone so
// clients on the guest network are blocked too (#1289).
func wiredRejectSetOps(section, name, mac string) []executor.Op {
	base := "firewall." + section
	fwd := base + wiredForwardSuffix
	return []executor.Op{
		executor.Op{Kind: "uci_set", Args: []string{base, "rule"}},
		executor.Op{Kind: "uci_set", Args: []string{base + ".name", name}},
		executor.Op{Kind: "uci_set", Args: []string{base + ".src", "*"}},
		executor.Op{Kind: "uci_set", Args: []string{base + ".src_mac", mac}},
		executor.Op{Kind: "uci_set", Args: []string{base + ".target", "REJECT"}},
		executor.Op{Kind: "uci_set", Args: []string{fwd, "rule"}},
		executor.Op{Kind: "uci_set", Args: []string{fwd + ".name", name + "-fwd"}},
		executor.Op{Kind: "uci_set", Args: []string{fwd + ".src", "*"}},
		executor.Op{Kind: "uci_set", Args: []string{fwd + ".dest", "*"}},
		executor.Op{Kind: "uci_set", Args: []string{fwd + ".src_mac", mac}},
		executor.Op{Kind: "uci_set", Args: []string{fwd + ".target", "REJECT"}},
	}
}

// wiredRejectDeleteOps removes whichever of the two rules exist: blocks set
// before #1608 only have the first.
func wiredRejectDeleteOps(section string) []executor.Op {
	var ops []executor.Op
	for _, base := range []string{"firewall." + section, "firewall." + section + wiredForwardSuffix} {
		if uciSectionExists(base) {
			ops = append(ops, executor.Op{Kind: "uci_delete", Args: []string{base}})
		}
	}
	return ops
}

// cableBlockSetOps are the firewall rules that block one wired client.
func cableBlockSetOps(mac string) []executor.Op {
	return wiredRejectSetOps("netgrip_block_"+strings.ReplaceAll(mac, ":", ""), "netgrip-block-"+mac, mac)
}

func setCableBlocked(mac string, blocked, suspended bool) (_ *[]Client, rolledBack bool, err error) {
	var undo undoLog
	defer undo.report(&rolledBack, &err)
	invalidateClients()
	if !serviceEnabledFn("firewall") {
		return nil, false, fmt.Errorf("blocking wired clients needs the firewall (gateway)")
	}
	if blocked && suspended {
		return nil, false, saveSuspendedCableBlock(mac)
	}
	snap, err := executor.Snapshot("firewall")
	if err != nil {
		return nil, false, err
	}
	rollback := func() {
		undo.restore("firewall", snap)
		_ = executor.Run(executor.Op{Kind: "initd", Args: []string{"firewall", "reload"}})
	}
	section := "netgrip_block_" + strings.ReplaceAll(mac, ":", "")
	var ops []executor.Op
	if blocked {
		ops = append(ops, cableBlockSetOps(mac)...)
	} else {
		ops = append(ops, wiredRejectDeleteOps(section)...)
	}
	ops = append(ops,
		executor.Op{Kind: "uci_commit", Args: []string{"firewall"}},
		executor.Op{Kind: "initd", Args: []string{"firewall", "reload"}},
	)
	if err := execOps(ops, nil); err != nil {
		rollback()
		return nil, true, err
	}
	return nil, false, nil
}

func wifiIfaceSections() []string {
	out, err := deadlineOutput("uci", "show", "wireless")
	if err != nil {
		return []string{}
	}
	return ownWifiSections(string(out))
}

// ownWifiSections lists the Wi-Fi networks this router offers, in the order
// they are declared. A client section (mode sta) is somebody else's network,
// saved by the repeater, and schedules, isolation or blocks do not apply to it.
func ownWifiSections(show string) []string {
	sections := parseUCIShow(show, "wireless")
	own := []string{}
	for _, line := range strings.Split(show, "\n") {
		name, ok := strings.CutSuffix(strings.TrimSpace(line), "=wifi-iface")
		name = strings.TrimPrefix(name, "wireless.")
		if ok && sections[name].Option("mode") != "sta" {
			own = append(own, name)
		}
	}
	return own
}

// ifaceBand resolves the band ("2g"/"5g"/...) of a wifi-iface section via
// its parent radio device.
func ifaceBand(section string) string {
	radio := uciGet("wireless." + section + ".device")
	if radio == "" {
		return ""
	}
	return uciGet("wireless." + radio + ".band")
}

// sectionsForBand filters wifi-iface sections down to one band. An empty
// band returns every section; an unknown band (not served by any radio)
// is an error so callers cannot silently no-op (#163).
func sectionsForBand(sections []string, band string, bandOf func(string) string) ([]string, error) {
	if band == "" {
		return sections, nil
	}
	var out []string
	for _, section := range sections {
		if bandOf(section) == band {
			out = append(out, section)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no wireless interface on band %s", band)
	}
	return out, nil
}

// denyListSections leaves out the networks that only admit the devices on
// their list (macfilter allow). Turning such a list into a deny list would
// shut out the devices it admits and let in everybody else, and lifting a
// block would take the device off it. A device that is not on the list is
// already out. One that is cannot be blocked from here.
func denyListSections(sections []string, mac string, blocked bool) ([]string, error) {
	out := make([]string, 0, len(sections))
	for _, section := range sections {
		base := "wireless." + section
		if uciGet(base+".macfilter") != "allow" {
			out = append(out, section)
			continue
		}
		if blocked && slices.Contains(strings.Fields(strings.ToLower(uciGet(base+".maclist"))), mac) {
			return nil, fmt.Errorf("the Wi-Fi network %q only admits the devices on its list: take this one off the list instead", uciGet(base+".ssid"))
		}
	}
	return out, nil
}

// BlockedClient is a MAC with an active block, whether or not the
// device is currently associated.
type BlockedClient struct {
	MAC               string   `json:"mac"`
	Type              string   `json:"type"`            // wifi | cable
	Bands             []string `json:"bands,omitempty"` // wifi only: 2g / 5g / 6g
	BlockedEverywhere bool     `json:"blocked_everywhere"`
}

// BlockedClients lists every MAC that is currently denied somewhere:
// wireless clients via macfilter=deny in any wifi-iface (#160), wired
// clients via a firewall REJECT rule (#96). Unlike ListClients, this
// does NOT require the device to be associated right now, so the
// modal can unblock a client that got kicked off the radios.
func BlockedClients() []BlockedClient {
	denied, avail := configuredBlockedBands()
	// Parental wifi blocks share the macfilter deny list; exclude the MACs the
	// scheduler owns so the manual block list only shows manual blocks (#304).
	parentalApplied := loadParentalLedger()
	out := make([]BlockedClient, 0, len(denied))
	for mac, set := range denied {
		if parentalApplied[mac] {
			continue
		}
		bands := bandsList(set)
		out = append(out, BlockedClient{
			MAC:               mac,
			Type:              "wifi",
			Bands:             bands,
			BlockedEverywhere: blockedEverywhere(set, avail),
		})
	}
	// Wired: firewall rules written by setCableBlocked.
	for mac := range cableBlockedSet() {
		already := false
		for i := range out {
			if out[i].MAC == mac {
				out[i].Type = "cable"
				already = true
				break
			}
		}
		if !already {
			out = append(out, BlockedClient{MAC: mac, Type: "cable"})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].MAC < out[j].MAC })
	return out
}

// cableBlockedSet returns the MACs of wired clients currently blocked by a
// firewall REJECT rule written by setCableBlocked (netgrip_block_* sections).
func cableBlockedSetImpl() map[string]bool {
	cmdOut, _ := deadlineOutput("sh", "-c", "uci show firewall | grep 'src_mac='")
	return parseCableBlocked(string(cmdOut))
}

// parseCableBlocked extracts the MACs from `uci show firewall` output lines
// that belong to a netgrip_block_* section (src_mac='<mac>').
func parseCableBlocked(output string) map[string]bool {
	out := map[string]bool{}
	for _, line := range strings.Split(strings.TrimSpace(output), "\n") {
		line = strings.TrimSpace(line)
		// Only the netgrip_block_* sections written by setCableBlocked count;
		// the section name carries the MAC without separators.
		if !strings.Contains(line, ".netgrip_block_") {
			continue
		}
		// firewall.netgrip_block_<mac>.src_mac='<mac>'
		eq := strings.Index(line, ".src_mac=")
		if eq < 0 {
			continue
		}
		start := strings.LastIndex(line[:eq], ".")
		if start < 0 {
			continue
		}
		mac := strings.ToLower(strings.Trim(line[eq+len(".src_mac="):], "'\""))
		if reMac.MatchString(mac) {
			out[mac] = true
		}
	}
	return out
}

// AvailableBands lists the wireless bands this router serves, for the
// clients payload (band selector in the block dialog).
func AvailableBands() []string {
	_, avail := blockedBands()
	return bandsList(avail)
}

func radiosForSections(sections []string) []string {
	seen := map[string]bool{}
	var radios []string
	for _, section := range sections {
		dev := uciGet("wireless." + section + ".device")
		if dev != "" && !seen[dev] {
			seen[dev] = true
			radios = append(radios, dev)
		}
	}
	return radios
}

// collapseByMAC keeps one row per device, preserving the order of the first
// appearance. The same MAC can reach the list twice while a client roams
// between interfaces (each hostapd object reports it) and, on a gateway, a
// wireless client can also be learned in the bridge FDB. The row kept is the
// most informative one: a wireless association with a signal, then one with
// an address, and traffic breaks a tie so the counters do not jump between
// polls.
func collapseByMAC(clients []Client) []Client {
	if len(clients) < 2 {
		return clients
	}
	index := make(map[string]int, len(clients))
	out := make([]Client, 0, len(clients))
	for _, c := range clients {
		if i, ok := index[c.MAC]; ok {
			if betterClient(c, out[i]) {
				out[i] = c
			}
			continue
		}
		index[c.MAC] = len(out)
		out = append(out, c)
	}
	return out
}

// betterClient reports whether a should replace b for the same MAC.
func betterClient(a, b Client) bool {
	sa, sb := clientInfoScore(a), clientInfoScore(b)
	if sa != sb {
		return sa > sb
	}
	return a.RxBytes+a.TxBytes > b.RxBytes+b.TxBytes
}

// clientInfoScore ranks how much a row says about the device: wireless over
// wired, signal over none, and an address over an empty one.
func clientInfoScore(c Client) int {
	score := 0
	if c.Type != "cable" {
		score += 4
	}
	if c.Signal != 0 {
		score += 2
	}
	if c.IP != "" {
		score++
	}
	return score
}
