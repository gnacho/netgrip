package modules

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// UsteerIface is one AP interface as far as client steering is concerned.
type UsteerIface struct {
	Section        string `json:"section"`
	Device         string `json:"device"`
	Network        string `json:"network"`
	SSID           string `json:"ssid"`
	Encryption     string `json:"encryption"`
	K              bool   `json:"k"`
	V              bool   `json:"v"`
	R              bool   `json:"r"`
	MobilityDomain string `json:"mobility_domain"`
	RandomBSSID    bool   `json:"random_bssid"`
}

// UsteerProfile is what one node tells the fleet about its steering setup.
// It is read-only: nothing here writes UCI.
type UsteerProfile struct {
	Installed bool `json:"installed"`
	Running   bool `json:"running"`
	// Role is the device role (router, ap, switch) so a switch is not held
	// to Wi-Fi steering checks it cannot satisfy.
	Role                  string        `json:"role,omitempty"`
	Network               []string      `json:"network"`
	Aggressiveness        int           `json:"aggressiveness"`
	BandSteeringThreshold int           `json:"band_steering_threshold"`
	BandSteeringInterval  int           `json:"band_steering_interval"`
	BandSteeringMinSNR    int           `json:"band_steering_min_snr"`
	SignalDiffThreshold   int           `json:"signal_diff_threshold"`
	RoamScanSNR           int           `json:"roam_scan_snr"`
	SSIDList              []string      `json:"ssid_list"`
	MACList               []string      `json:"aggressiveness_mac_list"`
	RemoteHosts           []string      `json:"remote_hosts"`
	Ifaces                []UsteerIface `json:"ifaces"`
}

// UsteerFleetNode is one node of the fleet as seen by the preflight.
type UsteerFleetNode struct {
	ID               string         `json:"id"`
	Name             string         `json:"name"`
	Address          string         `json:"address"`
	Local            bool           `json:"local"`
	Reachable        bool           `json:"reachable"`
	Error            string         `json:"error,omitempty"`
	Problem          string         `json:"problem,omitempty"`
	SuggestedAddress string         `json:"suggested_address,omitempty"`
	Profile          *UsteerProfile `json:"profile,omitempty"`
	// Drift names the settings this node differs from the local one in, so
	// the card and the alert bell tell the same story without one of them
	// recomputing the comparison in another language.
	Drift []string `json:"drift,omitempty"`
}

// UsteerFleetIssue is one finding of the preflight. Severity "error" means
// steering will not work as intended between nodes.
type UsteerFleetIssue struct {
	Code     string `json:"code"`
	Severity string `json:"severity"`
	NodeID   string `json:"node_id,omitempty"`
	Detail   string `json:"detail"`
}

// UsteerFleetReport is the whole preflight, ready for the panel.
type UsteerFleetReport struct {
	OK     bool               `json:"ok"`
	Nodes  []UsteerFleetNode  `json:"nodes"`
	Issues []UsteerFleetIssue `json:"issues"`
}

// ProbeUsteerProfile reads the steering setup of this router. It forks uci
// and ubus a handful of times, so it is not cached: the preflight wants the
// state as it is now, not the one from two seconds ago.
func ProbeUsteerProfile() UsteerProfile {
	installed := false
	if _, err := os.Stat("/etc/init.d/usteer"); err == nil {
		installed = true
	}

	running := false
	remoteHosts := []string{}
	if out, err := deadlineOutput("ubus", "call", "usteer", "local_info"); err == nil && len(out) > 0 {
		running = true
		if rh, err := deadlineOutput("ubus", "call", "usteer", "remote_hosts"); err == nil {
			var hosts map[string]json.RawMessage
			if json.Unmarshal(rh, &hosts) == nil {
				for ip := range hosts {
					remoteHosts = append(remoteHosts, ip)
				}
				sort.Strings(remoteHosts)
			}
		}
	}

	usteerShow, _ := deadlineOutput("uci", "show", "usteer")
	wirelessShow, _ := deadlineOutput("uci", "show", "wireless")

	profile := parseUsteerProfile(string(usteerShow), string(wirelessShow), installed, running, remoteHosts)
	profile.Role = ProbeMode().Role
	return profile
}

