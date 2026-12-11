package modules

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/gnacho/netgrip/internal/executor"
)

// AdGuard DNS fallback (#1085). When the panel hands DNS over to AdGuard Home
// it points dnsmasq at 127.0.0.1#<port> and sets noresolv=1, so dnsmasq has
// no other resolver: if AdGuard stops answering, every name on the LAN stops
// resolving while the router is up. This guard watches the listener with a
// real DNS query (not a pid) and, after two consecutive failures, adds the
// previous upstreams back so dnsmasq answers unfiltered; when AdGuard answers
// twice in a row, it removes them again.
//
// The thresholds are hysteresis on purpose: one missed query on a busy router
// is not an outage, and one answered query does not mean it is back.

var (
	adGuardFallbackPath = "/etc/netgrip/adguard_fallback.json"
	adGuardProbeHost    = "127.0.0.1"
)

const (
	adGuardFailThreshold = 2
	adGuardOKThreshold   = 2
	adGuardProbeTimeout  = 2 * time.Second
	adGuardGuardEvery    = 30 * time.Second
)

type adGuardFallbackState struct {
	Engaged bool     `json:"engaged"`
	Servers []string `json:"servers,omitempty"` // upstreams this guard added
	Fails   int      `json:"fails"`
	Oks     int      `json:"oks"`
	// LastProbe is when the guard last asked the listener, in unix seconds,
	// and LastProbeOK its verdict: the panel shows both so "filtering off"
	// can say when that was decided.
	LastProbe   int64 `json:"last_probe,omitempty"`
	LastProbeOK bool  `json:"last_probe_ok"`
}

// AdGuardFallbackStatus is the read-only view of the guard.
type AdGuardFallbackStatus struct {
	// Protected: dnsmasq currently forwards to the local AdGuard listener.
	Protected bool     `json:"protected"`
	Engaged   bool     `json:"engaged"`
	Servers   []string `json:"servers,omitempty"`
	LastProbe int64    `json:"last_probe,omitempty"`
	LastOK    bool     `json:"last_ok"`
	// NoUpstreams: DNS is handed to AdGuard and the guard has nothing to
	// fall back to, so an outage would leave the LAN without resolution.
	// The card says so instead of staying silent (#1184).
	NoUpstreams bool `json:"no_upstreams,omitempty"`
}

func adGuardFallbackStatusFor(st dnsmasqState, fb adGuardFallbackState) AdGuardFallbackStatus {
	protected := adGuardProtected(st)
	return AdGuardFallbackStatus{
		Protected:   protected,
		Engaged:     fb.Engaged,
		Servers:     fb.Servers,
		LastProbe:   fb.LastProbe,
		LastOK:      fb.LastProbeOK,
		NoUpstreams: protected && len(adGuardFallbackUpstreamsNow()) == 0,
	}
}

// AdGuardFallbackStatusNow reads the live state for the panel.
func AdGuardFallbackStatusNow() AdGuardFallbackStatus {
	return adGuardFallbackStatusFor(dnsmasqStateNow(), loadAdGuardFallbackState())
}

func loadAdGuardFallbackState() adGuardFallbackState {
	var st adGuardFallbackState
	if data, err := os.ReadFile(adGuardFallbackPath); err == nil {
		_ = json.Unmarshal(data, &st)
	}
	return st
}

func saveAdGuardFallbackState(st adGuardFallbackState) error {
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(adGuardFallbackPath, data)
}

// observe applies the hysteresis. It mutates the counters and reports whether
// the caller has to engage or release the fallback on this tick.
func (s *adGuardFallbackState) observe(ok bool) (engage, release bool) {
	if ok {
		s.Fails = 0
		if !s.Engaged {
			s.Oks = 0
			return false, false
		}
		s.Oks++
		if s.Oks >= adGuardOKThreshold {
			s.Oks = 0
			return false, true
		}
		return false, false
	}
	s.Oks = 0
	if s.Engaged {
		return false, false
	}
	s.Fails++
	if s.Fails >= adGuardFailThreshold {
		s.Fails = 0
		return true, false
	}
	return false, false
}

// buildDNSQuery is a minimal A/IN query: header, one question, no EDNS.
func buildDNSQuery(id uint16, domain string) []byte {
	msg := make([]byte, 12, 12+len(domain)+6)
	binary.BigEndian.PutUint16(msg[0:2], id)
	binary.BigEndian.PutUint16(msg[2:4], 0x0100) // recursion desired
	binary.BigEndian.PutUint16(msg[4:6], 1)      // QDCOUNT
	for _, label := range strings.Split(strings.TrimSuffix(domain, "."), ".") {
		msg = append(msg, byte(len(label)))
		msg = append(msg, label...)
	}
	msg = append(msg, 0)    // root label
	msg = append(msg, 0, 1) // QTYPE A
	msg = append(msg, 0, 1) // QCLASS IN
	return msg
}

// dnsResponseOK accepts any well-formed answer to our query: a resolver that
// says NXDOMAIN is still a resolver that answers, which is all this guard
// needs to know.
func dnsResponseOK(msg []byte, id uint16) bool {
	if len(msg) < 12 {
		return false
	}
	if binary.BigEndian.Uint16(msg[0:2]) != id {
		return false
	}
	return msg[2]&0x80 != 0 // QR: this is a response
}

// probeAdGuardDNS asks the local listener for one name. addr is host:port.
func probeAdGuardDNS(addr, domain string, timeout time.Duration) error {
	id := uint16(time.Now().UnixNano())
	query := buildDNSQuery(id, domain)
	conn, err := net.DialTimeout("udp", addr, timeout)
	if err != nil {
		return err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(timeout))
	if _, err := conn.Write(query); err != nil {
		return err
	}
	buf := make([]byte, 512)
	n, err := conn.Read(buf)
	if err != nil {
		return err
	}
	if !dnsResponseOK(buf[:n], id) {
		return fmt.Errorf("unexpected DNS reply from %s", addr)
	}
	return nil
}

