package modules

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/gnacho/netgrip/internal/executor"
)

var uciConfigs = []string{
	"network", "dhcp", "firewall", "wireless",
	"system", "dropbear", "uhttpd", "sqm", "ddns", "mwan3",
}

// maxSnapshots bounds the copies kept on the overlay, A/B: the current
// configuration and the one before it. The wizard, the NetPulse
// config_backup event and every self-update create snapshots, so without a
// cap a long-lived router accumulates them forever. Two is what a rollback
// needs; the binary backups are kept apart and are bounded to one.
const maxSnapshots = 2

// var so tests can point it at a temporary directory.
var snapshotDir = "/etc/netgrip/snapshots"

type ConfigSnapshot struct {
	ID        string `json:"id"`
	Timestamp int64  `json:"timestamp"`
	Configs   int    `json:"configs"`
}

type ConfigDiff struct {
	Config string `json:"config"`
	Before string `json:"before"`
	After  string `json:"after"`
}

type DriftLine struct {
	Kind string `json:"kind"` // added | removed
	Text string `json:"text"`
	// Section is the header of the UCI section the line belongs to, as
	// `uci export` writes it ("config zone 'lan'", "config rule"), so a
	// changed option can be placed in a file with many sections (#1682).
	Section string `json:"section,omitempty"`
}

type DriftConfig struct {
	Config string      `json:"config"`
	Lines  []DriftLine `json:"lines"`
	// OrderChanged says the lines are the same in another order. Only the
	// firewall reports it, and Lines is empty then.
	OrderChanged bool `json:"order_changed,omitempty"`
}

type DriftProbe struct {
	HasBaseline bool          `json:"has_baseline"`
	SnapshotID  string        `json:"snapshot_id"`
	SnapshotTS  int64         `json:"snapshot_ts"`
	Changes     int           `json:"changes"`
	Configs     []DriftConfig `json:"configs"`
}

func ListSnapshots() []ConfigSnapshot {
	entries, err := os.ReadDir(snapshotDir)
	if err != nil {
		return nil
	}
	var snaps []ConfigSnapshot
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		files, _ := os.ReadDir(filepath.Join(snapshotDir, e.Name()))
		snaps = append(snaps, ConfigSnapshot{
			ID:        e.Name(),
			Timestamp: info.ModTime().Unix(),
			Configs:   len(files),
		})
	}
	sort.Slice(snaps, func(i, j int) bool { return snaps[i].Timestamp > snaps[j].Timestamp })
	return snaps
}

// PruneSnapshots keeps the newest maxSnapshots config snapshots and removes
// the rest. It runs at startup too, so copies left by older builds are
// collected without waiting for the next snapshot. Only valid snapshot ids
// are touched: anything else in the directory is left alone.
func PruneSnapshots() {
	pruneSnapshots(maxSnapshots)
}

func pruneSnapshots(keep int) {
	if keep < 0 {
		return
	}
	snaps := ListSnapshots()
	if len(snaps) <= keep {
		return
	}
	for _, snap := range snaps[keep:] {
		if !isValidSnapshotID(snap.ID) {
			continue
		}
		if err := os.RemoveAll(filepath.Join(snapshotDir, snap.ID)); err != nil {
			log.Printf("netgrip: prune snapshot %s: %v", snap.ID, err)
			continue
		}
		log.Printf("netgrip: pruned snapshot %s (keeping the newest %d)", snap.ID, keep)
	}
}

func CreateSnapshot() (*ConfigSnapshot, error) {
	InvalidateKey("drift")
	id := time.Now().Format("20060102-150405")
	dir := filepath.Join(snapshotDir, id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("mkdir: %w", err)
	}
	// They carry the Wi-Fi and VPN keys. The directory of older versions was
	// open to every user, and closing it covers the copies already in it.
	if err := os.Chmod(snapshotDir, 0o700); err != nil {
		return nil, fmt.Errorf("chmod: %w", err)
	}
	count := 0
	for _, cfg := range uciConfigs {
		content, err := executor.Snapshot(cfg)
		if err != nil {
			continue
		}
		if err := writePrivate(filepath.Join(dir, cfg+".uci"), []byte(content)); err != nil {
			continue
		}
		count++
	}
	if count == 0 {
		os.RemoveAll(dir)
		return nil, fmt.Errorf("no configs exported")
	}
	pruneSnapshots(maxSnapshots)
	return &ConfigSnapshot{ID: id, Timestamp: time.Now().Unix(), Configs: count}, nil
}

