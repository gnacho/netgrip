package modules

import (
	"cmp"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"net"
	"os"
	"regexp"
	"slices"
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
// A saved network is two sections (#1503), verified against travelmate 2.4.9
// and 3.2.0: a client (`sta`) wifi-iface in the wireless config, which is what
// connects and holds the key, and an `uplink` section in the travelmate config
// with its settings. travelmate pairs them by device, ssid and bssid, switches
// the client section on and off itself, and ignores an uplink without one.
var travelmateInit = "/etc/init.d/travelmate"

type RepeaterUplink struct {
	Section string `json:"section"`
	SSID    string `json:"ssid"`
	Radio   string `json:"radio,omitempty"`
	Enabled bool   `json:"enabled"`
	// HasKey says a key is set without ever sending it back to the browser.
	HasKey bool `json:"has_key"`
	// Linked is false when no client section goes with it, so travelmate can
	// never connect it. Versions up to 0.92.3 saved networks that way.
	Linked bool `json:"linked"`
	// station is that client section in the wireless config.
	station string
	// Failed means travelmate switched it off after several failed attempts,
	// which looks the same as the owner doing it.
	Failed bool `json:"failed"`
	// RandomMAC means it connects with an address of its own.
	RandomMAC bool `json:"random_mac"`
	mac       string
	// up means the radio is using that section: it is switched on, or
	// travelmate reports being connected through it.
	up bool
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
	// Radios are the names a network can be saved on.
	Radios []string `json:"radios"`
	// State is what travelmate reports: connected, login (the network asks for
	// one), no_internet, connecting, waiting or error. Empty while it is off.
	State string `json:"state,omitempty"`
	// Active is the section of the connected network, and LoginHost the server
	// of its login page.
	Active    string `json:"active,omitempty"`
	LoginHost string `json:"login_host,omitempty"`
}

// repeaterOffOption is written next to travelmate's own "enabled" when the
// owner switches a network off. Without it, travelmate gave up on it.
const repeaterOffOption = "netgrip_off"

// repeaterUplinks reads the uplink sections from `uci show travelmate`, each
// one paired with its client section from `uci show wireless`.
func repeaterUplinks(show, wireless string) []RepeaterUplink {
	stations := parseUCIShow(wireless, "wireless")
	for name, s := range stations {
		if s.Type != "wifi-iface" || s.Option("mode") != "sta" {
			delete(stations, name)
		}
	}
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
			mac:     s.Option("macaddr"),
		}
		uplink.Failed = !uplink.Enabled && s.Option(repeaterOffOption) != "1"
		uplink.RandomMAC = uplink.mac != ""
		for name, sta := range stations {
			if sta.Option("ssid") == uplink.SSID && sta.Option("device") == uplink.Radio &&
				strings.EqualFold(sta.Option("bssid"), s.Option("bssid")) {
				uplink.Linked, uplink.station = true, name
				uplink.HasKey = sta.Option("key") != ""
				uplink.up = sta.Option("disabled") != "1"
			}
		}
		out = append(out, uplink)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].SSID < out[j].SSID })
	return out
}

// ProbeRepeater reads the travelmate state.
func ProbeRepeater() RepeaterProbe {
	probe := RepeaterProbe{Uplinks: []RepeaterUplink{}, Radios: []string{}}
	if _, err := os.Stat(travelmateInit); err != nil {
		return probe
	}
	probe.Installed = true
	probe.Enabled = uciGet("travelmate.global.trm_enabled") == "1" && executor.ServiceEnabled("travelmate")
	probe.Running = executor.ServiceRunning("travelmate")
	probe.Captive = uciGet("travelmate.global.trm_captive") != "0"
	probe.Proactive = uciGet("travelmate.global.trm_proactive") == "1"
	probe.Radio = uciGet("travelmate.global.trm_radio")
	probe.Iface = uciGet("travelmate.global.trm_iface")
	probe.SetupDone = probe.Iface != ""
	wireless, _ := uciExec("show", "wireless")
	for name, s := range parseUCIShow(string(wireless), "wireless") {
		if s.Type == "wifi-device" {
			probe.Radios = append(probe.Radios, name)
		}
	}
	sort.Strings(probe.Radios)
	if out, err := uciExec("show", "travelmate"); err == nil {
		probe.Uplinks = repeaterUplinks(string(out), string(wireless))
	}
	if probe.Enabled && probe.Running {
		raw, _ := os.ReadFile(travelmateStatusPath)
		probe.setState(raw)
	}
	return probe
}

// travelmateStatusPath is a var so tests can point it at a temp file.
var travelmateStatusPath = "/var/run/travelmate/travelmate.runtime.json"

var reLoginHost = regexp.MustCompile(`^connected, net cp '([^']*)'`)

