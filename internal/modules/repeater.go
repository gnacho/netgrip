package modules

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gnacho/netgrip/internal/executor"
)

// Travel repeater (#1101). OpenWrt already has the piece: travelmate manages
// the uplink station, the captive portal login, the failover and the scan.
// Reimplementing that would duplicate a maintained daemon, so the panel
// integrates it: read its state, add and remove uplink sections, and turn it
// on.
//
// Verified against the package (25.12.5: travelmate-2.4.9-r7): uplink
// sections are `config uplink` with device/ssid/bssid/key/enabled, the global
// section carries trm_enabled/trm_captive/trm_radio, and the init script
// offers scan/setup/status/start/stop.
var travelmateInit = "/etc/init.d/travelmate"

type RepeaterUplink struct {
	Section string `json:"section"`
	SSID    string `json:"ssid"`
	Radio   string `json:"radio,omitempty"`
	Enabled bool   `json:"enabled"`
	// HasKey says a key is set without ever sending it back to the browser.
	HasKey bool `json:"has_key"`
}

type RepeaterProbe struct {
	Installed bool `json:"installed"`
	Enabled   bool `json:"enabled"`
	Running   bool `json:"running"`
	// Captive is travelmate's captive portal handling (trm_captive).
	Captive   bool   `json:"captive"`
	Proactive bool   `json:"proactive"`
	Radio     string `json:"radio,omitempty"`
	// Iface is travelmate's uplink interface (trm_iface). Empty means the
	// one-time `setup` has not run: the uplink sections are stored but
	// travelmate has no interface to bring up, so nothing connects.
	Iface     string           `json:"iface,omitempty"`
	SetupDone bool             `json:"setup_done"`
	Uplinks   []RepeaterUplink `json:"uplinks"`
}

// repeaterUplinks reads the uplink sections from `uci show travelmate`.
func repeaterUplinks(show string) []RepeaterUplink {
	sections := parseUCIShow(show, "travelmate")
	out := []RepeaterUplink{}
	for name, s := range sections {
		if s.Type != "uplink" {
			continue
		}
		uplink := RepeaterUplink{
			Section: name,
			SSID:    s.Option("ssid"),
			Radio:   s.Option("device"),
			Enabled: s.Option("enabled") != "0",
			HasKey:  s.Option("key") != "",
		}
		out = append(out, uplink)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].SSID < out[j].SSID })
	return out
}

// ProbeRepeater reads the travelmate state.
func ProbeRepeater() RepeaterProbe {
	probe := RepeaterProbe{Uplinks: []RepeaterUplink{}}
	if _, err := os.Stat(travelmateInit); err != nil {
		return probe
	}
	probe.Installed = true
	probe.Enabled = executor.ServiceEnabled("travelmate")
	probe.Running = executor.ServiceRunning("travelmate")
	probe.Captive = uciGet("travelmate.global.trm_captive") != "0"
	probe.Proactive = uciGet("travelmate.global.trm_proactive") == "1"
	probe.Radio = uciGet("travelmate.global.trm_radio")
	probe.Iface = uciGet("travelmate.global.trm_iface")
	probe.SetupDone = probe.Iface != ""
	if out, err := uciExec("show", "travelmate"); err == nil {
		probe.Uplinks = repeaterUplinks(string(out))
	}
	return probe
}

var reUplinkSection = regexp.MustCompile(`[^a-z0-9]+`)

// uplinkSectionName derives a stable section name from the SSID, so adding
// the same network twice updates it instead of stacking duplicates.
func uplinkSectionName(ssid string) string {
	name := strings.ToLower(strings.TrimSpace(ssid))
	name = reUplinkSection.ReplaceAllString(name, "_")
	name = strings.Trim(name, "_")
	if name == "" {
		name = "uplink"
	}
	return "ng_" + name
}

// repeaterUplinkOps writes (or updates) one uplink section.
func repeaterUplinkOps(ssid, key, radio string, enabled bool) []executor.Op {
	sec := "travelmate." + uplinkSectionName(ssid)
	enabledVal := "0"
	if enabled {
		enabledVal = "1"
	}
	ops := []executor.Op{
		{Kind: "uci_set", Args: []string{sec, "uplink"}},
		{Kind: "uci_set", Args: []string{sec + ".ssid", ssid}},
		{Kind: "uci_set", Args: []string{sec + ".enabled", enabledVal}},
	}
	if radio != "" {
		ops = append(ops, executor.Op{Kind: "uci_set", Args: []string{sec + ".device", radio}})
	}
	// An empty key leaves the stored one alone: the form never receives it,
	// so an empty field means "unchanged", not "open network".
	if key != "" {
		ops = append(ops, executor.Op{Kind: "uci_set", Args: []string{sec + ".key", key}})
	}
	ops = append(ops,
		executor.Op{Kind: "uci_commit", Args: []string{"travelmate"}},
		executor.Op{Kind: "initd", Args: []string{"travelmate", "restart"}},
	)
	return ops
}