func DeleteSnapshot(id string) error {
	InvalidateKey("drift")
	if !isValidSnapshotID(id) {
		return fmt.Errorf("invalid snapshot id")
	}
	return os.RemoveAll(filepath.Join(snapshotDir, id))
}

// snapshotCurrent stands for the running configuration in DiffSnapshots.
const snapshotCurrent = "current"

// ErrSnapshotNotFound means the copy asked for is no longer stored.
var ErrSnapshotNotFound = errors.New("snapshot not found")

// DiffSnapshots compares two stored copies, or a copy with the running
// configuration when to is "current". That one is read live and not stored:
// with maxSnapshots copies kept, one more would push out the oldest.
func DiffSnapshots(from, to string) ([]ConfigDiff, error) {
	readFrom, err := snapshotReader(from)
	if err != nil {
		return nil, err
	}
	readTo := executor.Snapshot
	if to != snapshotCurrent {
		if readTo, err = snapshotReader(to); err != nil {
			return nil, err
		}
	}
	var diffs []ConfigDiff
	for _, cfg := range uciConfigs {
		before, _ := readFrom(cfg)
		after, _ := readTo(cfg)
		if before == after {
			continue
		}
		diffs = append(diffs, ConfigDiff{
			Config: cfg,
			Before: before,
			After:  after,
		})
	}
	return diffs, nil
}

func snapshotReader(id string) (func(cfg string) (string, error), error) {
	if !isValidSnapshotID(id) {
		return nil, fmt.Errorf("invalid snapshot id")
	}
	for _, snap := range ListSnapshots() {
		if snap.ID != id {
			continue
		}
		dir := filepath.Join(snapshotDir, snap.ID)
		return func(cfg string) (string, error) {
			content, err := os.ReadFile(filepath.Join(dir, cfg+".uci"))
			return string(content), err
		}, nil
	}
	return nil, ErrSnapshotNotFound
}

// RollbackSnapshot restores every config the snapshot holds and reloads the
// services they feed.
//
// It never stops at the first failure: giving up after network and before
// firewall leaves a mix no one asked for. Every config is attempted, the
// reloads run when anything was restored, and whatever failed is returned by
// name. A config the snapshot does not hold is skipped, not failed. The cause
// of each failure goes to the log and stays out of the error, which the API
// shows as it is: it can carry a path or the output of an init script.
func RollbackSnapshot(id string) error {
	InvalidateKey("drift")
	if !isValidSnapshotID(id) {
		return fmt.Errorf("invalid snapshot id")
	}
	dir := filepath.Join(snapshotDir, id)
	restored := 0
	var errs []error
	for _, cfg := range uciConfigs {
		content, err := os.ReadFile(filepath.Join(dir, cfg+".uci"))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err == nil {
			err = executor.Restore(cfg, string(content))
		}
		if errors.Is(err, executor.ErrStagedNotDropped) {
			// The config is back: this is a note for the log, not a failure.
			log.Printf("netgrip: rollback to snapshot %s: %v", id, err)
			err = nil
		}
		if err != nil {
			log.Printf("netgrip: rollback to snapshot %s: %s not restored: %v", id, cfg, err)
			errs = append(errs, fmt.Errorf("%s was not restored", cfg))
			continue
		}
		restored++
	}
	if restored == 0 {
		return errors.Join(append([]error{fmt.Errorf("no configs restored from snapshot %s", id)}, errs...)...)
	}
	reload := func(service, action string) {
		if err := execRun(executor.Op{Kind: "initd", Args: []string{service, action}}); err != nil {
			log.Printf("netgrip: rollback to snapshot %s: %v", id, err)
			errs = append(errs, fmt.Errorf("%s %s failed after the restore", service, action))
		}
	}
	reload("network", "reload")
	if executor.ServiceEnabled("firewall") {
		reload("firewall", "reload")
	}
	if executor.ServiceRunning("dnsmasq") {
		reload("dnsmasq", "restart")
	}
	return errors.Join(errs...)
}

