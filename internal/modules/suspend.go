package modules

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/gnacho/netgrip/internal/executor"
)

// Suspending every client restriction NetGrip applies (#1684): the way out
// when one of them locks the operator out of the panel. `netgrip unlock` runs
// it from SSH, with the panel running or stopped, and `netgrip resume` (or the
// button in the panel) puts back what the saved configuration says.
//
// The marker file is what makes it last: every path that applies a restriction
// goes through beginRestriction and applies nothing while the marker exists,
// and netgrip-restore-rules checks it at boot. Saving a restriction still
// works, it just waits for the resume.
//
// The JSON files each module keeps are never touched. Client blocks have no
// such file, they live in uci only: the wired ones are switched off in place
// with `enabled 0`, which keeps their order and contents, and the wifi ones
// are taken out of the deny list and noted in lifted-blocks.json.

// vars so tests can point them at temporary files.
var (
	suspendMarkerPath = "/etc/netgrip/restrictions-suspended"
	liftedBlocksPath  = "/etc/netgrip/lifted-blocks.json"
	wifiBlocksPath    = "/etc/netgrip/wifi-blocks.json"
	suspendLockPath   = "/var/lock/netgrip-restrictions.lock"
	// Longer than a radio reconfiguration, the slowest thing a scheduler tick
	// does while holding the lock.
	suspendLockWait = 2 * time.Minute
)

// RestrictionItem is what happened to one restriction.
type RestrictionItem struct {
	Kind   string `json:"kind" tsenum:"parental|quota|client_limit|port_rate|mac_acl|client_block|state"`
	Target string `json:"target"`
	// kept: left as it was, and Detail says why.
	Status string `json:"status" tsenum:"lifted|restored|kept|failed"`
	Detail string `json:"detail,omitempty"`
}

// RestrictionsState is the API view. Items is only filled by a resume.
type RestrictionsState struct {
	Suspended bool              `json:"suspended"`
	Items     []RestrictionItem `json:"items,omitempty"`
}

// RestrictionsFailed reports whether any item could not be done.
func RestrictionsFailed(items []RestrictionItem) bool {
	for _, i := range items {
		if i.Status == "failed" {
			return true
		}
	}
	return false
}

// RestrictionsSuspended reports whether the marker is there. Anything but
// "it does not exist" counts as suspended: a marker that cannot be read must
// not bring the restrictions back.
func RestrictionsSuspended() bool {
	_, err := os.Stat(suspendMarkerPath)
	return err == nil || !errors.Is(err, os.ErrNotExist)
}

// ProbeRestrictions is the read side of the API.
func ProbeRestrictions() RestrictionsState {
	return RestrictionsState{Suspended: RestrictionsSuspended()}
}