// setState reads travelmate's status file. The interesting fields are
// travelmate_status ("connected, net ok/72", "connected, net cp 'host'/72",
// "connected, net nok/72", "processing", "not connected", "program error") and
// station_id (radio/ssid/bssid, "-" for an empty bssid).
func (p *RepeaterProbe) setState(raw []byte) {
	var file struct {
		Data struct {
			Status  string `json:"travelmate_status"`
			Station string `json:"station_id"`
		} `json:"data"`
	}
	// The file is empty while the service starts.
	p.State = "connecting"
	if json.Unmarshal(raw, &file) != nil {
		return
	}
	status := file.Data.Status
	switch {
	case strings.HasPrefix(status, "connected, net ok"):
		p.State = "connected"
	case strings.HasPrefix(status, "connected, net cp"):
		p.State = "login"
		if m := reLoginHost.FindStringSubmatch(status); m != nil {
			p.LoginHost = m[1]
		}
	case strings.HasPrefix(status, "connected"):
		p.State = "no_internet"
	case status == "not connected":
		p.State = "waiting"
	case status == "program error":
		p.State = "error"
	}
	if !strings.HasPrefix(status, "connected") {
		return
	}
	for i := range p.Uplinks {
		u := &p.Uplinks[i]
		if u.Linked && strings.HasPrefix(file.Data.Station, u.Radio+"/"+u.SSID+"/") {
			p.Active = u.Section
			u.up = true
		}
	}
}

var reUplinkSection = regexp.MustCompile(`[^a-z0-9]+`)

// uplinkSectionName derives a section name from the SSID. Names that lose
// characters on the way get a checksum, so two networks written in another
// alphabet do not end up in the same section.
func uplinkSectionName(ssid string) string {
	name := strings.Trim(reUplinkSection.ReplaceAllString(strings.ToLower(ssid), "_"), "_")
	if name != strings.ToLower(ssid) {
		name = strings.TrimPrefix(fmt.Sprintf("%s_%08x", name, crc32.ChecksumIEEE([]byte(ssid))), "_")
	}
	return "ng_" + name
}

// RepeaterNetwork is what the panel sends to save a network.
type RepeaterNetwork struct {
	SSID  string `json:"ssid"`
	Key   string `json:"key"`
	Radio string `json:"radio"`
	// Encryption is the value of the scan. Empty means a name typed by hand:
	// WPA2 or WPA3 with a key, open without one.
	Encryption string `json:"encryption"`
	Enabled    bool   `json:"enabled"`
	// RandomMAC hides the address of the router from the network.
	RandomMAC bool `json:"random_mac"`
}

// repeaterMAC makes up a unicast, locally administered address. It is kept
// with the network, since a login page remembers who already passed.
func repeaterMAC() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	b[0] = b[0]&^1 | 2
	return strings.ToUpper(net.HardwareAddr(b).String())
}

// check completes the optional fields and rejects what could not connect.
func (n *RepeaterNetwork) check(radios []string) error {
	if strings.TrimSpace(n.SSID) == "" {
		return fmt.Errorf("ssid is required")
	}
	if n.Radio == "" && len(radios) > 0 {
		n.Radio = radios[0]
	}
	if !slices.Contains(radios, n.Radio) {
		return fmt.Errorf("there is no radio named %q", n.Radio)
	}
	if n.Encryption == "" {
		n.Encryption = "none"
		if n.Key != "" {
			n.Encryption = "sae-mixed"
		}
	}
	switch n.Encryption {
	case "none", "owe":
		n.Key = ""
	case "psk", "psk2", "psk-mixed", "sae", "sae-mixed":
		// The key of somebody else's network, so a raw PSK copied out of
		// their config is as likely as a passphrase (#1732). The length was
		// the only rule, and 64 characters that are not hex are the one
		// length hostapd cannot read either way.
		if !validWPAKey(n.Key) {
			return errWPAKey
		}
	default:
		return fmt.Errorf("this network uses a type of security that is not supported: %s", n.Encryption)
	}
	return nil
}