// adGuardFallbackUpstreams returns the upstreams to add when AdGuard stops
// answering: the servers dnsmasq had before the handoff, minus the AdGuard
// forwarder itself. A handoff from a default OpenWrt dnsmasq (noresolv=0, no
// explicit server= lines) snapshots an empty list, so this may legitimately
// return nothing; see adGuardFallbackUpstreamsNow for the second source.
func adGuardFallbackUpstreams(backup *adGuardDNSBackup) []string {
	if backup == nil {
		return nil
	}
	out := []string{}
	for _, s := range backup.Servers {
		s = strings.TrimSpace(s)
		if s == "" || reAdGuardForwarder.MatchString(s) {
			continue
		}
		out = append(out, s)
	}
	return out
}

// adGuardForwarderPort reads the port from the live AdGuard forwarder dnsmasq
// is configured with ("127.0.0.1#3053"), so the probe follows the port in use
// instead of a value snapshotted at handoff time. The AX9000 backup still said
// 5353 while AdGuard listened on 3053, which made every probe fail and would
// have pinned the fallback engaged forever (#1184).
func adGuardForwarderPort(st dnsmasqState) int {
	for _, f := range adGuardForwarders(st.servers) {
		i := strings.LastIndex(f, "#")
		if i < 0 {
			continue
		}
		p, err := strconv.Atoi(strings.TrimSpace(f[i+1:]))
		if err == nil && p > 0 && p < 65536 {
			return p
		}
	}
	return 0
}

// wanResolvFile is where netifd writes the resolvers the WAN hands out. It is
// the real fallback when the pre-handoff dnsmasq had no explicit server lines.
var wanResolvFile = "/tmp/resolv.conf.d/resolv.conf.auto"

// parseNameservers returns the nameserver entries of a resolv.conf body,
// skipping loopback and duplicates.
func parseNameservers(raw string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, line := range strings.Split(raw, "\n") {
		f := strings.Fields(line)
		if len(f) < 2 || f[0] != "nameserver" {
			continue
		}
		ip := f[1]
		if strings.HasPrefix(ip, "127.") || ip == "::1" || ip == "0.0.0.0" {
			continue
		}
		if seen[ip] {
			continue
		}
		seen[ip] = true
		out = append(out, ip)
	}
	return out
}

// adGuardFallbackUpstreamsNow is what the guard would add right now: the
// snapshotted upstreams when the handoff had some, the WAN resolvers
// otherwise. Before #1184 the second source did not exist, so every router
// whose dnsmasq used the WAN resolvers ran with no fallback at all.
func adGuardFallbackUpstreamsNow() []string {
	if ups := adGuardFallbackUpstreams(loadAdGuardBackup()); len(ups) > 0 {
		return ups
	}
	raw, err := os.ReadFile(wanResolvFile)
	if err != nil {
		return nil
	}
	return parseNameservers(string(raw))
}

// adGuardFallbackOps is the UCI change for each transition, as ops so it goes
// through the same snapshot and rollback as every other write.
func adGuardFallbackOps(engage bool, servers []string) []executor.Op {
	kind := "uci_del_list"
	if engage {
		kind = "uci_add_list"
	}
	ops := make([]executor.Op, 0, len(servers))
	for _, s := range servers {
		ops = append(ops, executor.Op{Kind: kind, Args: []string{"dhcp.@dnsmasq[0].server", s}})
	}
	return ops
}

// EvaluateAdGuardDNS runs one guard tick. It does nothing unless dnsmasq is
// currently forwarding to AdGuard Home, so a panel that never enabled the
// handoff is untouched.
func EvaluateAdGuardDNS() error {
	st0 := dnsmasqStateNow()
	if !adGuardProtected(st0) {
		return nil
	}
	upstreams := adGuardFallbackUpstreamsNow()
	st := loadAdGuardFallbackState()
	port := adGuardForwarderPort(st0)
	if port == 0 {
		port = adGuardDefaultDNSPort
		if backup := loadAdGuardBackup(); backup != nil && backup.Port > 0 {
			port = backup.Port
		}
	}
	err := probeAdGuardDNS(net.JoinHostPort(adGuardProbeHost, fmt.Sprint(port)), adGuardProbeDomain, adGuardProbeTimeout)
	st.LastProbe = time.Now().Unix()
	st.LastProbeOK = err == nil
	if len(upstreams) == 0 {
		// No safe fallback exists (no snapshot and no WAN resolvers): record
		// the probe so the card can say "no fallback" (#1184), but never
		// engage with an empty server list.
		return saveAdGuardFallbackState(st)
	}
	engage, release := st.observe(err == nil)
	switch {
	case engage:
		if applyErr := executor.Apply(adGuardFallbackOps(true, upstreams), nil); applyErr != nil {
			return fmt.Errorf("add fallback upstreams: %w", applyErr)
		}
		st.Engaged = true
		st.Servers = upstreams
	case release:
		if applyErr := executor.Apply(adGuardFallbackOps(false, st.Servers), nil); applyErr != nil {
			return fmt.Errorf("remove fallback upstreams: %w", applyErr)
		}
		st.Engaged = false
		st.Servers = nil
	}
	return saveAdGuardFallbackState(st)
}

// StartAdGuardDNSGuard runs EvaluateAdGuardDNS on a ticker.
func StartAdGuardDNSGuard() {
	go func() {
		for {
			_ = EvaluateAdGuardDNS()
			time.Sleep(adGuardGuardEvery)
		}
	}()
}
