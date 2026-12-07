package modules

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"

	"github.com/gnacho/netgrip/internal/executor"
)

// Services the panel does not manage (#1041). The panel covers a set of
// daemons with its own cards; anything else someone enabled on the router is
// invisible unless you know to look. This lists those, read-only: the panel is
// not going to grow a card for every package, but it can say "these start at
// boot and none of them is ours".
type UnmanagedService struct {
	Name string `json:"name"`
	// Running comes from the init script ("running"), the same check the
	// panel uses elsewhere.
	Running bool `json:"running"`
}

type UnmanagedServicesProbe struct {
	Services []UnmanagedService `json:"services"`
}

// managedServices are the init scripts a panel card already drives. Keep this
// in sync when a card is added: a stale entry only hides a service, it never
// shows a false one.
var managedServices = map[string]bool{
	"netgrip":     true,
	"dnsmasq":     true,
	"odhcpd":      true,
	"firewall":    true,
	"network":     true,
	"wireless":    true,
	"dropbear":    true,
	"uhttpd":      true,
	"rpcd":        true,
	"adguardhome": true,
	"banip":       true,
	"openvpn":     true,
	"wireguard":   true,
	"tailscale":   true,
	"sqm":         true,
	"mwan3":       true,
	"minidlna":    true,
	"samba4":      true,
	"nlbwmon":     true,
	"netifyd":     true,
	"snmpd":       true,
	"webdav":      true,
	"usteer":      true,
	"cron":        true,
	"log":         true,
	"sysntpd":     true,
	"led":         true,
	"gpio_switch": true,
}

var reStartupLink = regexp.MustCompile(`^S[0-9]+(.+)$`)

// probeUnmanagedServices walks the enabled rc.d links, drops the ones the
// panel owns and reports the rest with their running state. Directories and
// the running check are parameters so the test does not need a router.
func probeUnmanagedServices(rcdDir, initdDir string, running func(string) bool) UnmanagedServicesProbe {
	probe := UnmanagedServicesProbe{Services: []UnmanagedService{}}
	entries, err := os.ReadDir(rcdDir)
	if err != nil {
		return probe
	}
	seen := map[string]bool{}
	for _, e := range entries {
		m := reStartupLink.FindStringSubmatch(e.Name())
		if m == nil {
			continue
		}
		svc := m[1]
		if seen[svc] || managedServices[svc] {
			continue
		}
		seen[svc] = true
		if info, err := os.Stat(filepath.Join(initdDir, svc)); err != nil || info.IsDir() {
			continue
		}
		probe.Services = append(probe.Services, UnmanagedService{Name: svc, Running: running(svc)})
	}
	sort.Slice(probe.Services, func(i, j int) bool { return probe.Services[i].Name < probe.Services[j].Name })
	return probe
}

// ProbeUnmanagedServices is the API entry point.
func ProbeUnmanagedServices() UnmanagedServicesProbe {
	return probeUnmanagedServices(rcdDir, initdDir, executor.ServiceRunning)
}