func isValidSnapshotID(id string) bool {
	if len(id) != 15 || id[8] != '-' {
		return false
	}
	for _, c := range id {
		if !((c >= '0' && c <= '9') || c == '-') {
			return false
		}
	}
	return true
}

func ExportSnapshot(id string) ([]byte, error) {
	if !isValidSnapshotID(id) {
		return nil, fmt.Errorf("invalid snapshot id")
	}
	dir := filepath.Join(snapshotDir, id)
	if _, err := os.Stat(dir); os.IsNotExist(err) {
		return nil, fmt.Errorf("snapshot %s not found", id)
	}
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gw)
	for _, cfg := range uciConfigs {
		path := filepath.Join(dir, cfg+".uci")
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		hdr := &tar.Header{Name: cfg + ".uci", Size: int64(len(data)), Mode: 0644}
		if err := tw.WriteHeader(hdr); err != nil {
			continue
		}
		tw.Write(data)
	}
	tw.Close()
	gw.Close()
	return buf.Bytes(), nil
}

type LinkBounceResult struct {
	Iface string `json:"iface"`
	Ok    bool   `json:"ok"`
}

func BlockPort(iface string, blocked bool) (*LinkBounceResult, error) {
	if err := executor.Validate(executor.Op{Kind: "ip_link", Args: []string{iface, "down"}}); err != nil {
		return nil, fmt.Errorf("invalid interface: %s", iface)
	}
	ports := bridgePorts()
	if !ports[iface] {
		return nil, fmt.Errorf("interface %s is not a bridge port", iface)
	}
	action := "down"
	if !blocked {
		action = "up"
	}
	if err := executor.Run(executor.Op{Kind: "ip_link", Args: []string{iface, action}}); err != nil {
		return nil, err
	}
	return &LinkBounceResult{Iface: iface, Ok: true}, nil
}

func BounceLink(iface string) (*LinkBounceResult, error) {
	if err := executor.Validate(executor.Op{Kind: "ip_link", Args: []string{iface, "down"}}); err != nil {
		return nil, fmt.Errorf("invalid interface: %s", iface)
	}
	ports := bridgePorts()
	if !ports[iface] {
		return nil, fmt.Errorf("interface %s is not a bridge port", iface)
	}
	if err := executor.Run(executor.Op{Kind: "ip_link", Args: []string{iface, "down"}}); err != nil {
		return nil, err
	}
	time.Sleep(2 * time.Second)
	if err := executor.Run(executor.Op{Kind: "ip_link", Args: []string{iface, "up"}}); err != nil {
		return nil, err
	}
	return &LinkBounceResult{Iface: iface, Ok: true}, nil
}

func bridgePorts() map[string]bool {
	return bridgePortsOf(LANBridge())
}

// bridgePortsOf lists the member ports of a bridge. The bridge name comes
// from the config rather than a hardcoded "br-lan": renaming the bridge
// used to make every port-based probe (VLANs, PoE, storm control, MAC ACL)
// come up empty.
func bridgePortsOf(bridge string) map[string]bool {
	ports := map[string]bool{}
	entries, err := os.ReadDir("/sys/class/net/" + bridge + "/brif")
	if err != nil {
		return ports
	}
	for _, e := range entries {
		ports[e.Name()] = true
	}
	return ports
}

type LoopEntry struct {
	MAC   string   `json:"mac"`
	Ports []string `json:"ports"`
}

type LoopResult struct {
	Loops  []LoopEntry `json:"loops"`
	HasHub bool        `json:"has_hub"`
}

