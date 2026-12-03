package modules

import (
	"net"
	"sort"
	"strings"
)

// Per-domain aggregation for the traffic page (#1010).
//
// netifyd sees two names per flow: the TLS SNI (host_server_name) and the DNS
// name it resolved (dns_host_name). The app table credits bytes to the
// application as soon as nDPI names it, which is the right label for "what
// kind of traffic is this" but hides which sites it is. This table keeps the
// domain on its own, so one can be read without the other.
//
// A URL path is out of reach: HTTPS encrypts it. The domain is the finest
// grain the router can see, and that is what the page says.

// NetifydDomain is one site as the router saw it.
type NetifydDomain struct {
	Name       string `json:"name"`
	Bytes      int64  `json:"bytes"`
	LocalBytes int64  `json:"local_bytes"`
	OtherBytes int64  `json:"other_bytes"`
	Flows      int    `json:"flows"`
}

// creditDomainLocked adds a flow delta to its domain, creating the entry and
// counting the flow once. LAN names and IP literals are not sites.
func (t *netifydAppTable) creditDomainLocked(f *netifydFlow, local, other, total int64) {
	name := domainName(f.hostName)
	if name == "" {
		return
	}
	d, ok := t.domains[name]
	if !ok {
		d = &NetifydDomain{Name: name}
		t.domains[name] = d
		if len(t.domains) > t.maxDomains {
			t.evictSmallestDomain()
		}
	}
	d.Bytes += total
	d.LocalBytes += local
	d.OtherBytes += other
	if !f.domainCounted {
		d.Flows++
		f.domainCounted = true
	}
}

// Domains returns a sorted snapshot of the site table.
func (t *netifydAppTable) Domains() []NetifydDomain {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]NetifydDomain, 0, len(t.domains))
	for _, d := range t.domains {
		out = append(out, *d)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Bytes != out[j].Bytes {
			return out[i].Bytes > out[j].Bytes
		}
		return strings.Compare(out[i].Name, out[j].Name) < 0
	})
	return out
}

func (t *netifydAppTable) evictSmallestDomain() {
	var victim string
	var minBytes int64 = -1
	for name, d := range t.domains {
		if minBytes < 0 || d.Bytes < minBytes {
			minBytes = d.Bytes
			victim = name
		}
	}
	if victim != "" {
		delete(t.domains, victim)
	}
}

// domainName normalises the name netifyd reported. It returns "" for
// anything that is not a public DNS name: IP literals, mDNS/local names, the
// bare service names netifyd sometimes reports and the literal "unknown".
func domainName(raw string) string {
	name := strings.ToLower(strings.TrimSpace(raw))
	name = strings.TrimSuffix(name, ".")
	if i := strings.LastIndex(name, ":"); i > 0 && !strings.Contains(name[i+1:], "]") {
		// host:port, but not an IPv6 literal (which carries several colons).
		if strings.Count(name, ":") == 1 && isDigits(name[i+1:]) {
			name = name[:i]
		}
	}
	name = strings.Trim(name, "[]")
	if name == "" || name == "unknown" || !strings.Contains(name, ".") || len(name) > 253 {
		return ""
	}
	if net.ParseIP(name) != nil {
		return ""
	}
	if strings.HasPrefix(name, "_") {
		return ""
	}
	for _, suffix := range []string{".local", ".lan", ".home.arpa", ".arpa", ".localdomain", ".invalid"} {
		if strings.HasSuffix(name, suffix) {
			return ""
		}
	}
	// A label may not carry spaces or underscores: those are service names,
	// not sites.
	for _, label := range strings.Split(name, ".") {
		if label == "" || strings.ContainsAny(label, " _") {
			return ""
		}
	}
	return name
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}
