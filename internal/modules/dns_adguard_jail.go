package modules

import (
	"bufio"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// AdGuard Home jail (#1085). The isolation is provided by the OpenWrt
// package, not by the panel: its init script runs the daemon under procd with
// its own user/group, its own config and work directories and
// --no-check-update, and 25.12 wraps it in ujail with a capabilities file.
//
// Forking the package to shackle it further would mean owning a Go daemon's
// packaging on a router, so the panel does what it can do honestly: read what
// the package is doing and show it, flagging the day someone weakens it (user
// root, or an init script without --no-check-update).

var (
	adGuardInitPath     = "/etc/init.d/adguardhome"
	adGuardProcRoot     = "/proc"
	adGuardCapabilities = "/etc/capabilities/adguardhome.json"
)

// AdGuardJailProbe reports how the daemon is confined today.
type AdGuardJailProbe struct {
	// Installed is false when the package's init script is missing.
	Installed bool `json:"installed"`
	// User and Group come from UCI, with the package defaults when unset.
	User    string `json:"user"`
	Group   string `json:"group"`
	WorkDir string `json:"work_dir"`
	Config  string `json:"config"`
	// NoUpdateCheck and Jail come from the init script itself: the first is
	// the flag that keeps the daemon from fetching its own updates, the
	// second is ujail/procd confinement.
	NoUpdateCheck bool `json:"no_update_check"`
	Jail          bool `json:"jail"`
	Capabilities  bool `json:"capabilities"`
	// RunUser is the owner of the running process, empty when it is not
	// running. It is what the kernel says, not what the config claims.
	RunUser string `json:"run_user,omitempty"`
	// Warnings names what looks wrong; empty is good.
	Warnings []string `json:"warnings"`
}

// parseAdGuardInitJail reads the shape of the package's init script.
func parseAdGuardInitJail(script string) (noUpdateCheck, jail bool) {
	noUpdateCheck = strings.Contains(script, "--no-check-update")
	jail = strings.Contains(script, "procd_set_param user") ||
		strings.Contains(script, "ujail")
	return noUpdateCheck, jail
}

// parseProcStatusUser returns the effective uid of a process from its
// /proc/<pid>/status, and the user name when /etc/passwd can resolve it.
func parseProcStatusUser(status string) (uid int, ok bool) {
	for _, line := range strings.Split(status, "\n") {
		if !strings.HasPrefix(line, "Uid:") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			return 0, false
		}
		n, err := strconv.Atoi(fields[1])
		if err != nil {
			return 0, false
		}
		return n, true
	}
	return 0, false
}

// userNameForUID resolves a uid through /etc/passwd without cgo.
func userNameForUID(uid int) string {
	file, err := os.Open("/etc/passwd")
	if err != nil {
		return ""
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		parts := strings.Split(scanner.Text(), ":")
		if len(parts) < 3 {
			continue
		}
		if n, err := strconv.Atoi(parts[2]); err == nil && n == uid {
			return parts[0]
		}
	}
	return ""
}

// adGuardRunUser finds the daemon in /proc and returns its user name.
func adGuardRunUser() string {
	entries, err := os.ReadDir(adGuardProcRoot)
	if err != nil {
		return ""
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if _, err := strconv.Atoi(e.Name()); err != nil {
			continue
		}
		comm, err := os.ReadFile(filepath.Join(adGuardProcRoot, e.Name(), "comm"))
		if err != nil || strings.TrimSpace(string(comm)) != "AdGuardHome" {
			continue
		}
		status, err := os.ReadFile(filepath.Join(adGuardProcRoot, e.Name(), "status"))
		if err != nil {
			continue
		}
		if uid, ok := parseProcStatusUser(string(status)); ok {
			if name := userNameForUID(uid); name != "" {
				return name
			}
			return strconv.Itoa(uid)
		}
	}
	return ""
}

// ProbeAdGuardJail reads the package's confinement and what is running.
func ProbeAdGuardJail() AdGuardJailProbe {
	probe := AdGuardJailProbe{Warnings: []string{}}
	script, err := os.ReadFile(adGuardInitPath)
	if err != nil {
		return probe
	}
	probe.Installed = true
	probe.NoUpdateCheck, probe.Jail = parseAdGuardInitJail(string(script))
	probe.User = uciGet("adguardhome.config.user")
	if probe.User == "" {
		probe.User = "adguardhome"
	}
	probe.Group = uciGet("adguardhome.config.group")
	if probe.Group == "" {
		probe.Group = "adguardhome"
	}
	probe.WorkDir = uciGet("adguardhome.config.work_dir")
	probe.Config = uciGet("adguardhome.config.config_file")
	if _, err := os.Stat(adGuardCapabilities); err == nil {
		probe.Capabilities = true
	}
	probe.RunUser = adGuardRunUser()

	switch {
	case probe.User == "root" || probe.Group == "root":
		probe.Warnings = append(probe.Warnings, "adguardhome runs as root in UCI")
	case probe.RunUser == "root":
		probe.Warnings = append(probe.Warnings, "the running AdGuardHome process belongs to root")
	}
	if !probe.NoUpdateCheck {
		probe.Warnings = append(probe.Warnings, "the init script does not pass --no-check-update")
	}
	if !probe.Jail {
		probe.Warnings = append(probe.Warnings, "the init script does not confine the daemon (no procd user or ujail)")
	}
	return probe
}
