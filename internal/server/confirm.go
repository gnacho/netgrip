package server

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"sort"
	"time"

	"github.com/gnacho/netgrip/internal/executor"
	"github.com/gnacho/netgrip/internal/modules"
)

// confirmTimeout is how long a connectivity-risky apply stays pending before
// the router auto-reverts. It must stay strictly longer than the UI countdown
// so a last-second "Keep" reaches the server before the timer fires.
//
// Matches LuCI's own uci.apply() rollback window (30s, documented default in
// luci.model.uci): an operator who knows OpenWrt's usual window should not
// have to learn a second number for this panel. Verified 13-Dic-2026 against
// https://openwrt.github.io/luci/api/modules/luci.model.uci.html ("The
// current default timeout is 30s").
const confirmTimeout = 30 * time.Second

// confirmEntry is a single pending apply-rollback window. The revert closure
// restores the pre-change UCI state; it is captured so tests can inject a
// no-op and assert on timer/keep/revert behaviour without a real uci binary.
type confirmEntry struct {
	id      string
	revert  func() error
	expires time.Time
}

func newConfirmID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// armConfirm registers a pending confirm and schedules its auto-revert.
// Single-flight: if another confirm is already in flight, it is finalised as
// kept (the user just triggered a further change, so they are still connected)
// before the new one takes over.
func (s *Server) armConfirm(revert func() error, timeout time.Duration) (id string, expires time.Time) {
	s.confirmMu.Lock()
	s.confirm = nil // single-flight: drop any in-flight confirm without reverting
	id = newConfirmID()
	expires = time.Now().Add(timeout)
	s.confirm = &confirmEntry{id: id, revert: revert, expires: expires}
	s.confirmMu.Unlock()

	// The marker of the window being displaced goes too: its watchdog stops
	// as soon as it stops finding its own id there, and armConfirmSnapshots
	// writes the new one right after.
	removeApplyPending()

	time.AfterFunc(timeout, func() { s.expireConfirm(id) })
	return id, expires
}

// armConfirmSnapshots is armConfirm for the real callers, which all revert by
// restoring UCI snapshots. Taking the snapshots instead of a closure is what
// lets the window be written to flash and watched by a detached script, so it
// outlives the process that armed it (#1325).
func (s *Server) armConfirmSnapshots(snapshots map[string]string, reloads []string, timeout time.Duration) (string, time.Time) {
	id, expires := s.armConfirm(func() error {
		return revertSnapshots(snapshots, reloads)
	}, timeout)
	persistApplyPending(id, expires, snapshots, reloads)
	return id, expires
}

// expireConfirm reverts the pending confirm when its timer fires, unless it
// was already kept/reverted (id no longer matches) in the meantime.
func (s *Server) expireConfirm(id string) {
	s.confirmMu.Lock()
	e := s.confirm
	if e == nil || e.id != id {
		s.confirmMu.Unlock()
		return
	}
	s.confirm = nil
	rev := e.revert
	s.confirmMu.Unlock()
	removeApplyPending()
	if rev != nil {
		// Nobody is waiting on this call: a silent failure here means the
		// router stays in the state the window was supposed to undo.
		if err := rev(); err != nil {
			log.Printf("netgrip: confirm %s expired, auto-revert FAILED: %v", id, err)
		} else {
			log.Printf("netgrip: confirm %s expired, change reverted", id)
		}
	}
}

// keepConfirm cancels the pending confirm, keeping the applied changes.
func (s *Server) keepConfirm(id string) bool {
	s.confirmMu.Lock()
	defer s.confirmMu.Unlock()
	if s.confirm == nil || s.confirm.id != id {
		return false
	}
	s.confirm = nil
	// Also stops the detached watchdog: it exits as soon as the marker with
	// its id is gone, so "Keep" holds even if the panel dies right after.
	removeApplyPending()
	return true
}

// revertConfirm immediately reverts the pending confirm.
func (s *Server) revertConfirm(id string) bool {
	s.confirmMu.Lock()
	e := s.confirm
	if e == nil || e.id != id {
		s.confirmMu.Unlock()
		return false
	}
	s.confirm = nil
	rev := e.revert
	s.confirmMu.Unlock()
	removeApplyPending()
	if rev != nil {
		if err := rev(); err != nil {
			log.Printf("netgrip: confirm %s revert requested, revert FAILED: %v", id, err)
		}
	}
	return true
}

// confirmStatus reports the currently pending confirm, if any.
func (s *Server) confirmStatus() (id string, expires time.Time, ok bool) {
	s.confirmMu.Lock()
	defer s.confirmMu.Unlock()
	if s.confirm == nil {
		return "", time.Time{}, false
	}
	return s.confirm.id, s.confirm.expires, true
}

// snapshotConfigs exports the given UCI configs so they can be restored on
// revert. Best effort: a missing config (e.g. no wireless on a switch) is
// simply skipped.
func snapshotConfigs(configs ...string) map[string]string {
	out := map[string]string{}
	for _, c := range configs {
		if v, err := executor.Snapshot(c); err == nil {
			out[c] = v
		}
	}
	return out
}

// captureRiskySnapshots exports the UCI configs a LAN change can touch.
func captureRiskySnapshots() map[string]string {
	return snapshotConfigs("network", "wireless")
}

