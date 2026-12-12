package modules

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gnacho/netgrip/internal/executor"
)

// UsteerSettings is the subset of usteer options the panel may change. Nil
// fields are left untouched, so two nodes with different values can receive
// only the option that actually differs.
type UsteerSettings struct {
	Aggressiveness        *int      `json:"aggressiveness,omitempty"`
	BandSteeringThreshold *int      `json:"band_steering_threshold,omitempty"`
	BandSteeringInterval  *int      `json:"band_steering_interval,omitempty"`
	BandSteeringMinSNR    *int      `json:"band_steering_min_snr,omitempty"`
	SignalDiffThreshold   *int      `json:"signal_diff_threshold,omitempty"`
	RoamScanSNR           *int      `json:"roam_scan_snr,omitempty"`
	SSIDList              *[]string `json:"ssid_list,omitempty"`
	MACList               *[]string `json:"aggressiveness_mac_list,omitempty"`
}

var reUsteerMACEntry = regexp.MustCompile(`^[0-9a-f]{2}(:[0-9a-f]{2}){5}(,[0-4])?$`)

func (s UsteerSettings) validate() error {
	type bound struct {
		name     string
		value    *int
		min, max int
	}
	for _, b := range []bound{
		{"aggressiveness", s.Aggressiveness, 0, 4},
		{"band_steering_threshold", s.BandSteeringThreshold, 0, 50},
		{"band_steering_interval", s.BandSteeringInterval, 0, 3_600_000},
		{"band_steering_min_snr", s.BandSteeringMinSNR, -100, 0},
		{"signal_diff_threshold", s.SignalDiffThreshold, 0, 50},
		{"roam_scan_snr", s.RoamScanSNR, -100, 0},
	} {
		if b.value == nil {
			continue
		}
		if *b.value < b.min || *b.value > b.max {
			return fmt.Errorf("%s must be between %d and %d", b.name, b.min, b.max)
		}
	}
	if s.SSIDList != nil {
		for _, ssid := range *s.SSIDList {
			if strings.TrimSpace(ssid) == "" || len(ssid) > 32 || strings.ContainsAny(ssid, "'\"") {
				return fmt.Errorf("invalid ssid %q", ssid)
			}
		}
	}
	if s.MACList != nil {
		for _, entry := range *s.MACList {
			if !reUsteerMACEntry.MatchString(strings.ToLower(strings.TrimSpace(entry))) {
				return fmt.Errorf("invalid aggressiveness_mac_list entry %q (want mac or mac,0..4)", entry)
			}
		}
	}
	return nil
}

// usteerConfigOps builds the UCI writes for the settings that are set.
func usteerConfigOps(s UsteerSettings) []executor.Op {
	ops := []executor.Op{}
	set := func(option string, value string) {
		ops = append(ops, executor.Op{Kind: "uci_set", Args: []string{"usteer.@usteer[0]." + option, value}})
	}
	if s.Aggressiveness != nil {
		set("aggressiveness", strconv.Itoa(*s.Aggressiveness))
	}
	if s.BandSteeringThreshold != nil {
		set("band_steering_threshold", strconv.Itoa(*s.BandSteeringThreshold))
	}
	if s.BandSteeringInterval != nil {
		set("band_steering_interval", strconv.Itoa(*s.BandSteeringInterval))
	}
	if s.BandSteeringMinSNR != nil {
		set("band_steering_min_snr", strconv.Itoa(*s.BandSteeringMinSNR))
	}
	if s.SignalDiffThreshold != nil {
		set("signal_diff_threshold", strconv.Itoa(*s.SignalDiffThreshold))
	}
	if s.RoamScanSNR != nil {
		set("roam_scan_snr", strconv.Itoa(*s.RoamScanSNR))
	}
	if s.SSIDList != nil {
		ops = append(ops, executor.Op{Kind: "uci_delete", Args: []string{"usteer.@usteer[0].ssid_list"}})
		for _, ssid := range *s.SSIDList {
			ops = append(ops, executor.Op{Kind: "uci_add_list", Args: []string{"usteer.@usteer[0].ssid_list", ssid}})
		}
	}
	if s.MACList != nil {
		ops = append(ops, executor.Op{Kind: "uci_delete", Args: []string{"usteer.@usteer[0].aggressiveness_mac_list"}})
		for _, entry := range *s.MACList {
			ops = append(ops, executor.Op{Kind: "uci_add_list",
				Args: []string{"usteer.@usteer[0].aggressiveness_mac_list", strings.ToLower(strings.TrimSpace(entry))}})
		}
	}
	ops = append(ops, executor.Op{Kind: "uci_commit", Args: []string{"usteer"}})
	return ops
}