func DetectLoops() *LoopResult {
	fdb := bridgeFdb()
	macPorts := map[string][]string{}
	for port, macs := range fdb {
		for _, mac := range macs {
			mac = strings.ToLower(mac)
			macPorts[mac] = append(macPorts[mac], port)
		}
	}
	loops := make([]LoopEntry, 0)
	hasHub := false
	wifiPorts := map[string]bool{}
	for name := range bridgePorts() {
		if strings.HasPrefix(name, "phy") || strings.HasPrefix(name, "wlan") {
			wifiPorts[name] = true
		}
	}
	for mac, ports := range macPorts {
		wiredOnly := true
		for _, p := range ports {
			if wifiPorts[p] {
				wiredOnly = false
				break
			}
		}
		if !wiredOnly || len(ports) < 2 {
			continue
		}
		loops = append(loops, LoopEntry{MAC: mac, Ports: ports})
	}
	for _, ports := range macPorts {
		wired := 0
		for _, p := range ports {
			if !wifiPorts[p] {
				wired++
			}
		}
		if wired > 5 {
			hasHub = true
			break
		}
	}
	return &LoopResult{Loops: loops, HasHub: hasHub}
}

type IGMPProbe struct {
	Applicable bool `json:"applicable"`
	Enabled    bool `json:"enabled"`
}

func ProbeIGMP() *IGMPProbe {
	data, err := os.ReadFile("/sys/class/net/" + LANBridge() + "/bridge/multicast_snooping")
	if err != nil {
		return &IGMPProbe{Applicable: false}
	}
	return &IGMPProbe{
		Applicable: true,
		Enabled:    strings.TrimSpace(string(data)) == "1",
	}
}

func SetIGMP(enabled bool) (*IGMPProbe, error) {
	probe := ProbeIGMP()
	if !probe.Applicable {
		return nil, fmt.Errorf("IGMP snooping not available")
	}
	val := "0"
	if enabled {
		val = "1"
	}
	if err := os.WriteFile("/sys/class/net/"+LANBridge()+"/bridge/multicast_snooping", []byte(val), 0644); err != nil {
		return nil, fmt.Errorf("write igmp: %w", err)
	}
	return ProbeIGMP(), nil
}

func ProbeDrift() *DriftProbe {
	return probeDriftConfigs(uciConfigs)
}

// probeDriftConfigs compares only the given UCI configs against the latest
// snapshot. The fleet drift (#1408) uses it to keep the report to network,
// dhcp and firewall.
func probeDriftConfigs(configs []string) *DriftProbe {
	snaps := ListSnapshots()
	if len(snaps) == 0 {
		return &DriftProbe{HasBaseline: false, Configs: []DriftConfig{}}
	}
	latest := snaps[0]
	dir := filepath.Join(snapshotDir, latest.ID)
	changed := make([]DriftConfig, 0, len(configs))
	for _, cfg := range configs {
		baseContent, err := os.ReadFile(filepath.Join(dir, cfg+".uci"))
		if err != nil {
			continue
		}
		current, err := executor.Snapshot(cfg)
		if err != nil {
			continue
		}
		lines := diffLines(string(baseContent), current)
		if len(lines) > 0 {
			changed = append(changed, DriftConfig{Config: cfg, Lines: lines})
		} else if cfg == "firewall" && firewallOrderChanged(string(baseContent), current) {
			changed = append(changed, DriftConfig{Config: cfg, Lines: []DriftLine{}, OrderChanged: true})
		}
	}
	return &DriftProbe{
		HasBaseline: true,
		SnapshotID:  latest.ID,
		SnapshotTS:  latest.Timestamp,
		Changes:     driftChangeCount(changed),
		Configs:     changed,
	}
}

// driftChangeCount is what the overview card and the fleet view print as
// "changes": the lines the diff lists, plus one for a config reported only
// as reordered. Counting config files made ten edits in one file read as
// one change (#1682).
func driftChangeCount(configs []DriftConfig) int {
	n := 0
	for _, c := range configs {
		n += len(c.Lines)
		if c.OrderChanged {
			n++
		}
	}
	return n
}