// restoreOrder is the order configs are put back in: the network first,
// then what hangs from it. Configs not listed go after, alphabetically.
var restoreOrder = []string{"network", "wireless", "firewall", "dhcp"}

// reloadFor maps a config (or a reload name callers pass, which is usually
// the config name) to the op that makes the running stack pick it up.
//
// "wireless" has no init script on OpenWrt: the radios are netifd's and are
// reloaded with `wifi reload`. Passing it to initd ran a script that does
// not exist, so a Wi-Fi revert restored the file and left the radio on the
// new SSID/key - exactly the lockout the window is there to undo.
// "dhcp" is served by dnsmasq (and odhcpd, which follows procd triggers).
func reloadFor(name string) executor.Op {
	switch name {
	case "wireless":
		return executor.Op{Kind: "wifi_reload"}
	case "dhcp":
		return executor.Op{Kind: "initd", Args: []string{"dnsmasq", "reload"}}
	default:
		return executor.Op{Kind: "initd", Args: []string{name, "reload"}}
	}
}

// orderedConfigs returns the keys of snapshots in restoreOrder.
func orderedConfigs(snapshots map[string]string) []string {
	rank := map[string]int{}
	for i, c := range restoreOrder {
		rank[c] = i + 1
	}
	out := make([]string, 0, len(snapshots))
	for c := range snapshots {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool {
		ri, rj := rank[out[i]], rank[out[j]]
		switch {
		case ri != 0 && rj != 0:
			return ri < rj
		case ri != 0:
			return true
		case rj != 0:
			return false
		}
		return out[i] < out[j]
	})
	return out
}

// revertSnapshots restores the captured configs and reloads what they feed,
// so the restored state takes effect on the running stack.
//
// It never stops at the first failure: a revert that put network back and
// gave up before wireless or firewall leaves a mix no one asked for. Every
// config is attempted, every service it touched is reloaded (the explicit
// reloads plus the ones implied by the restored configs), and all errors
// are reported together.
func revertSnapshots(snapshots map[string]string, reloads []string) error {
	var errs []error
	names := []string{}
	seen := map[string]bool{}
	add := func(n string) {
		if n != "" && !seen[n] {
			seen[n] = true
			names = append(names, n)
		}
	}
	for _, config := range orderedConfigs(snapshots) {
		if err := executor.Restore(config, snapshots[config]); err != nil {
			errs = append(errs, err)
		}
		switch config {
		case "network", "wireless", "firewall", "dhcp":
			add(config)
		}
	}
	for _, r := range reloads {
		add(r)
	}
	for _, n := range orderedNames(names) {
		if err := executor.Run(reloadFor(n)); err != nil {
			errs = append(errs, fmt.Errorf("reload %s: %w", n, err))
		}
	}
	return errors.Join(errs...)
}

// orderedNames sorts reload names with the same precedence as configs.
func orderedNames(names []string) []string {
	m := make(map[string]string, len(names))
	for _, n := range names {
		m[n] = ""
	}
	return orderedConfigs(m)
}

// finishRiskyApply writes a module result, arming a confirm timer when the
// apply succeeded and the request asked for one. Connectivity-risky handlers
// (LAN, WAN, WiFi, firewall) route through it so their revert shares the same
// single-flight window as the LAN change (#557).
//
// It is also the single place every risky apply passes through, so it is
// where the change journal records what was overwritten (#1223): the entry
// exists for the user to undo, and undo goes back through this same window.
func (s *Server) finishRiskyApply(w http.ResponseWriter, probe any, rolledBack bool, err error, confirm bool, snapshots map[string]string, reloads []string) {
	if err != nil {
		writeModuleResult(w, probe, rolledBack, err)
		return
	}
	// A change that rolled itself back left nothing to undo.
	if !rolledBack {
		modules.RecordChange(snapshots, reloads)
	}
	if confirm {
		id, expires := s.armConfirmSnapshots(snapshots, reloads, confirmTimeout)
		writeJSON(w, map[string]any{
			"state":       probe,
			"rolled_back": rolledBack,
			"status":      "applied",
			"confirm":     map[string]any{"id": id, "expires": expires.Unix()},
		})
		return
	}
	writeModuleResult(w, probe, rolledBack, nil)
}

// ---- HTTP handlers ----

func (s *Server) handleConfirmStatus(w http.ResponseWriter, _ *http.Request) {
	id, expires, ok := s.confirmStatus()
	if !ok {
		writeJSON(w, map[string]any{"pending": false})
		return
	}
	writeJSON(w, map[string]any{
		"pending": true,
		"id":      id,
		"expires": expires.Unix(),
	})
}

func (s *Server) handleConfirmKeep(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.ID == "" {
		writeError(w, http.StatusBadRequest, "confirm id required")
		return
	}
	if !s.keepConfirm(req.ID) {
		writeError(w, http.StatusNotFound, "no pending confirm")
		return
	}
	writeJSON(w, map[string]string{"status": "kept"})
}

func (s *Server) handleConfirmRevert(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.ID == "" {
		writeError(w, http.StatusBadRequest, "confirm id required")
		return
	}
	if !s.revertConfirm(req.ID) {
		writeError(w, http.StatusNotFound, "no pending confirm")
		return
	}
	writeJSON(w, map[string]string{"status": "reverted"})
}