// usteerHealthy reports whether usteer answers on ubus. It forks ubus, so it
// is only used around a restart.
func usteerHealthy() bool {
	out, err := deadlineOutput("ubus", "call", "usteer", "local_info")
	return err == nil && len(strings.TrimSpace(string(out))) > 0
}

// SetUsteerConfig writes the settings with a snapshot of the whole package.
// If the daemon does not come back the snapshot is restored, so a bad value
// cannot leave a node without steering.
func SetUsteerConfig(s UsteerSettings) (UsteerProfile, bool, error) {
	if err := s.validate(); err != nil {
		return ProbeUsteerProfile(), false, err
	}
	if !usteerInstalledHere() {
		return ProbeUsteerProfile(), false, fmt.Errorf("usteer is not installed on this node")
	}
	ops := usteerConfigOps(s)
	if len(ops) == 1 { // only the commit
		return ProbeUsteerProfile(), false, nil
	}

	snapshot, err := executor.Snapshot("usteer")
	if err != nil {
		return ProbeUsteerProfile(), false, fmt.Errorf("snapshot: %w", err)
	}
	restore := func() {
		_ = executor.Restore("usteer", snapshot)
		_ = restartUsteerService()
	}

	if err := executor.Apply(ops, nil); err != nil {
		restore()
		return ProbeUsteerProfile(), false, err
	}
	if err := restartUsteerService(); err != nil {
		recoverUsteer(restore)
		return ProbeUsteerProfile(), false, fmt.Errorf("usteer did not restart: %w", err)
	}
	for i := 0; i < 12; i++ {
		if usteerHealthy() {
			InvalidateKey("usteer")
			return ProbeUsteerProfile(), true, nil
		}
		time.Sleep(500 * time.Millisecond)
	}
	recoverUsteer(restore)
	return ProbeUsteerProfile(), false, fmt.Errorf("usteer did not come back with those settings; previous config restored")
}

