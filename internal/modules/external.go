package modules

import (
	"net"
	"strconv"
	"strings"
)

// ExternalCandidate is one hostname the panel can be reached on from the
// outside, already turned into a URL with the panel scheme and port.
type ExternalCandidate struct {
	Host   string `json:"host"`
	URL    string `json:"url"`
	Source string `json:"source"` // "tunnel", "wireguard" or "ddns"
}

// ExternalAccess is the address a phone should use when it is not on the LAN.
// The WireGuard endpoint wins because it is the name the user already chose
// for reaching the router from outside, and every DDNS domain follows as an
// alternative (the panel may sit behind a different hostname).
type ExternalAccess struct {
	URL        string              `json:"url"`
	Host       string              `json:"host"`
	Source     string              `json:"source"`
	Port       int                 `json:"port"`
	HTTPS      bool                `json:"https"`
	WanIP      string              `json:"wan_ip"`
	Candidates []ExternalCandidate `json:"candidates"`
}

// externalHost normalizes a stored endpoint: no scheme, no trailing slash and
// no port. An empty result means there is no usable host.
func externalHost(raw string) string {
	host := strings.TrimSpace(raw)
	host = strings.TrimPrefix(host, "https://")
	host = strings.TrimPrefix(host, "http://")
	host = strings.TrimSuffix(host, "/")
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	return host
}

// externalURL builds the panel URL for a host. Ports that are the scheme
// default are omitted so the link stays readable.
func externalURL(host string, port int, https bool) string {
	host = externalHost(host)
	if host == "" {
		return ""
	}
	scheme := "http"
	if https {
		scheme = "https"
	}
	if port <= 0 || (https && port == 443) || (!https && port == 80) {
		return scheme + "://" + host
	}
	return scheme + "://" + host + ":" + strconv.Itoa(port)
}

// pickExternalHost returns the preferred external name and where it came from.
// The WireGuard endpoint is what the user configured for outside access, so
// it goes first. The first enabled DDNS domain is the fallback.
func pickExternalHost(wgEndpoint string, entries []DDNSEntry) (string, string) {
	if host := externalHost(wgEndpoint); host != "" {
		return host, "wireguard"
	}
	for _, e := range entries {
		if !e.Enabled {
			continue
		}
		if host := externalHost(e.Domain); host != "" {
			return host, "ddns"
		}
	}
	return "", ""
}

// ProbeExternalAccess resolves the address a phone should try when the LAN is
// unreachable. Read-only.
func ProbeExternalAccess(port int, https bool) *ExternalAccess {
	entries := ProbeDDNS().Entries
	host, source := pickExternalHost(storedWGEndpoint(), entries)
	out := &ExternalAccess{
		Host:       host,
		Source:     source,
		Port:       port,
		HTTPS:      https,
		WanIP:      wanIPv4(),
		URL:        externalURL(host, port, https),
		Candidates: []ExternalCandidate{},
	}
	seen := map[string]bool{}
	// The reverse proxy is the one address that works with nothing else set
	// up on the phone, and it has its own port.
	if t := loadRemoteTunnel(); t.Enabled {
		out.URL, out.Host, out.Source = t.URL, externalHost(t.URL), "tunnel"
		seen[out.Host] = true
		out.Candidates = append(out.Candidates, ExternalCandidate{Host: out.Host, URL: out.URL, Source: "tunnel"})
	}
	add := func(candidateHost, candidateSource string) {
		candidateHost = externalHost(candidateHost)
		if candidateHost == "" || seen[candidateHost] {
			return
		}
		seen[candidateHost] = true
		out.Candidates = append(out.Candidates, ExternalCandidate{
			Host:   candidateHost,
			URL:    externalURL(candidateHost, port, https),
			Source: candidateSource,
		})
	}
	if wg := externalHost(storedWGEndpoint()); wg != "" {
		add(wg, "wireguard")
	}
	for _, e := range entries {
		if e.Enabled {
			add(e.Domain, "ddns")
		}
	}
	return out
}