// repeaterUplinkOps writes both sections of a network. The client section is
// written switched off: travelmate brings it up when its turn comes, so saving
// a network does not touch the radio. Rewriting both from scratch leaves no
// option of the previous network behind.
func repeaterUplinkOps(probe RepeaterProbe, n RepeaterNetwork) []executor.Op {
	sec := uplinkSectionName(n.SSID)
	ops := []executor.Op{}
	// Replacing the network in use takes the radio off it, or it would stay
	// connected with the previous password.
	reload := []executor.Op{}
	mac := ""
	for _, u := range probe.Uplinks {
		// Also the ones an older version saved under another section name.
		if u.SSID == n.SSID && strings.HasPrefix(u.Section, "ng_") {
			ops = append(ops, repeaterRemoveOps(u)...)
			mac = cmp.Or(mac, u.mac)
			if u.up {
				reload = append(reload, executor.Op{Kind: "wifi_reload", Args: []string{u.Radio}})
			}
		}
	}
	set := func(key, val string) {
		ops = append(ops, executor.Op{Kind: "uci_set", Args: []string{key, val}})
	}
	set("wireless."+sec, "wifi-iface")
	set("wireless."+sec+".device", n.Radio)
	set("wireless."+sec+".mode", "sta")
	set("wireless."+sec+".network", probe.Iface)
	set("wireless."+sec+".ssid", n.SSID)
	set("wireless."+sec+".encryption", n.Encryption)
	if n.Key != "" {
		set("wireless."+sec+".key", n.Key)
	}
	set("wireless."+sec+".disabled", "1")
	set("travelmate."+sec, "uplink")
	set("travelmate."+sec+".device", n.Radio)
	set("travelmate."+sec+".ssid", n.SSID)
	if n.RandomMAC {
		set("travelmate."+sec+".macaddr", cmp.Or(mac, repeaterMAC()))
	}
	if n.Enabled {
		set("travelmate."+sec+".enabled", "1")
		set("travelmate.global.trm_enabled", "1")
	} else {
		set("travelmate."+sec+".enabled", "0")
		set("travelmate."+sec+"."+repeaterOffOption, "1")
	}
	return append(append(ops, repeaterApplyOps()...), reload...)
}

// repeaterRemoveOps deletes both sections of a network.
func repeaterRemoveOps(u RepeaterUplink) []executor.Op {
	ops := []executor.Op{{Kind: "uci_delete", Args: []string{"travelmate." + u.Section}}}
	if u.station != "" {
		ops = append(ops, executor.Op{Kind: "uci_delete", Args: []string{"wireless." + u.station}})
	}
	return ops
}

func repeaterApplyOps() []executor.Op {
	return []executor.Op{
		{Kind: "uci_commit", Args: []string{"wireless"}},
		{Kind: "uci_commit", Args: []string{"travelmate"}},
		{Kind: "initd", Args: []string{"travelmate", "enable"}},
		{Kind: "initd", Args: []string{"travelmate", "restart"}},
	}
}

// applyRepeater runs the ops with the wireless config saved, since it also
// holds the router's own networks. It reports whether a change that failed was
// undone.
func applyRepeater(ops []executor.Op) (rolledBack bool, err error) {
	var undo undoLog
	defer undo.report(&rolledBack, &err)
	configs := []string{"wireless", "travelmate"}
	saved := map[string]string{}
	for _, c := range configs {
		snap, err := executor.Snapshot(c)
		if err != nil {
			return false, err
		}
		saved[c] = snap
	}
	defer InvalidateKey("wireless")
	defer InvalidateKey("ucishow|wireless")
	was := noteService("travelmate", nil)
	if err := executor.Apply(ops, nil); err != nil {
		for _, c := range configs {
			undo.restore(c, saved[c])
		}
		for _, op := range ops {
			if op.Kind == "wifi_reload" {
				undo.reload(op) // the radio the change took off its network
			}
		}
		undo.service(was)
		return true, err
	}
	return false, nil
}

// SetRepeaterUplink saves a network and lets travelmate connect to it. The
// one-time setup of the uplink interface runs first when it is missing.
func SetRepeaterUplink(n RepeaterNetwork) (*RepeaterProbe, bool, error) {
	probe := ProbeRepeater()
	if !probe.Installed {
		return &probe, false, fmt.Errorf("travelmate is not installed")
	}
	if err := n.check(probe.Radios); err != nil {
		return &probe, false, err
	}
	if !probe.SetupDone {
		after, err := RunRepeaterSetup()
		if err != nil {
			return after, false, err
		}
		probe = *after
	}
	if rolledBack, err := applyRepeater(repeaterUplinkOps(probe, n)); err != nil {
		return &probe, rolledBack, err
	}
	after := ProbeRepeater()
	return &after, false, nil
}

// repeaterDropOps takes the router off a network. travelmate leaves the
// client up when its network or the whole service is switched off, so the
// radio has to be told.
func repeaterDropOps(u RepeaterUplink) []executor.Op {
	return []executor.Op{
		{Kind: "uci_set", Args: []string{"wireless." + u.station + ".disabled", "1"}},
		{Kind: "uci_commit", Args: []string{"wireless"}},
		{Kind: "wifi_reload", Args: []string{u.Radio}},
	}
}

// repeaterEnabledOps switches the service. The init script stays enabled at
// boot in both cases: trm_enabled is what travelmate obeys.
func repeaterEnabledOps(probe RepeaterProbe, enable bool) []executor.Op {
	if enable {
		return append([]executor.Op{{Kind: "uci_set", Args: []string{"travelmate.global.trm_enabled", "1"}}}, repeaterApplyOps()...)
	}
	ops := []executor.Op{
		{Kind: "uci_set", Args: []string{"travelmate.global.trm_enabled", "0"}},
		{Kind: "uci_commit", Args: []string{"travelmate"}},
		{Kind: "initd", Args: []string{"travelmate", "stop"}},
	}
	for _, u := range probe.Uplinks {
		if u.up {
			ops = append(ops, repeaterDropOps(u)...)
		}
	}
	return ops
}

