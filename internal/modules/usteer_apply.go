package modules

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"regexp"
	"slices"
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
			// The rule of a network name, which is the rule of 802.11: up to
			// 32 bytes of anything that is not a line break. The quotes used
			// to be refused here and they are valid in a name; nothing is
			// pasted into a shell, the value travels as one argument of uci
			// (#1727, #1738).
			if strings.TrimSpace(ssid) == "" || len(ssid) > 32 || strings.ContainsAny(ssid, "\n\r") {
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
func SetUsteerConfig(s UsteerSettings) (_ UsteerProfile, rolledBack bool, err error) {
	var undo undoLog
	defer undo.report(&rolledBack, &err)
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
		undo.restore("usteer", snapshot)
		undo.reloaded(restartUsteerService())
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
	out, err := exec.CommandContext(ctx, usteerInitScript, "restart").CombinedOutput()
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
	return fileExists(usteerInitScript)
}

// usteerInitScript is a variable so tests can stand in for the service.
var usteerInitScript = "/etc/init.d/usteer"

// SetUsteerInitScriptForTest points the service at a script of the test.
func SetUsteerInitScriptForTest(t testT, path string) {
	t.Helper()
	old := usteerInitScript
	usteerInitScript = path
	t.Cleanup(func() { usteerInitScript = old })
}

// UsteerWindow opens a revert window over a change already applied to this
// node, whose config before it was snapshot. keep closes it and reports
// whether the change is still there; revert undoes the change.
type UsteerWindow func(snapshot string) (keep func() bool, revert func())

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

type fleetUsteerRequest struct {
	UsteerSettings
	Confirm bool `json:"confirm,omitempty"`
}

type fleetUsteerAnswer struct {
	Status     string `json:"status"`
	RolledBack bool   `json:"rolled_back"`
	Error      string `json:"error"`
	Change     string `json:"change"`
	Confirm    *struct {
		ID string `json:"id"`
	} `json:"confirm"`
	// New handler shape: ModuleResult<UsteerProfile>.
	State *UsteerProfile `json:"state"`
	// Legacy handler shape, still returned by nodes before #1356.
	Applied   *bool          `json:"applied"`
	Restarted bool           `json:"restarted"`
	Profile   *UsteerProfile `json:"profile"`
}

type preparedUsteerPeer struct {
	node    FleetNode
	session fleetSession
	profile UsteerProfile
}

// FleetUsteerTouchesLocal reports whether a selection includes this node. An
// empty one is the whole fleet.
func FleetUsteerTouchesLocal(ids []string) bool {
	return len(ids) == 0 || slices.Contains(ids, "local")
}

// ApplyFleetUsteer sends the same settings to the selected nodes as one
// change: every peer is read first, the peers arm a confirm window and are
// not kept until the local node also applied, and any failure restores what
// was already applied (#1356). The local node goes through window, so it
// goes back too if this process dies halfway.
func ApplyFleetUsteer(ids []string, s UsteerSettings, window UsteerWindow) (FleetUsteerApplyReport, error) {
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
	applyLocal := FleetUsteerTouchesLocal(ids)
	all := len(ids) == 0

	selectedPeers := []FleetNode{}
	for _, node := range cfg.Nodes {
		if !all && !wanted[node.ID] {
			continue
		}
		selectedPeers = append(selectedPeers, node)
	}

	localName := fleetDiscoveryHostname()
	localResult := FleetUsteerApplyResult{ID: "local", Name: localName, Local: true}
	peerResults := make([]FleetUsteerApplyResult, len(selectedPeers))
	for i, node := range selectedPeers {
		peerResults[i] = FleetUsteerApplyResult{ID: node.ID, Name: node.Name, Address: node.Address}
	}
	buildReport := func(ok bool) FleetUsteerApplyReport {
		results := []FleetUsteerApplyResult{}
		if applyLocal {
			results = append(results, localResult)
		}
		results = append(results, peerResults...)
		report := FleetUsteerApplyReport{Results: results, OK: ok}
		if ok {
			for _, r := range results {
				if !r.OK {
					report.OK = false
					break
				}
			}
		}
		return report
	}
	abort := func(failedID, failedName string, err error) FleetUsteerApplyReport {
		if applyLocal {
			if failedID == "local" {
				localResult.Error = err.Error()
			} else {
				localResult.Error = "not applied: preflight failed on " + failedName
			}
		}
		for i := range peerResults {
			if peerResults[i].ID == failedID {
				peerResults[i].Error = err.Error()
			} else {
				peerResults[i].Error = "not applied: preflight failed on " + failedName
			}
		}
		return buildReport(false)
	}

	// Preflight: local snapshot and each peer's profile before touching
	// anything.
	localSnap := ""
	if applyLocal {
		if !usteerInstalledHere() {
			return abort("local", localName, fmt.Errorf("usteer is not installed on this node")), nil
		}
		snap, err := executor.Snapshot("usteer")
		if err != nil {
			return abort("local", localName, fmt.Errorf("snapshot: %w", err)), nil
		}
		localSnap = snap
	}

	prepared := make([]preparedUsteerPeer, 0, len(selectedPeers))
	for _, node := range selectedPeers {
		session, err := openFleetSession(node, 40*time.Second)
		if err != nil {
			return abort(node.ID, node.Name, err), nil
		}
		resp, err := session.client.Get(session.base + "/api/usteer/profile")
		if err != nil {
			return abort(node.ID, node.Name, err), nil
		}
		if resp.StatusCode == http.StatusNotFound {
			resp.Body.Close()
			return abort(node.ID, node.Name, fmt.Errorf("panel does not expose /api/usteer/profile (update this node first)")), nil
		}
		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			return abort(node.ID, node.Name, fmt.Errorf("usteer read: HTTP %d", resp.StatusCode)), nil
		}
		var profile UsteerProfile
		if err := json.NewDecoder(io.LimitReader(resp.Body, fleetReplyMaxBytes)).Decode(&profile); err != nil {
			resp.Body.Close()
			return abort(node.ID, node.Name, fmt.Errorf("usteer decode: %w", err)), nil
		}
		resp.Body.Close()
		if !profile.Installed {
			return abort(node.ID, node.Name, fmt.Errorf("usteer is not installed on this node")), nil
		}
		prepared = append(prepared, preparedUsteerPeer{node: node, session: session, profile: profile})
	}

	var undo undoLog
	restoreLocal := func() {
		if !applyLocal || localSnap == "" {
			return
		}
		undo.restore("usteer", localSnap)
		undo.reloaded(restartUsteerService())
	}

	// Apply every peer in parallel so all confirm windows fit inside 30 s.
	armed := make([]bool, len(prepared))
	confirmIDs := make([]string, len(prepared))
	changeIDs := make([]string, len(prepared))
	var wg sync.WaitGroup
	for i := range prepared {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			p := prepared[i]
			raw, status, err := fleetPost(p.session.client, p.session.base+"/api/usteer/config",
				fleetUsteerRequest{UsteerSettings: s, Confirm: true})
			if err != nil {
				peerResults[i].Error = fmt.Sprintf("apply: %v", err)
				return
			}
			var ans fleetUsteerAnswer
			_ = json.Unmarshal(raw, &ans)
			if ans.RolledBack || ans.Status == "rolled_back" {
				peerResults[i].Error = ans.Error
				if peerResults[i].Error == "" {
					peerResults[i].Error = "the node undid the change"
				}
				return
			}
			if status == http.StatusNotFound {
				peerResults[i].Error = "panel does not expose /api/usteer/config (update this node first)"
				return
			}
			if status < 200 || status >= 300 || ans.Error != "" {
				peerResults[i].Error = ans.Error
				if peerResults[i].Error == "" {
					peerResults[i].Error = fmt.Sprintf("HTTP %d", status)
				}
				return
			}
			applied := ans.Status == "applied" || (ans.Applied != nil && *ans.Applied)
			if !applied {
				peerResults[i].Error = "the node did not confirm the change"
				return
			}
			if ans.State != nil {
				peerResults[i].Profile = ans.State
			} else if ans.Profile != nil {
				peerResults[i].Profile = ans.Profile
			}
			if ans.Restarted {
				peerResults[i].Restarted = true
			}
			if ans.Confirm == nil || ans.Confirm.ID == "" {
				peerResults[i].Error = "applied without a confirm window (update this node first)"
				return
			}
			armed[i] = true
			confirmIDs[i] = ans.Confirm.ID
			changeIDs[i] = ans.Change
		}(i)
	}
	wg.Wait()

	failPeerIdx := -1
	for i := range prepared {
		if !armed[i] {
			failPeerIdx = i
			break
		}
	}
	if failPeerIdx >= 0 {
		failName := prepared[failPeerIdx].node.Name
		for i := range prepared {
			if i == failPeerIdx {
				continue
			}
			if armed[i] {
				if err := fleetConfirmRollback(prepared[i].session, confirmIDs[i]); err != nil {
					peerResults[i].Error = "rollback failed after " + failName + " failed: " + err.Error()
				} else {
					peerResults[i].OK = false
					peerResults[i].Error = "reverted because " + failName + " failed: " + peerResults[failPeerIdx].Error
				}
			} else if peerResults[i].Error == "" {
				peerResults[i].Error = "not applied: " + failName + " failed"
			}
		}
		if applyLocal {
			localResult.Error = "not applied: " + failName + " failed"
		}
		return buildReport(false), nil
	}

	// All peers are applied and armed. Now the local node, if selected.
	keepLocal, revertLocal := func() bool { return true }, func() {}
	if applyLocal {
		profile, restarted, err := SetUsteerConfig(s)
		if err != nil {
			restoreLocal()
			undo.report(nil, &err)
			localResult.Error = err.Error()
			for i := range prepared {
				if rollbackErr := fleetConfirmRollback(prepared[i].session, confirmIDs[i]); rollbackErr != nil {
					peerResults[i].Error = "rollback failed after the local node failed: " + rollbackErr.Error()
				} else {
					peerResults[i].Error = "reverted because the local node failed: " + err.Error()
				}
			}
			return buildReport(false), nil
		}
		localResult.Profile = &profile
		localResult.Restarted = restarted
		keepLocal, revertLocal = window(localSnap)
	}

	// undoPeers takes back every peer but skip: the first kept ones through
	// their journal, the rest by closing their window.
	undoPeers := func(kept, skip int, why string) {
		for j := range prepared {
			if j == skip {
				continue
			}
			peerResults[j].OK = false
			if j < kept {
				if changeIDs[j] == "" {
					peerResults[j].Error = "kept, but could not undo: the node returned no change id"
				} else if err := fleetUndoKeptChange(prepared[j].session, changeIDs[j]); err != nil {
					peerResults[j].Error = "kept, but undoing failed: " + err.Error()
				} else {
					peerResults[j].Error = "reverted because " + why
				}
				continue
			}
			if err := fleetConfirmRollback(prepared[j].session, confirmIDs[j]); err != nil {
				peerResults[j].Error = "rollback failed after " + why + ": " + err.Error()
			} else {
				peerResults[j].Error = "reverted because " + why
			}
		}
	}

	// Keep the peers only after everything applied. A keep failure undoes
	// what was already kept and restores the local snapshot.
	for i := range prepared {
		if err := fleetConfirmKeep(prepared[i].session, confirmIDs[i]); err != nil {
			failName := prepared[i].node.Name
			peerResults[i].Error = "applied, but keeping the change failed: " + err.Error()
			if rbErr := fleetConfirmRollback(prepared[i].session, confirmIDs[i]); rbErr == nil {
				peerResults[i].Error = "reverted because keeping failed: " + err.Error()
			} else {
				peerResults[i].Error += "; rollback failed: " + rbErr.Error()
			}
			undoPeers(i, i, "keeping failed on "+failName)
			if applyLocal {
				revertLocal()
				localResult.OK = false
				localResult.Error = "reverted because keeping failed on " + failName
			}
			return buildReport(false), nil
		}
		peerResults[i].OK = true
	}
	if applyLocal {
		if !keepLocal() {
			localResult.Error = "the change was undone before the rest of the fleet was ready"
			undoPeers(len(prepared), -1, localName+" went back to its previous settings")
			return buildReport(false), nil
		}
		localResult.OK = true
	}
	return buildReport(true), nil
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
	out, err := exec.CommandContext(ctx, usteerInitScript, "start").CombinedOutput()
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