// parseUsteerProfile turns `uci show usteer` and `uci show wireless` output
// into a profile. Kept pure so tests do not need a router.
func parseUsteerProfile(usteerShow, wirelessShow string, installed, running bool, remoteHosts []string) UsteerProfile {
	p := UsteerProfile{
		Installed:   installed,
		Running:     running,
		Network:     []string{},
		SSIDList:    []string{},
		MACList:     []string{},
		RemoteHosts: remoteHosts,
		Ifaces:      []UsteerIface{},
	}
	if p.RemoteHosts == nil {
		p.RemoteHosts = []string{}
	}

	for _, sec := range parseUCIShow(usteerShow, "usteer") {
		if sec.Type != "usteer" {
			continue
		}
		p.Network = append(p.Network, sec.Options["network"]...)
		p.Aggressiveness = uciInt(sec, "aggressiveness")
		p.BandSteeringThreshold = uciInt(sec, "band_steering_threshold")
		p.BandSteeringInterval = uciInt(sec, "band_steering_interval")
		p.BandSteeringMinSNR = uciInt(sec, "band_steering_min_snr")
		p.SignalDiffThreshold = uciInt(sec, "signal_diff_threshold")
		p.RoamScanSNR = uciInt(sec, "roam_scan_snr")
		p.SSIDList = append(p.SSIDList, sec.Options["ssid_list"]...)
		p.MACList = append(p.MACList, sec.Options["aggressiveness_mac_list"]...)
		break
	}

	p.Ifaces = parseSteeringIfaces(wirelessShow)
	return p
}

// parseSteeringIfaces keeps only AP interfaces that are enabled, because a
// disabled interface cannot steer anyone.
func parseSteeringIfaces(wirelessShow string) []UsteerIface {
	sections := parseUCIShow(wirelessShow, "wireless")
	devices := map[string]uciSection{}
	names := make([]string, 0, len(sections))
	for name, sec := range sections {
		names = append(names, name)
		if sec.Type == "wifi-device" {
			devices[name] = sec
		}
	}
	sort.Strings(names)

	out := []UsteerIface{}
	for _, name := range names {
		sec := sections[name]
		if sec.Type != "wifi-iface" {
			continue
		}
		if mode := sec.Option("mode"); mode != "" && mode != "ap" {
			continue
		}
		if uciTruthy(sec.Option("disabled")) {
			continue
		}
		dev := sec.Option("device")
		out = append(out, UsteerIface{
			Section:        name,
			Device:         dev,
			Network:        sec.Option("network"),
			SSID:           sec.Option("ssid"),
			Encryption:     sec.Option("encryption"),
			K:              uciTruthy(sec.Option("ieee80211k")),
			V:              uciTruthy(sec.Option("ieee80211v")),
			R:              uciTruthy(sec.Option("ieee80211r")),
			MobilityDomain: sec.Option("mobility_domain"),
			RandomBSSID:    uciTruthy(devices[dev].Option("random_bssid")),
		})
	}
	return out
}

// uciInt reads a numeric option, defaulting to 0 when unset or invalid.
func uciInt(sec uciSection, name string) int {
	if n, err := strconv.Atoi(sec.Option(name)); err == nil {
		return n
	}
	return 0
}

// uciTruthy follows the shapes UCI accepts for a boolean.
func uciTruthy(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on", "enabled":
		return true
	}
	return false
}

// UsteerFleetPreflight reads this node, logs into every fleet node and
// compares their steering setup. It never writes anything.
func UsteerFleetPreflight() (UsteerFleetReport, error) {
	cfg, err := LoadFleetConfig()
	if err != nil {
		return UsteerFleetReport{}, err
	}

	local := UsteerFleetNode{
		ID:        "local",
		Name:      fleetDiscoveryHostname(),
		Address:   localSteeringAddress(),
		Local:     true,
		Reachable: true,
	}
	profile := ProbeUsteerProfile()
	local.Profile = &profile

	nodes := make([]UsteerFleetNode, 0, len(cfg.Nodes)+1)
	nodes = append(nodes, local)

	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, node := range cfg.Nodes {
		wg.Add(1)
		go func(n FleetNode) {
			defer wg.Done()
			res := fetchUsteerPeer(n)
			mu.Lock()
			nodes = append(nodes, res)
			mu.Unlock()
		}(node)
	}
	wg.Wait()

	// Stable order for the panel: local first, then by name.
	sort.SliceStable(nodes, func(i, j int) bool {
		if nodes[i].Local != nodes[j].Local {
			return nodes[i].Local
		}
		return strings.ToLower(nodeLabel(nodes[i])) < strings.ToLower(nodeLabel(nodes[j]))
	})

	for i := range nodes {
		if nodes[i].Local || nodes[i].Profile == nil || local.Profile == nil || isSwitchNode(nodes[i]) {
			continue
		}
		nodes[i].Drift = usteerDrift(local.Profile, nodes[i].Profile)
	}

	report := UsteerFleetReport{Nodes: nodes}
	report.Issues = evaluateUsteerFleet(nodes, local.Address)
	report.OK = true
	for _, is := range report.Issues {
		if is.Severity == "error" {
			report.OK = false
			break
		}
	}

	// A live check is also the freshest thing the cache can hold: the panel
	// opening the tab warms the alert bell instead of the two disagreeing.
	fleetPreflightCache.store(report)

	return report, nil
}