// restartUsteerService runs the init script. The executor has no allowlisted
// op for starting a service (the rest of the panel uses the script directly).
func restartUsteerService() error {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/etc/init.d/usteer", "restart").CombinedOutput()
	if err != nil {
		return fmt.Errorf("%w (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// recoverUsteer runs the restore and gives the daemon a moment before the
// caller probes again.
func recoverUsteer(restore func()) {
	restore()
	time.Sleep(2 * time.Second)
}

func usteerInstalledHere() bool {
	return fileExists("/etc/init.d/usteer")
}

// FleetUsteerApplyResult is what happened on one node.
type FleetUsteerApplyResult struct {
	ID        string         `json:"id"`
	Name      string         `json:"name"`
	Address   string         `json:"address"`
	Local     bool           `json:"local"`
	OK        bool           `json:"ok"`
	Restarted bool           `json:"restarted"`
	Error     string         `json:"error,omitempty"`
	Profile   *UsteerProfile `json:"profile,omitempty"`
}

type FleetUsteerApplyReport struct {
	OK      bool                     `json:"ok"`
	Results []FleetUsteerApplyResult `json:"results"`
}

// ApplyFleetUsteer sends the same settings to the selected nodes. The local
// node is applied in process, the rest through their own panel, which owns
// its snapshot and rollback.
func ApplyFleetUsteer(ids []string, s UsteerSettings) (FleetUsteerApplyReport, error) {
	if err := s.validate(); err != nil {
		return FleetUsteerApplyReport{}, err
	}
	cfg, err := LoadFleetConfig()
	if err != nil {
		return FleetUsteerApplyReport{}, err
	}
	wanted := map[string]bool{}
	for _, id := range ids {
		wanted[id] = true
	}
	applyLocal := len(ids) == 0 || wanted["local"]
	all := len(ids) == 0

	results := []FleetUsteerApplyResult{}
	var mu sync.Mutex
	var wg sync.WaitGroup

	if applyLocal {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res := FleetUsteerApplyResult{ID: "local", Name: fleetDiscoveryHostname(), Local: true}
			profile, restarted, err := SetUsteerConfig(s)
			res.Restarted = restarted
			res.Profile = &profile
			if err != nil {
				res.Error = err.Error()
			} else {
				res.OK = true
			}
			mu.Lock()
			results = append(results, res)
			mu.Unlock()
		}()
	}

	for _, node := range cfg.Nodes {
		if !all && !wanted[node.ID] {
			continue
		}
		wg.Add(1)
		go func(n FleetNode) {
			defer wg.Done()
			res := applyUsteerOnPeer(n, s)
			mu.Lock()
			results = append(results, res)
			mu.Unlock()
		}(node)
	}
	wg.Wait()

	sort.SliceStable(results, func(i, j int) bool {
		if results[i].ID == "local" {
			return true
		}
		if results[j].ID == "local" {
			return false
		}
		return results[i].Name < results[j].Name
	})
	report := FleetUsteerApplyReport{Results: results, OK: true}
	for _, r := range results {
		if !r.OK {
			report.OK = false
			break
		}
	}
	return report, nil
}

// applyUsteerOnPeer posts the settings to the peer's own panel.
func applyUsteerOnPeer(node FleetNode, s UsteerSettings) FleetUsteerApplyResult {
	res := FleetUsteerApplyResult{ID: node.ID, Name: node.Name, Address: node.Address}
	client, base, err := fleetLogin(node.Address, node.Password, 40*time.Second)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	body, _ := json.Marshal(s)
	resp, err := client.Post(base+"/api/usteer/config", "application/json", strings.NewReader(string(body)))
	if err != nil {
		res.Error = fmt.Sprintf("apply: %v", err)
		return res
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		res.Error = "panel does not expose /api/usteer/config (update this node first)"
		return res
	}
	var out struct {
		Applied   bool           `json:"applied"`
		Restarted bool           `json:"restarted"`
		Profile   *UsteerProfile `json:"profile"`
		Error     string         `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		res.Error = "config decode"
		return res
	}
	if resp.StatusCode != http.StatusOK || out.Error != "" {
		res.Error = out.Error
		if res.Error == "" {
			res.Error = fmt.Sprintf("HTTP %d", resp.StatusCode)
		}
		return res
	}
	res.OK = true
	res.Restarted = out.Restarted
	res.Profile = out.Profile
	return res
}

// StartUsteer brings the daemon up when it is installed but not running. It is
// the first thing to try when steering is off because the service stopped with
// the config intact: it starts it and waits for ubus, without touching UCI.
func StartUsteer() (UsteerProfile, error) {
	if !usteerInstalledHere() {
		return ProbeUsteerProfile(), fmt.Errorf("usteer is not installed on this node")
	}
	if usteerHealthy() {
		return ProbeUsteerProfile(), nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/etc/init.d/usteer", "start").CombinedOutput()
	if err != nil {
		return ProbeUsteerProfile(), fmt.Errorf("start usteer: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	for i := 0; i < 12; i++ {
		if usteerHealthy() {
			InvalidateKey("usteer")
			return ProbeUsteerProfile(), nil
		}
		time.Sleep(500 * time.Millisecond)
	}
	return ProbeUsteerProfile(), fmt.Errorf("usteer did not answer on ubus after starting")
}