// SetRepeaterEnabled turns the service on or off.
func SetRepeaterEnabled(enable bool) (*RepeaterProbe, bool, error) {
	probe := ProbeRepeater()
	if !probe.Installed {
		return &probe, false, fmt.Errorf("travelmate is not installed")
	}
	if rolledBack, err := applyRepeater(repeaterEnabledOps(probe, enable)); err != nil {
		return &probe, rolledBack, err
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
	// Radio is the one that heard it, and Encryption the matching UCI value:
	// both go back as they are when the network is saved.
	Radio      string `json:"radio,omitempty"`
	Encryption string `json:"encryption,omitempty"`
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
	row.Encryption = scanEncryption(wpa, auth)
	return row, true
}

// scanEncryption turns the scan columns (WPA1+WPA2, PSK+SAE) into the UCI
// encryption of a client. Company logins (802.1X) keep their own name, which
// is rejected when saving.
func scanEncryption(wpa, auth string) string {
	auth = strings.ToUpper(auth)
	psk, sae := strings.Contains(auth, "PSK"), strings.Contains(auth, "SAE")
	switch {
	case strings.Contains(auth, "802.1X"):
		return "wpa-eap"
	case strings.Contains(auth, "OWE"):
		return "owe"
	case psk && sae:
		return "sae-mixed"
	case sae:
		return "sae"
	case psk && !strings.Contains(wpa, "WPA2"):
		return "psk"
	case psk && strings.Contains(wpa, "WPA1"):
		return "psk-mixed"
	case psk:
		return "psk2"
	}
	return "none"
}

func fieldOr(f []string, i int, def string) string {
	if i < len(f) && strings.TrimSpace(f[i]) != "" {
		return f[i]
	}
	return def
}

// ScanRepeater asks travelmate to scan with every radio, since each one only
// hears its own band, and returns the networks from best to worst. A scan
// takes seconds, so each radio gets its own budget. A radio that is off lists
// nothing.
func ScanRepeater() ([]RepeaterScan, error) {
	probe := ProbeRepeater()
	if !probe.Installed {
		return nil, fmt.Errorf("travelmate is not installed")
	}
	out := []RepeaterScan{}
	var failed error
	done := false
	for _, radio := range probe.Radios {
		if _, err := deadlineStdout(30*time.Second, travelmateInit, "scan", radio); err != nil {
			failed = fmt.Errorf("travelmate scan %s: %w", radio, err)
			continue
		}
		raw, err := os.ReadFile(travelmateScanPath)
		if err != nil {
			failed = fmt.Errorf("read scan result: %w", err)
			continue
		}
		done = true
		for _, row := range parseRepeaterScan(raw) {
			row.Radio = radio
			out = append(out, row)
		}
	}
	if !done && failed != nil {
		return nil, failed
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Quality > out[j].Quality })
	return out, nil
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
	for _, u := range probe.Uplinks {
		if u.Section != section {
			continue
		}
		ops := append(repeaterRemoveOps(u), repeaterApplyOps()...)
		if u.up {
			// travelmate forgets a deleted network but leaves the radio on it.
			ops = append(ops, executor.Op{Kind: "wifi_reload", Args: []string{u.Radio}})
		}
		if _, err := applyRepeater(ops); err != nil {
			return &probe, err
		}
		after := ProbeRepeater()
		return &after, nil
	}
	return &probe, fmt.Errorf("there is no uplink section named %s", section)
}

// repeaterUplinkEnabledOps flips one section on or off without deleting it.
func repeaterUplinkEnabledOps(u RepeaterUplink, enabled bool) []executor.Op {
	val, off := "0", "1"
	if enabled {
		val, off = "1", "0"
	}
	ops := []executor.Op{
		{Kind: "uci_set", Args: []string{"travelmate." + u.Section + ".enabled", val}},
		{Kind: "uci_set", Args: []string{"travelmate." + u.Section + "." + repeaterOffOption, off}},
	}
	if !enabled && u.up {
		ops = append(ops, repeaterDropOps(u)...)
	}
	return append(ops, repeaterApplyOps()...)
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
	for _, u := range probe.Uplinks {
		if u.Section != section {
			continue
		}
		if _, err := applyRepeater(repeaterUplinkEnabledOps(u, enabled)); err != nil {
			return &probe, err
		}
		after := ProbeRepeater()
		return &after, nil
	}
	return &probe, fmt.Errorf("there is no uplink section named %s", section)
}