// lockRestrictions takes the lock that keeps the CLI and the panel, two
// processes, from applying and lifting at the same time. ok is false when
// somebody else still holds it after suspendLockWait. A lock file that cannot
// be opened does not stop the caller.
func lockRestrictions(how int) (release func(), ok bool) {
	f, err := os.OpenFile(suspendLockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return func() {}, true
	}
	deadline := time.Now().Add(suspendLockWait)
	for {
		err := syscall.Flock(int(f.Fd()), how|syscall.LOCK_NB)
		if err == nil {
			return func() { _ = f.Close() }, true
		}
		if time.Now().After(deadline) {
			_ = f.Close()
			return func() {}, false
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// beginRestriction opens a section that applies restrictions and reports
// whether they are suspended, in which case the caller saves and applies
// nothing. The lock is shared, so sections can nest, and it is always taken
// before any of the module mutexes.
func beginRestriction() (release func(), suspended bool) {
	release, _ = lockRestrictions(syscall.LOCK_SH)
	return release, RestrictionsSuspended()
}

// wifiBlock is one MAC in the deny list of one wifi-iface section.
type wifiBlock struct {
	Section string `json:"section"`
	MAC     string `json:"mac"`
}

// liftedBlocks is what a resume needs and no configuration file holds.
type liftedBlocks struct {
	Wifi  []wifiBlock `json:"wifi,omitempty"`
	Cable []string    `json:"cable,omitempty"` // firewall section names
}

// blocksMu guards the two block files inside this process; between processes
// the restrictions lock does.
var blocksMu sync.Mutex

func readJSONFile(path string, into any) error {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return json.Unmarshal(data, into)
}

func writeStateFile(path string, empty bool, v any) error {
	if empty {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(path, data)
}

func loadLifted() (liftedBlocks, error) {
	var l liftedBlocks
	err := readJSONFile(liftedBlocksPath, &l)
	return l, err
}

func saveLifted(l liftedBlocks) error {
	return writeStateFile(liftedBlocksPath, len(l.Wifi) == 0 && len(l.Cable) == 0, l)
}

func (l *liftedBlocks) addWifi(b wifiBlock) {
	for _, have := range l.Wifi {
		if have.Section == b.Section && strings.EqualFold(have.MAC, b.MAC) {
			return
		}
	}
	l.Wifi = append(l.Wifi, b)
}

func (l *liftedBlocks) addCable(section string) {
	for _, have := range l.Cable {
		if have == section {
			return
		}
	}
	l.Cable = append(l.Cable, section)
}

// loadWifiBlocks returns the wifi blocks made in the panel, by section. The
// deny list is shared with LuCI and has no room for an owner, so NetGrip notes
// its own entries here and never lifts one it cannot prove is its own.
func loadWifiBlocks() map[string][]string {
	out := map[string][]string{}
	_ = readJSONFile(wifiBlocksPath, &out)
	return out
}

func ownsWifiBlock(owned map[string][]string, section, mac string) bool {
	for _, m := range owned[section] {
		if strings.EqualFold(m, mac) {
			return true
		}
	}
	return false
}

// noteWifiBlock records that the panel blocked or unblocked mac in these
// sections. An unblock also forgets the lifted copy, or a resume would bring
// the block back.
func noteWifiBlock(mac string, sections []string, blocked bool) error {
	blocksMu.Lock()
	defer blocksMu.Unlock()
	owned := loadWifiBlocks()
	touched := map[string]bool{}
	for _, s := range sections {
		touched[s] = true
		var keep []string
		for _, m := range owned[s] {
			if !strings.EqualFold(m, mac) {
				keep = append(keep, m)
			}
		}
		if blocked {
			keep = append(keep, mac)
		}
		if len(keep) == 0 {
			delete(owned, s)
		} else {
			owned[s] = keep
		}
	}
	if err := writeStateFile(wifiBlocksPath, len(owned) == 0, owned); err != nil {
		return err
	}
	if blocked {
		return nil
	}
	lifted, err := loadLifted()
	if err != nil {
		return err
	}
	var keep []wifiBlock
	for _, b := range lifted.Wifi {
		if !touched[b.Section] || !strings.EqualFold(b.MAC, mac) {
			keep = append(keep, b)
		}
	}
	if len(keep) == len(lifted.Wifi) {
		return nil
	}
	lifted.Wifi = keep
	return saveLifted(lifted)
}

// saveSuspendedWifiBlock stores a wifi block made while restrictions are
// suspended: the resume is what puts it in the deny list.
func saveSuspendedWifiBlock(mac string, sections []string) error {
	var missing []string
	for _, s := range sections {
		if !wifiDenies(s, mac) {
			missing = append(missing, s)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	if err := noteWifiBlock(mac, missing, true); err != nil {
		return err
	}
	blocksMu.Lock()
	defer blocksMu.Unlock()
	lifted, err := loadLifted()
	if err != nil {
		return err
	}
	for _, s := range missing {
		lifted.addWifi(wifiBlock{Section: s, MAC: mac})
	}
	return saveLifted(lifted)
}

func wifiDenies(section, mac string) bool {
	if uciGet("wireless."+section+".macfilter") != "deny" {
		return false
	}
	for _, m := range strings.Fields(uciGet("wireless." + section + ".maclist")) {
		if strings.EqualFold(m, mac) {
			return true
		}
	}
	return false
}

// saveSuspendedCableBlock stores a wired block made while restrictions are
// suspended: the same rules, switched off, and noted for the resume.
func saveSuspendedCableBlock(mac string) error {
	section := "netgrip_block_" + strings.ReplaceAll(mac, ":", "")
	blocksMu.Lock()
	defer blocksMu.Unlock()
	lifted, err := loadLifted()
	if err != nil {
		return err
	}
	ops := cableBlockSetOps(mac)
	for _, s := range []string{section, section + wiredForwardSuffix} {
		lifted.addCable(s)
		ops = append(ops, executor.Op{Kind: "uci_set", Args: []string{"firewall." + s + ".enabled", "0"}})
	}
	if err := saveLifted(lifted); err != nil {
		return err
	}
	return execOps(append(ops, executor.Op{Kind: "uci_commit", Args: []string{"firewall"}}), nil)
}

// configuredBlockedBands is blockedBands plus the wifi blocks a suspension
// lifted: for the panel they are still configured, and have to stay listed so
// they can be removed.
func configuredBlockedBands() (denied map[string]map[string]bool, avail map[string]bool) {
	denied, avail = blockedBands()
	lifted, _ := loadLifted()
	if len(lifted.Wifi) == 0 {
		return denied, avail
	}
	out, ok := uciShowCached("wireless")
	if !ok {
		return denied, avail
	}
	sections := parseUCIShow(out, "wireless")
	for _, b := range lifted.Wifi {
		band := sections[sections[b.Section].Option("device")].Option("band")
		if band == "" {
			continue
		}
		mac := strings.ToLower(b.MAC)
		if denied[mac] == nil {
			denied[mac] = map[string]bool{}
		}
		denied[mac][band] = true
	}
	return denied, avail
}

// SuspendRestrictions writes the marker and lifts everything in scope. It can
// be repeated: a second run only reports what the first one could not do.
func SuspendRestrictions() []RestrictionItem {
	var items []RestrictionItem
	// The marker goes first and without the lock: from here on a scheduler
	// tick applies nothing, whatever happens below.
	if err := writeSuspendMarker(); err != nil {
		items = append(items, RestrictionItem{Kind: "state", Target: suspendMarkerPath, Status: "failed",
			Detail: "restrictions will come back on their own: " + err.Error()})
	}
	release, ok := lockRestrictions(syscall.LOCK_EX)
	defer release()
	if !ok {
		items = append(items, RestrictionItem{Kind: "state", Target: suspendLockPath, Status: "failed",
			Detail: "another change was still being applied: run this again"})
	}
	invalidateClients()
	defer invalidateClients()
	for _, step := range []func() []RestrictionItem{
		liftBlocks, liftParental, liftQuota, liftClientLimits, liftPortRates, liftMACACL,
	} {
		items = append(items, step()...)
	}
	return items
}

func writeSuspendMarker() error {
	if err := os.MkdirAll(filepath.Dir(suspendMarkerPath), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(suspendMarkerPath, os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	// Synced: it has to survive the power cut that may follow.
	return errors.Join(f.Sync(), f.Close())
}

// ResumeRestrictions applies the saved configuration and removes the marker.
// The marker goes even when something failed: keeping it would hold back the
// restrictions that did come back, and running resume again retries the rest.
func ResumeRestrictions() []RestrictionItem {
	release, ok := lockRestrictions(syscall.LOCK_EX)
	defer release()
	if !ok {
		return []RestrictionItem{{Kind: "state", Target: suspendLockPath, Status: "failed",
			Detail: "another change was still being applied: run this again"}}
	}
	invalidateClients()
	defer invalidateClients()
	var items []RestrictionItem
	for _, step := range []func() []RestrictionItem{
		restoreBlocks, restoreParental, restoreQuota, restoreClientLimits, restorePortRates, restoreMACACL,
	} {
		items = append(items, step()...)
	}
	if err := os.Remove(suspendMarkerPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		items = append(items, RestrictionItem{Kind: "state", Target: suspendMarkerPath, Status: "failed", Detail: err.Error()})
	}
	return items
}

// EnforceSuspension lifts again whatever came back while the restrictions are
// suspended: a boot service of an older version, a restored configuration.
// Without a marker it does nothing.
func EnforceSuspension() {
	if !RestrictionsSuspended() {
		return
	}
	log.Printf("netgrip: client restrictions are suspended (netgrip resume puts them back)")
	for _, i := range SuspendRestrictions() {
		if i.Status == "failed" {
			log.Printf("netgrip: suspended restrictions: %s %s: %s", i.Kind, i.Target, i.Detail)
		}
	}
}

// item reports one step: done when err is nil, failed otherwise.
func item(kind, target, done string, err error) RestrictionItem {
	if err != nil {
		return RestrictionItem{Kind: kind, Target: target, Status: "failed", Detail: err.Error()}
	}
	return RestrictionItem{Kind: kind, Target: target, Status: done}
}

func blockKind(parental bool) string {
	if parental {
		return "parental"
	}
	return "client_block"
}

// --- Client blocks and the parental blocks applied through uci ---

func liftBlocks() []RestrictionItem {
	blocksMu.Lock()
	defer blocksMu.Unlock()
	lifted, err := loadLifted()
	if err != nil {
		// Overwriting it would lose the blocks a previous run lifted.
		return []RestrictionItem{item("client_block", liftedBlocksPath, "", err)}
	}
	return append(liftWifiBlocks(&lifted), liftCableBlocks(&lifted)...)
}

func liftWifiBlocks(lifted *liftedBlocks) []RestrictionItem {
	owned, parental := loadWifiBlocks(), loadParentalLedger()
	show, err := uciExec("show", "wireless")
	if err != nil {
		if len(owned) == 0 && len(parental) == 0 {
			return nil // no radios on this router
		}
		return []RestrictionItem{item("client_block", "wireless", "", err)}
	}
	sections := parseUCIShow(string(show), "wireless")
	var ops []executor.Op
	var done, kept []RestrictionItem
	var radios []string
	seen := map[string]bool{}
	for _, name := range ownWifiSections(string(show)) {
		sec := sections[name]
		if sec.Option("macfilter") != "deny" {
			continue
		}
		for _, raw := range strings.Fields(strings.Join(sec.Options["maclist"], " ")) {
			mac := strings.ToLower(raw)
			target := mac + " (wifi, " + name + ")"
			if !parental[mac] && !ownsWifiBlock(owned, name, mac) {
				kept = append(kept, RestrictionItem{Kind: "client_block", Target: target, Status: "kept",
					Detail: "no record that NetGrip made this block"})
				continue
			}
			lifted.addWifi(wifiBlock{Section: name, MAC: raw})
			ops = append(ops, executor.Op{Kind: "uci_del_list", Args: []string{"wireless." + name + ".maclist", raw}})
			done = append(done, RestrictionItem{Kind: blockKind(parental[mac]), Target: target, Status: "lifted"})
			if r := sec.Option("device"); r != "" && !seen[r] {
				seen[r] = true
				radios = append(radios, r)
			}
		}
	}
	if len(ops) == 0 {
		return kept
	}
	// Written before the change: a power cut in between costs nothing, the
	// other way round it would lose the blocks.
	err = saveLifted(*lifted)
	if err == nil {
		err = applyWifiBlocks(ops, radios)
	}
	return append(withError(done, err), kept...)
}

func applyWifiBlocks(ops []executor.Op, radios []string) error {
	snap, err := executor.Snapshot("wireless")
	if err != nil {
		return err
	}
	ops = append(ops, executor.Op{Kind: "uci_commit", Args: []string{"wireless"}})
	for _, r := range radios {
		ops = append(ops, executor.Op{Kind: "wifi_reconf", Args: []string{r}})
	}
	if err := execOps(ops, nil); err != nil {
		rbErr := executor.Restore("wireless", snap)
		return errors.Join(err, rbErr, execRun(executor.Op{Kind: "wifi_reconf", Args: []string{}}))
	}
	return nil
}

func applyCableBlocks(ops []executor.Op) error {
	snap, err := executor.Snapshot("firewall")
	if err != nil {
		return err
	}
	ops = append(ops, executor.Op{Kind: "uci_commit", Args: []string{"firewall"}})
	reload := executor.Op{Kind: "initd", Args: []string{"firewall", "reload"}}
	if serviceEnabledFn("firewall") {
		ops = append(ops, reload)
	}
	if err := execOps(ops, nil); err != nil {
		rbErr := executor.Restore("firewall", snap)
		if serviceEnabledFn("firewall") {
			rbErr = errors.Join(rbErr, execRun(reload))
		}
		return errors.Join(err, rbErr)
	}
	return nil
}

// withError turns a batch that was applied as one into failed items.
func withError(items []RestrictionItem, err error) []RestrictionItem {
	if err == nil {
		return items
	}
	for i := range items {
		items[i].Status, items[i].Detail = "failed", err.Error()
	}
	return items
}

func liftCableBlocks(lifted *liftedBlocks) []RestrictionItem {
	show, err := uciExec("show", "firewall")
	if err != nil {
		return nil // no firewall config: nothing of ours can be in it
	}
	sections := parseUCIShow(string(show), "firewall")
	var names []string
	for name, sec := range sections {
		ours := strings.HasPrefix(name, "netgrip_block_") || strings.HasPrefix(name, "netgrip_parental_")
		if ours && sec.Option("enabled") != "0" {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return nil
	}
	sort.Strings(names)
	var ops []executor.Op
	var done []RestrictionItem
	for _, name := range names {
		lifted.addCable(name)
		ops = append(ops, executor.Op{Kind: "uci_set", Args: []string{"firewall." + name + ".enabled", "0"}})
		done = append(done, cableItem(name, sections[name], "lifted"))
	}
	err = saveLifted(*lifted)
	if err == nil {
		err = applyCableBlocks(ops)
	}
	return withError(done, err)
}

func cableItem(name string, sec uciSection, status string) RestrictionItem {
	return RestrictionItem{
		Kind:   blockKind(strings.HasPrefix(name, "netgrip_parental_")),
		Target: strings.ToLower(sec.Option("src_mac")) + " (firewall." + name + ")",
		Status: status,
	}
}

func restoreBlocks() []RestrictionItem {
	blocksMu.Lock()
	defer blocksMu.Unlock()
	lifted, err := loadLifted()
	if err != nil {
		return []RestrictionItem{item("client_block", liftedBlocksPath, "", err)}
	}
	items := append(restoreWifiBlocks(&lifted), restoreCableBlocks(&lifted)...)
	// What is left in it is what failed, for the next run.
	if err := saveLifted(lifted); err != nil {
		items = append(items, item("client_block", liftedBlocksPath, "", err))
	}
	return items
}

func restoreWifiBlocks(lifted *liftedBlocks) []RestrictionItem {
	if len(lifted.Wifi) == 0 {
		return nil
	}
	show, err := uciExec("show", "wireless")
	if err != nil {
		return []RestrictionItem{item("client_block", "wireless", "", err)}
	}
	sections := parseUCIShow(string(show), "wireless")
	parental := loadParentalLedger()
	var ops []executor.Op
	var done, kept []RestrictionItem
	var radios []string
	seen, deny := map[string]bool{}, map[string]bool{}
	for _, b := range lifted.Wifi {
		mac := strings.ToLower(b.MAC)
		it := RestrictionItem{Kind: blockKind(parental[mac]), Target: mac + " (wifi, " + b.Section + ")", Status: "restored"}
		sec, ok := sections[b.Section]
		if !ok || sec.Option("macfilter") == "allow" {
			it.Status, it.Detail = "kept", "that network is gone"
			if ok {
				// Adding it to an allow list would let the client in.
				it.Detail = "that network now has an allow list"
			}
			kept = append(kept, it)
			continue
		}
		done = append(done, it)
		present := false
		for _, m := range strings.Fields(strings.Join(sec.Options["maclist"], " ")) {
			present = present || strings.EqualFold(m, mac)
		}
		if sec.Option("macfilter") != "deny" && !deny[b.Section] {
			deny[b.Section] = true
			ops = append(ops, executor.Op{Kind: "uci_set", Args: []string{"wireless." + b.Section + ".macfilter", "deny"}})
		} else if present {
			continue
		}
		if !present {
			ops = append(ops, executor.Op{Kind: "uci_add_list", Args: []string{"wireless." + b.Section + ".maclist", b.MAC}})
		}
		if r := sec.Option("device"); r != "" && !seen[r] {
			seen[r] = true
			radios = append(radios, r)
		}
	}
	if len(ops) > 0 {
		err = applyWifiBlocks(ops, radios)
	}
	if err == nil {
		lifted.Wifi = nil
	}
	return append(withError(done, err), kept...)
}

func restoreCableBlocks(lifted *liftedBlocks) []RestrictionItem {
	if len(lifted.Cable) == 0 {
		return nil
	}
	show, err := uciExec("show", "firewall")
	if err != nil {
		return []RestrictionItem{item("client_block", "firewall", "", err)}
	}
	sections := parseUCIShow(string(show), "firewall")
	var ops []executor.Op
	var done []RestrictionItem
	for _, name := range lifted.Cable {
		// A section that is gone was unblocked in the meantime.
		if sec, ok := sections[name]; ok && sec.Option("enabled") == "0" {
			ops = append(ops, executor.Op{Kind: "uci_delete", Args: []string{"firewall." + name + ".enabled"}})
			done = append(done, cableItem(name, sec, "restored"))
		}
	}
	if len(ops) > 0 {
		err = applyCableBlocks(ops)
	}
	if err == nil {
		lifted.Cable = nil
	}
	return withError(done, err)
}

// --- nftables: parental schedules, quotas and the MAC access list ---

// liftNftTable deletes one of our tables. No table, or no nft, is nothing to do.
func liftNftTable(kind, family, table string) []RestrictionItem {
	if _, err := exec.LookPath("nft"); err != nil {
		return nil
	}
	target := "nft table " + family + " " + table
	if out, err := deadlineCombined(deadlineAction, "nft", "list", "table", family, table); err != nil {
		if strings.Contains(string(out), "No such file or directory") {
			return nil
		}
		return []RestrictionItem{item(kind, target, "", fmt.Errorf("%w (%s)", err, strings.TrimSpace(string(out))))}
	}
	out, err := deadlineCombined(deadlineAction, "nft", "delete", "table", family, table)
	if err != nil {
		err = fmt.Errorf("%w (%s)", err, strings.TrimSpace(string(out)))
	}
	return []RestrictionItem{item(kind, target, "lifted", err)}
}

func liftParental() []RestrictionItem {
	items := liftNftTable("parental", "inet", parentalNftTable)
	// The generated file goes too: the netgrip-parental boot service loads it
	// without asking anybody, and a missing file is what makes the resume
	// write and load it again.
	if err := os.Remove(parentalNftPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		items = append(items, item("parental", parentalNftPath, "", err))
	}
	return items
}

func restoreParental() []RestrictionItem {
	rules := loadParentalRules()
	err := syncParentalNft(parentalRuleList(rules))
	now, _ := routerLocalNow()
	// Also the clients whose rule was deleted during the suspension: their
	// block has just come back with the others.
	macs := map[string]bool{}
	for mac := range rules {
		macs[mac] = true
	}
	for mac := range loadParentalLedger() {
		macs[mac] = true
	}
	for mac := range cableParentalSet() {
		macs[mac] = true
	}
	for mac := range macs {
		r, ok := rules[mac]
		block := ok && !parentalIsScheduled(r) && parentalBlocksAt(now, r)
		err = errors.Join(err, reconcileParentalNow(mac, block))
	}
	if err == nil && len(rules) == 0 {
		return nil
	}
	return []RestrictionItem{item("parental", strconv.Itoa(len(rules))+" rules", "restored", err)}
}

func liftQuota() []RestrictionItem {
	quotaMu.Lock()
	defer quotaMu.Unlock()
	// The traffic since the last tick is only in the table that is going.
	if quotas := loadQuotaConfig(); len(quotas) > 0 {
		state := loadQuotaState()
		if changed, err := foldQuotaCounters(quotas, state); err == nil && changed {
			_ = saveQuotaState(state)
		}
	}
	return liftNftTable("quota", "inet", quotaTable)
}

func restoreQuota() []RestrictionItem {
	quotaMu.Lock()
	defer quotaMu.Unlock()
	quotas := loadQuotaConfig()
	if len(quotas) == 0 {
		return nil
	}
	return []RestrictionItem{item("quota", strconv.Itoa(len(quotas))+" clients", "restored",
		rebuildQuotaTable(quotas, loadQuotaState()))}
}

func liftMACACL() []RestrictionItem {
	return liftNftTable("mac_acl", "bridge", "netgrip_acl")
}

func restoreMACACL() []RestrictionItem {
	acls := loadMACACLs()
	if len(acls) == 0 {
		return nil
	}
	return []RestrictionItem{item("mac_acl", strconv.Itoa(len(acls))+" ports", "restored", applyMACACLRulesFn(acls))}
}

// --- tc: per-client limits and per-port rates ---

// tcDelete runs a tc delete and keeps its message in the error.
func tcDelete(args ...string) error {
	out, err := tcRun(args...)
	if err != nil {
		return fmt.Errorf("tc %s: %w (%s)", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

// ourClientLimitRoot recognises the htb clientLimitOps installs, by its handle
// and its default class (9999 is read as hex by tc, and printed so by the
// recent ones). Any other root, an SQM for instance, is not ours.
func ourClientLimitRoot(show string) bool {
	for _, line := range strings.Split(show, "\n") {
		f := strings.Fields(line)
		if len(f) < 4 || f[0] != "qdisc" || f[1] != "htb" || f[2] != "1:" || f[3] != "root" {
			continue
		}
		for i := range f[:len(f)-1] {
			if f[i] == "default" && strings.TrimPrefix(f[i+1], "0x") == "9999" {
				return true
			}
		}
	}
	return false
}

// tcPrefs lists the priorities in a `tc filter show`.
func tcPrefs(show string) map[int]bool {
	prefs := map[int]bool{}
	f := strings.Fields(show)
	for i := 0; i+1 < len(f); i++ {
		if f[i] == "pref" {
			if n, err := strconv.Atoi(f[i+1]); err == nil {
				prefs[n] = true
			}
		}
	}
	return prefs
}

func liftClientLimits() []RestrictionItem {
	if !tcReady() {
		return nil // nothing can be shaped without tc
	}
	bridge := lanBridgeFn()
	show, err := tcRun("qdisc", "show", "dev", bridge)
	if err != nil {
		if len(loadClientLimits()) == 0 {
			return nil
		}
		return []RestrictionItem{item("client_limit", bridge, "",
			fmt.Errorf("%w (%s)", err, strings.TrimSpace(string(show))))}
	}
	var items []RestrictionItem
	if ourClientLimitRoot(string(show)) {
		items = append(items, item("client_limit", bridge+" download", "lifted",
			tcDelete("qdisc", "del", "dev", bridge, "root")))
	}
	ups := 0
	for _, l := range loadClientLimits() {
		if l.Up > 0 && l.IP != "" {
			ups++
		}
	}
	if ups == 0 || !strings.Contains(string(show), "qdisc ingress ffff:") {
		return items
	}
	// Ours are the priorities clientLimitOps hands out, from 20 up. The qdisc
	// goes only when nobody else has a filter in it.
	filters, err := tcRun("filter", "show", "dev", bridge, "parent", "ffff:")
	if err != nil {
		return append(items, item("client_limit", bridge+" upload", "", err))
	}
	prefs := tcPrefs(string(filters))
	found := false
	for prio := prioClientUp; prio < prioClientUp+ups; prio++ {
		if !prefs[prio] {
			continue
		}
		found = true
		delete(prefs, prio)
		err = errors.Join(err, tcDelete("filter", "del", "dev", bridge, "parent", "ffff:", "prio", strconv.Itoa(prio)))
	}
	if !found {
		return items
	}
	if err == nil && len(prefs) == 0 {
		err = tcDelete("qdisc", "del", "dev", bridge, "ingress")
	}
	return append(items, item("client_limit", bridge+" upload", "lifted", err))
}

func restoreClientLimits() []RestrictionItem {
	limits := loadClientLimits()
	if len(limits) == 0 {
		return nil
	}
	var err error
	if !tcReady() {
		err = errors.New("tc is not installed")
	} else if failed := runClientLimitOps(lanBridgeFn(), limits); failed > 0 {
		err = fmt.Errorf("%d tc commands failed", failed)
	}
	return []RestrictionItem{item("client_limit", strconv.Itoa(len(limits))+" clients", "restored", err)}
}

func sortedRatePorts(configs map[string]ratePortConfig) []string {
	ports := make([]string, 0, len(configs))
	for p := range configs {
		ports = append(ports, p)
	}
	sort.Strings(ports)
	return ports
}

func liftPortRates() []RestrictionItem {
	configs := loadRateConfigs()
	if len(configs) == 0 || !tcReady() {
		return nil
	}
	var items []RestrictionItem
	for _, port := range sortedRatePorts(configs) {
		cfg := configs[port]
		show, err := tcRun("qdisc", "show", "dev", port)
		if err != nil {
			if strings.Contains(string(show), "Cannot find device") {
				continue
			}
			items = append(items, item("port_rate", port, "", fmt.Errorf("%w (%s)", err, strings.TrimSpace(string(show)))))
			continue
		}
		found := false
		if cfg.ingress > 0 && tcPrefs(tcFilterShow(port, "ingress"))[prioRateIngress] {
			found = true
			err = tcDelete("filter", "del", "dev", port, "ingress", "prio", strconv.Itoa(prioRateIngress))
		}
		if cfg.egress > 0 && rootQdiscKind(string(show)) == "tbf" {
			found = true
			err = errors.Join(err, tcDelete("qdisc", "del", "dev", port, "root"))
		}
		if found {
			items = append(items, item("port_rate", port, "lifted", err))
		}
	}
	return items
}

func restorePortRates() []RestrictionItem {
	configs := loadRateConfigs()
	var items []RestrictionItem
	for _, port := range sortedRatePorts(configs) {
		var err error
		if !tcReady() {
			err = errors.New("tc is not installed")
		} else {
			err = applyRatePort(port, configs[port].ingress, configs[port].egress)
		}
		items = append(items, item("port_rate", port, "restored", err))
	}
	return items
}