// SetRepeaterUplink adds or updates an uplink and applies it.
func SetRepeaterUplink(ssid, key, radio string, enabled bool) (*RepeaterProbe, bool, error) {
	if strings.TrimSpace(ssid) == "" {
		probe := ProbeRepeater()
		return &probe, false, fmt.Errorf("ssid is required")
	}
	probe := ProbeRepeater()
	if !probe.Installed {
		return &probe, false, fmt.Errorf("travelmate is not installed")
	}
	if err := executor.Apply(repeaterUplinkOps(strings.TrimSpace(ssid), key, radio, enabled), nil); err != nil {
		return &probe, true, err
	}
	after := ProbeRepeater()
	return &after, false, nil
}

// SetRepeaterEnabled turns the service on or off (trm_enabled plus the init
// script).
func SetRepeaterEnabled(enable bool) (*RepeaterProbe, bool, error) {
	probe := ProbeRepeater()
	if !probe.Installed {
		return &probe, false, fmt.Errorf("travelmate is not installed")
	}
	val := "0"
	if enable {
		val = "1"
	}
	ops := []executor.Op{
		{Kind: "uci_set", Args: []string{"travelmate.global.trm_enabled", val}},
		{Kind: "uci_commit", Args: []string{"travelmate"}},
	}
	if enable {
		ops = append(ops,
			executor.Op{Kind: "initd", Args: []string{"travelmate", "enable"}},
			executor.Op{Kind: "initd", Args: []string{"travelmate", "restart"}},
		)
	} else {
		ops = append(ops, executor.Op{Kind: "initd", Args: []string{"travelmate", "stop"}})
	}
	if err := executor.Apply(ops, nil); err != nil {
		return &probe, true, err
	}
	after := ProbeRepeater()
	return &after, false, nil
}

// RepeaterScan is one nearby network as travelmate's scan reports it
// (src/scan.uc writes the array to /var/run/travelmate/travelmate.scan).
type RepeaterScan struct {
	SSID      string `json:"ssid"`
	BSSID     string `json:"bssid,omitempty"`
	Channel   int    `json:"channel,omitempty"`
	Quality   int    `json:"quality"`
	Hidden    bool   `json:"hidden,omitempty"`
	Encrypted bool   `json:"encrypted"`
}

// travelmateScanPath is a var so tests can point it at a temp file.
var travelmateScanPath = "/var/run/travelmate/travelmate.scan"

// parseRepeaterScan reads travelmate's scan file. travelmate 2.x writes one
// line per network in this shape (see f_scan in travelmate-functions.sh):
//
//	quality channel bssid wpa-versions cipher auth ssid
//
// where ssid is quoted ("My net") or the literal word hidden for an empty
// name. It is NOT JSON, which the earlier parser assumed, so the scan always
// came back empty. A JSON array is still accepted as a fallback for a version
// that writes one.
func parseRepeaterScan(raw []byte) []RepeaterScan {
	if rows := parseRepeaterScanJSON(raw); rows != nil {
		return rows
	}
	out := []RepeaterScan{}
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimRight(line, "\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		if row, ok := parseRepeaterScanLine(line); ok {
			out = append(out, row)
		}
	}
	return out
}

// parseRepeaterScanJSON returns nil when the text is not a JSON array, so the
// line parser gets a turn.
func parseRepeaterScanJSON(raw []byte) []RepeaterScan {
	var rows []struct {
		SSID      string `json:"ssid"`
		BSSID     string `json:"bssid"`
		Channel   int    `json:"channel"`
		Quality   int    `json:"quality"`
		Hidden    bool   `json:"hidden"`
		Encrypted bool   `json:"encrypted"`
	}
	if err := json.Unmarshal(raw, &rows); err != nil {
		return nil
	}
	out := make([]RepeaterScan, 0, len(rows))
	for _, r := range rows {
		out = append(out, RepeaterScan{
			SSID: r.SSID, BSSID: r.BSSID, Channel: r.Channel,
			Quality: r.Quality, Hidden: r.Hidden, Encrypted: r.Encrypted,
		})
	}
	return out
}

// parseRepeaterScanLine parses one travelmate line. ssid is the last field and
// may contain spaces, so the quoted part is taken whole: everything between
// the first and the last quote is the name (quotes inside it are escaped).
func parseRepeaterScanLine(line string) (RepeaterScan, bool) {
	row := RepeaterScan{}
	var head string
	if q1 := strings.Index(line, "\""); q1 >= 0 {
		q2 := strings.LastIndex(line, "\"")
		if q2 <= q1 {
			return row, false
		}
		row.SSID = strings.ReplaceAll(line[q1+1:q2], "\\\"", "\"")
		head = line[:q1]
	} else {
		// No quotes: the SSID is the trailing word, "hidden" for a hidden net.
		fields := strings.Fields(line)
		if len(fields) == 0 {
			return row, false
		}
		last := fields[len(fields)-1]
		if last == "hidden" {
			row.Hidden = true
		} else {
			row.SSID = last
		}
		head = strings.TrimSuffix(line, last)
	}
	f := strings.Fields(head)
	if len(f) < 3 {
		return row, false
	}
	row.Quality, _ = strconv.Atoi(f[0])
	row.Channel, _ = strconv.Atoi(f[1])
	row.BSSID = f[2]
	// Encrypted when there is an actual WPA version or a real auth method;
	// travelmate uses "-" for "not applicable" and OPEN/none for open nets.
	wpa := fieldOr(f, 3, "-")
	auth := fieldOr(f, 5, "-")
	row.Encrypted = wpa != "-" && wpa != "" && !strings.EqualFold(auth, "open") && !strings.EqualFold(auth, "none")
	return row, true
}