// fetchUsteerPeer reads /api/usteer/profile from a peer panel. A 404 means
// the peer runs a panel that predates the endpoint, which is a finding in
// itself: the fleet cannot be checked until that node is updated.
func fetchUsteerPeer(node FleetNode) UsteerFleetNode {
	status := UsteerFleetNode{
		ID:      node.ID,
		Name:    node.Name,
		Address: node.Address,
	}
	client, base, err := fleetPeerClient(node, 6*time.Second)
	if err != nil {
		status.Problem, status.SuggestedAddress = fleetErrorDetails(err)
		status.Error = err.Error()
		return status
	}
	resp, err := client.Get(base + "/api/usteer/profile")
	if err != nil {
		status.Problem = fleetProblemUnreachable
		status.Error = fmt.Sprintf("profile: %v", err)
		return status
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case 200:
	case 404:
		status.Problem = fleetProblemOldPanel
		status.Error = "panel does not expose /api/usteer/profile (update this node first)"
		return status
	default:
		status.Problem = fleetProblemHTTP
		status.Error = fmt.Sprintf("profile answered HTTP %d", resp.StatusCode)
		return status
	}
	var profile UsteerProfile
	if err := json.NewDecoder(io.LimitReader(resp.Body, fleetReplyMaxBytes)).Decode(&profile); err != nil {
		status.Problem = fleetProblemHTTP
		status.Error = "profile decode"
		return status
	}
	if profile.Role == "" {
		profile.Role = fetchFleetPeerRole(client, base)
	}
	status.Reachable = true
	status.Profile = &profile
	return status
}