// driftStatement is a UCI statement as the diff sees it: its text without
// the trailing newline, and the section header above it.
type driftStatement struct {
	section, text string
}

// driftStatements splits an export into statements, each with the section
// header it belongs to. The package header is not a section; a statement
// before the first section belongs to none. A value that spans lines is one
// statement, so a line inside it that looks like a header cannot move the
// rest (#1682).
func driftStatements(export string) []driftStatement {
	var out []driftStatement
	for _, st := range uciStatements(export) {
		text := strings.TrimRight(st.text, "\n")
		if strings.TrimSpace(text) == "" {
			continue
		}
		section := st.section
		if strings.HasPrefix(section, "package ") {
			section = ""
		}
		out = append(out, driftStatement{section: section, text: text})
	}
	return out
}

// diffLines lists the lines added to and removed from a `uci export`, with
// the section header each one belongs to.
//
// An export repeats lines across sections all the time (option target
// 'ACCEPT', option enabled '1'), so each side is counted instead of collapsed
// into a set: a rule going from DROP to ACCEPT shows up even when other rules
// already use both values, once per occurrence gained or lost (#1589). The
// count is per section, which is what lets a changed option be placed in a
// config with many sections (#1682).
//
// Only how many times a line appears is compared, not where: the same lines
// in another order are no difference. firewallOrderChanged covers the one config
// where they are.
func diffLines(before, after string) []DriftLine {
	old := driftStatements(before)
	// left counts the occurrences of each old statement not matched yet.
	left := map[driftStatement]int{}
	for _, st := range old {
		left[st]++
	}
	var lines []DriftLine
	for _, st := range driftStatements(after) {
		if left[st] > 0 {
			left[st]--
			continue
		}
		lines = append(lines, DriftLine{Kind: "added", Text: st.text, Section: st.section})
	}
	for _, st := range old {
		if left[st] > 0 {
			left[st]--
			lines = append(lines, DriftLine{Kind: "removed", Text: st.text, Section: st.section})
		}
	}
	sort.Slice(lines, func(i, j int) bool {
		if lines[i].Section != lines[j].Section {
			return lines[i].Section < lines[j].Section
		}
		if lines[i].Kind != lines[j].Kind {
			return lines[i].Kind < lines[j].Kind
		}
		return lines[i].Text < lines[j].Text
	})
	return lines
}

// firewallOrderChanged compares two firewall exports that have the same lines.
//
// fw4 emits rules, redirects and nat sections in the order of the file and the
// first match wins, so each of those types is compared in sequence. The other
// sections, and the options inside a section, can move without changing the
// result: for them it only matters that no line went to another section.
func firewallOrderChanged(before, after string) bool {
	if before == after {
		return false
	}
	oldAll, oldOrdered := firewallExportSections(before)
	newAll, newOrdered := firewallExportSections(after)
	return !slices.Equal(oldAll, newAll) || !maps.EqualFunc(oldOrdered, newOrdered, slices.Equal)
}

// firewallExportSections returns the text of every section, sorted, and the ones
// whose position counts by type, in file order. The options of a section are
// sorted, so their order does not make two sections different.
func firewallExportSections(export string) (all []string, ordered map[string][]string) {
	ordered = map[string][]string{}
	var head string
	var options []string
	add := func() {
		slices.Sort(options)
		text := head + "\n" + strings.Join(options, "\n")
		all = append(all, text)
		if f := strings.Fields(head); len(f) > 1 && f[0] == "config" {
			switch f[1] {
			case "rule", "redirect", "nat":
				ordered[f[1]] = append(ordered[f[1]], text)
			}
		}
		options = nil
	}
	for _, st := range uciStatements(export) {
		text := strings.TrimSpace(st.text)
		switch {
		case text == "":
		case reUCIHeadLine.MatchString(text):
			add()
			head = text
		default:
			options = append(options, text)
		}
	}
	add()
	slices.Sort(all)
	return all, ordered
}