func fieldOr(f []string, i int, def string) string {
	if i < len(f) && strings.TrimSpace(f[i]) != "" {
		return f[i]
	}
	return def
}

// ScanRepeater asks travelmate to scan and returns the ranked list. The scan
// takes seconds (it is a real iw scan per radio), so it gets its own budget.
func ScanRepeater() ([]RepeaterScan, error) {
	if _, err := os.Stat(travelmateInit); err != nil {
		return nil, fmt.Errorf("travelmate is not installed")
	}
	if _, err := deadlineStdout(60*time.Second, travelmateInit, "scan"); err != nil {
		return nil, fmt.Errorf("travelmate scan: %w", err)
	}
	raw, err := os.ReadFile(travelmateScanPath)
	if err != nil {
		return nil, fmt.Errorf("read scan result: %w", err)
	}
	return parseRepeaterScan(raw), nil
}

// RunRepeaterSetup runs travelmate's one-time wizard with its own defaults
// (iface trm_wwan, firewall zone wan, metric 100): the wizard carries the
// validation of the interface name and refuses LAN or non-dhcp sections
// itself, so there is nothing to reimplement here.
func RunRepeaterSetup() (*RepeaterProbe, error) {
	if _, err := os.Stat(travelmateInit); err != nil {
		probe := ProbeRepeater()
		return &probe, fmt.Errorf("travelmate is not installed")
	}
	if _, err := deadlineStdout(60*time.Second, travelmateInit, "setup"); err != nil {
		probe := ProbeRepeater()
		return &probe, fmt.Errorf("travelmate setup: %w", err)
	}
	// The wizard writes network and firewall, not only travelmate.
	InvalidateKey("ucishow|network")
	InvalidateKey("ucishow|firewall")
	probe := ProbeRepeater()
	return &probe, nil
}

// repeaterUplinkDeleteOps removes one saved network and restarts travelmate.
func repeaterUplinkDeleteOps(section string) []executor.Op {
	return []executor.Op{
		{Kind: "uci_delete", Args: []string{"travelmate." + section}},
		{Kind: "uci_commit", Args: []string{"travelmate"}},
		{Kind: "initd", Args: []string{"travelmate", "restart"}},
	}
}

// DeleteRepeaterUplink removes a network the panel created. A hand-made
// section is refused: it is not ours to delete, same rule as the USB WAN.
func DeleteRepeaterUplink(section string) (*RepeaterProbe, error) {
	if !strings.HasPrefix(section, "ng_") {
		return nil, fmt.Errorf("%s was not created by the panel", section)
	}
	probe := ProbeRepeater()
	if !probe.Installed {
		return &probe, fmt.Errorf("travelmate is not installed")
	}
	if err := executor.Apply(repeaterUplinkDeleteOps(section), nil); err != nil {
		return &probe, err
	}
	after := ProbeRepeater()
	return &after, nil
}

// repeaterUplinkEnabledOps flips one section on or off without deleting it.
func repeaterUplinkEnabledOps(section string, enabled bool) []executor.Op {
	val := "0"
	if enabled {
		val = "1"
	}
	return []executor.Op{
		{Kind: "uci_set", Args: []string{"travelmate." + section + ".enabled", val}},
		{Kind: "uci_commit", Args: []string{"travelmate"}},
		{Kind: "initd", Args: []string{"travelmate", "restart"}},
	}
}

// SetRepeaterUplinkEnabled keeps a network saved but out of rotation, so a
// hotel can stay in the list for the next trip.
func SetRepeaterUplinkEnabled(section string, enabled bool) (*RepeaterProbe, error) {
	if section == "" {
		return nil, fmt.Errorf("section is required")
	}
	probe := ProbeRepeater()
	if !probe.Installed {
		return &probe, fmt.Errorf("travelmate is not installed")
	}
	found := false
	for _, u := range probe.Uplinks {
		if u.Section == section {
			found = true
			break
		}
	}
	if !found {
		return &probe, fmt.Errorf("there is no uplink section named %s", section)
	}
	if err := executor.Apply(repeaterUplinkEnabledOps(section, enabled), nil); err != nil {
		return &probe, err
	}
	after := ProbeRepeater()
	return &after, nil
}