// fetchFleetPeerRole asks the peer what kind of device it is. The steering
// profile carries its own role only from this version on, so older peers
// (which already expose /api/mode) are classified here instead of being held
// to usteer checks they cannot pass.
func fetchFleetPeerRole(client *http.Client, base string) string {
	resp, err := client.Get(base + "/api/mode")
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ""
	}
	var mode struct {
		Role          string `json:"role"`
		HardwareClass string `json:"hardware_class"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, fleetReplyMaxBytes)).Decode(&mode); err != nil {
		return ""
	}
	if mode.Role != "" {
		return mode.Role
	}
	if mode.HardwareClass == "switch" {
		return "switch"
	}
	return ""
}

// usteerDrift returns the settings in which node differs from ref, as stable
// keys the panel translates. It is the same list the Fleet page used to
// compute in TypeScript, moved here so there is one answer.
func usteerDrift(ref, node *UsteerProfile) []string {
	if ref == nil || node == nil {
		return nil
	}
	drift := []string{}
	if ref.Aggressiveness != node.Aggressiveness {
		drift = append(drift, "aggressiveness")
	}
	if ref.BandSteeringMinSNR != node.BandSteeringMinSNR {
		drift = append(drift, "band_steering_min_snr")
	}
	if ref.RoamScanSNR != node.RoamScanSNR {
		drift = append(drift, "roam_scan_snr")
	}
	if ref.SignalDiffThreshold != node.SignalDiffThreshold {
		drift = append(drift, "signal_diff_threshold")
	}
	if !sameStrings(ref.SSIDList, node.SSIDList) {
		drift = append(drift, "ssid_list")
	}
	return drift
}

// sameStrings compares two lists ignoring order: the SSID list is a set, and
// a node that lists the same names in another order is not drifting.
func sameStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	seen := make(map[string]int, len(a))
	for _, v := range a {
		seen[v]++
	}
	for _, v := range b {
		if seen[v] == 0 {
			return false
		}
		seen[v]--
	}
	return true
}

// The fleet preflight logs into every node, which has the peer validate a
// password against rpcd. That is not something to repeat every few seconds
// for an indicator: the result is cached, and a stale one is refreshed in the
// background without ever blocking the caller.
type usteerPreflightCache struct {
	mu     sync.Mutex
	report *UsteerFleetReport
	at     time.Time
	busy   bool
	// gen makes a refresh that was in flight when the fleet changed write
	// nothing: its answer belongs to a configuration that no longer exists.
	gen int
	ttl time.Duration
	run func() (UsteerFleetReport, error)
}

// get returns the last known preflight, starting a refresh in the background
// when it is older than the TTL. It returns nil when nothing has been measured
// yet, and never waits for the network.
func (c *usteerPreflightCache) get() *UsteerFleetReport {
	c.mu.Lock()
	report := c.report
	stale := report == nil || time.Since(c.at) >= c.ttl
	start := stale && !c.busy
	gen := c.gen
	// run is read inside the lock and closed over by value, so a caller that
	// swaps it afterwards (tests do, to inject a stub) cannot race with the
	// goroutine this starts: it never touches the field again.
	run := c.run
	if start {
		c.busy = true
	}
	c.mu.Unlock()

	if start {
		go func() {
			r, err := run()
			c.mu.Lock()
			if gen == c.gen {
				if err == nil {
					c.report = &r
					c.at = time.Now()
				}
				c.busy = false
			}
			c.mu.Unlock()
		}()
	}
	return report
}

// swapRun replaces the refresh function under the lock and returns the
// previous one, so a test can restore it without racing a goroutine `get`
// may have started with the old value.
func (c *usteerPreflightCache) swapRun(f func() (UsteerFleetReport, error)) (prev func() (UsteerFleetReport, error)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	prev = c.run
	c.run = f
	return prev
}

// store keeps a report that was just measured, so a live check also freshens
// the cache instead of leaving the bell a TTL behind the tab.
func (c *usteerPreflightCache) store(r UsteerFleetReport) {
	c.mu.Lock()
	c.report = &r
	c.at = time.Now()
	c.mu.Unlock()
}

// reset drops what is known. A refresh in flight is invalidated by bumping
// the generation, so it cannot write an answer about the old fleet.
func (c *usteerPreflightCache) reset() {
	c.mu.Lock()
	c.report = nil
	c.at = time.Time{}
	c.gen++
	c.busy = false
	c.mu.Unlock()
}

var fleetPreflightCache = &usteerPreflightCache{ttl: 15 * time.Minute}

// run is wired here, not in the literal: the preflight can save the fleet
// config, which resets this cache, and a literal would be an init cycle.
func init() { fleetPreflightCache.run = UsteerFleetPreflight }

// UsteerFleetPreflightCached returns the cached preflight for the fleet of
// this router.
func UsteerFleetPreflightCached() *UsteerFleetReport { return fleetPreflightCache.get() }

// StartUsteerFleetMonitor keeps the roaming status warm in the background, so
// the alert bell's first load already has an answer instead of waiting for
// someone to open Wi-Fi or press Comprobar. It waits a minute after boot, like
// the fleet reachability monitor, so it is not one more thing forking uci and
// ubus while the router is still settling other services.
//
// A router with no fleet configured, which is most of them, costs only a
// periodic file read here: the preflight is not run at all when there is
// nobody to compare against, so this is not a tax on single-router setups.
var usteerFleetMonitorOnce sync.Once

func StartUsteerFleetMonitor() {
	usteerFleetMonitorOnce.Do(func() {
		go func() {
			time.Sleep(time.Minute)
			usteerFleetMonitorTick()
			ticker := time.NewTicker(fleetPreflightCache.ttl)
			defer ticker.Stop()
			for range ticker.C {
				usteerFleetMonitorTick()
			}
		}()
	})
}

// usteerFleetMonitorTick is the body of one monitor pass, separated out so a
// test can call it directly instead of waiting on a real ticker. It goes
// through the cache's run func rather than calling UsteerFleetPreflight by
// name, so a test can swap it the same way it swaps the lazy refresh path.
func usteerFleetMonitorTick() {
	cfg, err := LoadFleetConfig()
	if err != nil || len(cfg.Nodes) == 0 {
		return
	}
	fleetPreflightCache.mu.Lock()
	run := fleetPreflightCache.run
	fleetPreflightCache.mu.Unlock()
	report, err := run()
	if err != nil {
		log.Printf("usteer fleet monitor: %v", err)
		return
	}
	fleetPreflightCache.store(report)
}

// resetUsteerPreflightCache clears the cache, which is what a changed fleet
// configuration calls.
func resetUsteerPreflightCache() { fleetPreflightCache.reset() }

// localSteeringAddress returns the LAN address peers should see in their
// remote_hosts list. Empty when it cannot be determined, in which case the
// preflight skips that comparison instead of inventing a mismatch.
func localSteeringAddress() string {
	for _, ip := range localAddresses() {
		if v4 := ip.To4(); v4 != nil && !v4.IsLoopback() && !v4.IsLinkLocalUnicast() {
			return v4.String()
		}
	}
	return ""
}

// evaluateUsteerFleet is the whole decision logic, pure and testable.
func evaluateUsteerFleet(nodes []UsteerFleetNode, localAddress string) []UsteerFleetIssue {
	issues := []UsteerFleetIssue{}
	add := func(code, severity, nodeID, detail string) {
		issues = append(issues, UsteerFleetIssue{Code: code, Severity: severity, NodeID: nodeID, Detail: detail})
	}

	hosts := map[string]bool{}
	for _, n := range nodes {
		if n.Local || isSwitchNode(n) {
			continue
		}
		h := fleetNodeHost(n.Address)
		if h == "" {
			continue
		}
		if n.Reachable {
			hosts[h] = true
		}
	}

	for _, n := range nodes {
		if !n.Local && !n.Reachable {
			add("node-unreachable", "error", n.ID, unreachableDetail(n))
			continue
		}
		if n.Profile == nil || isSwitchNode(n) {
			continue
		}
		p := n.Profile
		if !p.Installed {
			add("usteer-missing", "error", n.ID, "usteer is not installed")
			continue
		}
		if !p.Running {
			add("usteer-stopped", "error", n.ID, "usteer is installed but not running")
			continue
		}
		if len(p.Network) == 0 {
			add("usteer-network-missing", "warn", n.ID, "usteer has no network interface configured")
		}

		for _, iface := range p.Ifaces {
			if iface.RandomBSSID {
				add("random-bssid", "warn", n.ID,
					fmt.Sprintf("%s uses a random BSSID, 802.11r cannot work across boots", iface.Section))
			}
		}

		expect := map[string]bool{}
		self := fleetNodeHost(n.Address)
		for h := range hosts {
			if h != self {
				expect[h] = true
			}
		}
		if !n.Local && localAddress != "" {
			expect[localAddress] = true
		}
		seen := map[string]bool{}
		for _, h := range p.RemoteHosts {
			if ip := fleetNodeHost(h); ip != "" {
				seen[ip] = true
			}
		}
		missing := []string{}
		for h := range expect {
			if !seen[h] {
				missing = append(missing, h)
			}
		}
		sort.Strings(missing)
		for _, h := range missing {
			add("not-seen", "error", n.ID,
				fmt.Sprintf("%s does not see %s in remote_hosts, they do not share the same bridged LAN", nodeLabel(n), h))
		}
	}

	issues = append(issues, compareSteeringAcrossNodes(nodes)...)
	return issues
}

func isSwitchNode(n UsteerFleetNode) bool {
	return n.Profile != nil && n.Profile.Role == "switch"
}

// unreachableDetail is the human line shown in the card and the health bell.
// The raw Go error stays on the node's Error field for the technical detail
// disclosure; here the reader gets what happened and what to do next.
func unreachableDetail(n UsteerFleetNode) string {
	label := n.Name
	if label == "" {
		label = nodeLabel(n)
	}
	if n.SuggestedAddress != "" {
		return fmt.Sprintf("%s no longer answers at %s; its panel is at %s (update its address in Fleet)",
			label, n.Address, n.SuggestedAddress)
	}
	switch n.Problem {
	case fleetProblemWrongPassword:
		return fmt.Sprintf("%s rejected the saved root password (check it in Fleet)", label)
	case fleetProblemOldPanel:
		return fmt.Sprintf("%s runs an older NetGrip without the steering check (update that node)", label)
	case fleetProblemNoHTTPS:
		return fmt.Sprintf("%s answers without HTTPS at %s (turn HTTPS on there, or change its address in Fleet)", label, n.Address)
	case fleetProblemTimeout:
		return fmt.Sprintf("%s did not answer in time at %s", label, n.Address)
	}
	if n.Address != "" {
		return fmt.Sprintf("%s does not answer at %s", label, n.Address)
	}
	return fmt.Sprintf("%s does not answer", label)
}

// compareSteeringAcrossNodes checks that every SSID is present everywhere
// and that 802.11k/v/r and the mobility domain match, which is what makes
// roaming work between the nodes.
func compareSteeringAcrossNodes(nodes []UsteerFleetNode) []UsteerFleetIssue {
	issues := []UsteerFleetIssue{}
	add := func(code, severity, nodeID, detail string) {
		issues = append(issues, UsteerFleetIssue{Code: code, Severity: severity, NodeID: nodeID, Detail: detail})
	}

	// ssi -> node -> ifaces
	ssids := map[string]map[string][]UsteerIface{}
	order := []string{}
	for _, n := range nodes {
		if n.Profile == nil || !n.Reachable || isSwitchNode(n) {
			continue
		}
		for _, iface := range n.Profile.Ifaces {
			if iface.SSID == "" {
				continue
			}
			if ssids[iface.SSID] == nil {
				ssids[iface.SSID] = map[string][]UsteerIface{}
				order = append(order, iface.SSID)
			}
			ssids[iface.SSID][n.ID] = append(ssids[iface.SSID][n.ID], iface)
		}
	}
	sort.Strings(order)

	for _, ssid := range order {
		perNode := ssids[ssid]
		missingFrom := []string{}
		domains := map[string][]string{}
		for _, n := range nodes {
			if n.Profile == nil || !n.Reachable || isSwitchNode(n) {
				continue
			}
			ifaces, ok := perNode[n.ID]
			if !ok {
				missingFrom = append(missingFrom, nodeLabel(n))
				continue
			}
			for _, iface := range ifaces {
				switch {
				case !iface.K:
					add("steering-disabled", "error", n.ID,
						fmt.Sprintf("%s: 802.11k is off on %s", ssid, iface.Section))
				case !iface.V:
					add("steering-disabled", "error", n.ID,
						fmt.Sprintf("%s: 802.11v is off on %s", ssid, iface.Section))
				case !iface.R:
					add("steering-disabled", "error", n.ID,
						fmt.Sprintf("%s: 802.11r is off on %s", ssid, iface.Section))
				}
				if iface.R {
					if iface.MobilityDomain == "" {
						add("mobility-domain-missing", "error", n.ID,
							fmt.Sprintf("%s: 802.11r has no mobility domain on %s", ssid, iface.Section))
					} else {
						domains[iface.MobilityDomain] = append(domains[iface.MobilityDomain], nodeLabel(n))
					}
				}
			}
		}
		for _, name := range missingFrom {
			add("ssid-missing", "error", "", fmt.Sprintf("%s does not broadcast %s", name, ssid))
		}
		if len(domains) > 1 {
			parts := []string{}
			for domain, names := range domains {
				sort.Strings(names)
				parts = append(parts, fmt.Sprintf("%s on %s", domain, strings.Join(names, ", ")))
			}
			sort.Strings(parts)
			add("mobility-domain-mismatch", "error", "",
				fmt.Sprintf("%s: mobility domain differs (%s)", ssid, strings.Join(parts, " | ")))
		}
	}
	return issues
}

// nodeLabel is what a person reads in a finding: name, then address, then id.
func nodeLabel(n UsteerFleetNode) string {
	if n.Name != "" {
		return n.Name
	}
	if n.Address != "" {
		return n.Address
	}
	return n.ID
}

// fleetNodeHost normalizes "host:port" and URLs to a bare host.
func fleetNodeHost(address string) string {
	address = strings.TrimSpace(address)
	address = strings.TrimPrefix(address, "https://")
	address = strings.TrimPrefix(address, "http://")
	address = strings.TrimSuffix(address, "/")
	if host, _, err := net.SplitHostPort(address); err == nil {
		return host
	}
	return address
}
