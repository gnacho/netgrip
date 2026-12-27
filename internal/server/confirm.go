package server

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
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

// addressConfirmTimeout is the window for a change that moves the panel's own
// address. 30 s is the right number for a change the operator can confirm
// from the page they are already on; it is the wrong number for this one,
// where they have to reach a different address, possibly renew a DHCP lease
// and log in again, because the session cookie is bound to the host the
// browser used and does not travel to the new one. In practice the timer
// always won and the change was always reverted, which made the feature
// unusable for the case it was built for (#1328).
const addressConfirmTimeout = 2 * time.Minute

// fleetConfirmTimeout is the window of this node during a fleet-wide change.
// The panel closes it itself when the members are done, and a member may take
// its 40 s to answer.
const fleetConfirmTimeout = 2 * time.Minute

// confirmEntry is a single pending apply-rollback window. The revert closure
// restores the pre-change UCI state; it is captured so tests can inject a
// no-op and assert on timer/keep/revert behaviour without a real uci binary.
// snapshots and reloads are what that closure restores, kept alongside it so
// a window that displaces this one can carry them forward (#1326).
type confirmEntry struct {
	id        string
	revert    func() error
	expires   time.Time
	snapshots map[string]string
	reloads   []string
	// reachAt is the address the change moved the panel to, when it moved it.
	// An authenticated request arriving there answers the only question the
	// window asks - can you still reach the router - so it keeps the change
	// without anybody having to press anything (#1328).
	reachAt string
}

// applyGateWait is how long a second risky apply waits for the first to
// finish before being refused. Long enough for a normal apply, which ends in
// a connectivity probe, and short enough that a caller is not left hanging.
// A var so a test can shorten the wait instead of sleeping through it.
var applyGateWait = 20 * time.Second

// oneApplyAtATime serialises the handlers that snapshot, write and arm a
// confirm window. Those three steps were not atomic: confirmMu only ever
// guarded the entry itself, so two risky applies could interleave and end up
// with snapshots describing a state the router was never in (#1326).
//
// A channel of one rather than a mutex, because a caller that cannot get in
// has to be told so instead of queueing silently behind an apply whose length
// nobody knows. Keep and revert deliberately stay outside the gate: an
// operator confirming must not be made to wait on an apply, or the window
// could expire while their click sits in a queue.
func (s *Server) oneApplyAtATime(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.takeApplyGate(w, r) {
			return
		}
		defer s.releaseApplyGate()
		next(w, r)
	}
}

// takeApplyGate waits for the gate and answers the caller when it cannot be
// had. Only for a handler whose work outlives its answer, which has to hold
// the gate past its own return; the rest go through oneApplyAtATime.
func (s *Server) takeApplyGate(w http.ResponseWriter, r *http.Request) bool {
	if s.applyGate == nil { // a Server built without New, as some tests do
		return true
	}
	// net/http only notices that the caller hung up once the body has been
	// read, so it is read before the wait and not by the handler after it.
	bufferBody(r)
	select {
	case s.applyGate <- struct{}{}:
		// Both can be ready at once, and select picks either.
		if r.Context().Err() != nil {
			s.releaseApplyGate()
			return false
		}
		return true
	case <-r.Context().Done():
		return false
	case <-time.After(applyGateWait):
		writeError(w, http.StatusConflict,
			"another change is being applied, try again in a moment")
		return false
	}
}

// maxBufferedBody covers every settings request. A longer body is left for the
// handler to read, as before.
const maxBufferedBody = 1 << 20

// bufferBody reads the body into memory and leaves the request readable. An
// error is kept by the body, which gives it again to the handler.
func bufferBody(r *http.Request) {
	if r.Body == nil || r.Body == http.NoBody {
		return
	}
	body := r.Body
	head, _ := io.ReadAll(io.LimitReader(body, maxBufferedBody+1))
	r.Body = struct {
		io.Reader
		io.Closer
	}{io.MultiReader(bytes.NewReader(head), body), body}
}

func (s *Server) releaseApplyGate() {
	if s.applyGate != nil {
		<-s.applyGate
	}
}

func newConfirmID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// armConfirm registers a pending confirm and schedules its auto-revert.
// Only the closure form, which the tests use; the real callers go through
// armConfirmSnapshots.
func (s *Server) armConfirm(revert func() error, timeout time.Duration) (id string, expires time.Time) {
	id, expires, _, _ = s.armConfirmEntry(revert, nil, nil, timeout)
	return id, expires
}

// armConfirmSnapshots is armConfirm for the real callers, which all revert by
// restoring UCI snapshots. Taking the snapshots instead of a closure is what
// lets the window be written to flash and watched by a detached script, so it
// outlives the process that armed it (#1325).
func (s *Server) armConfirmSnapshots(snapshots map[string]string, reloads []string, timeout time.Duration) (string, time.Time) {
	id, expires, eff, effReloads := s.armConfirmEntry(nil, snapshots, reloads, timeout)
	persistApplyPending(id, expires, eff, effReloads, "")
	return id, expires
}

// armConfirmReachable is armConfirmSnapshots for a change that moves the
// panel's own address: reachAt is where the operator has to end up, and
// getting there is what confirms it.
func (s *Server) armConfirmReachable(snapshots map[string]string, reloads []string, timeout time.Duration, reachAt string) (string, time.Time) {
	id, expires, eff, effReloads := s.armConfirmEntry(nil, snapshots, reloads, timeout)
	// The marker goes first: a request reaching the new address confirms the
	// change and removes the marker, so it must not be able to do that before
	// there is one, or the watchdog would revert a confirmed change (#1597).
	// If it cannot be written, reachAt is published all the same: the window
	// still works, it just does not survive a restart.
	persistApplyPending(id, expires, eff, effReloads, reachAt)
	s.confirmMu.Lock()
	if s.confirm != nil && s.confirm.id == id {
		s.confirm.reachAt = reachAt
	}
	s.confirmMu.Unlock()
	if reachAt == "" {
		return id, expires
	}
	log.Printf("netgrip: confirm %s will keep itself if %s answers an authenticated request", id, reachAt)
	return id, expires
}

// keepIfReached keeps the pending window when an authenticated request shows
// up on the address the change moved the panel to.
//
// This is the whole fix for #1328 and it needs no token: only somebody with
// the router's password gets this far, and if the change had broken the way
// in, nobody would. A request to the old address does not count - that one
// proves nothing about whether the change worked.
func (s *Server) keepIfReached(r *http.Request) {
	s.confirmMu.Lock()
	e := s.confirm
	if e == nil || e.reachAt == "" {
		s.confirmMu.Unlock()
		return
	}
	id, want := e.id, e.reachAt
	s.confirmMu.Unlock()

	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	if !strings.EqualFold(host, want) {
		return
	}
	if s.keepConfirm(id) {
		log.Printf("netgrip: confirm %s kept: an authenticated request reached the panel on %s", id, want)
	}
}

// armConfirmEntry installs the pending window and returns what it will
// actually restore, which is not always what was passed in: see
// chainedSnapshots.
func (s *Server) armConfirmEntry(revert func() error, snapshots map[string]string, reloads []string, timeout time.Duration) (string, time.Time, map[string]string, []string) {
	s.confirmMu.Lock()
	// Everything up to installing the new entry happens under the lock, so a
	// keep or an expire cannot slip between reading the window being
	// displaced and carrying its snapshots forward.
	if prev := s.confirm; prev != nil {
		switch {
		case len(prev.snapshots) > 0 && len(snapshots) > 0:
			snapshots, reloads = chainedSnapshots(prev, snapshots, reloads)
		case prev.revert != nil:
			// No snapshots to merge (the closure form). Run both, newest
			// first, so neither change is silently made permanent.
			older, newer := prev.revert, revert
			revert = func() error {
				err := newer()
				if e := older(); err == nil {
					err = e
				}
				return err
			}
		}
	}
	id := newConfirmID()
	expires := time.Now().Add(timeout)
	if len(snapshots) > 0 {
		eff, effReloads := snapshots, reloads
		revert = func() error { return revertSnapshots(eff, effReloads) }
	}
	s.confirm = &confirmEntry{
		id: id, revert: revert, expires: expires,
		snapshots: snapshots, reloads: reloads,
	}
	s.confirmMu.Unlock()

	// The marker of the window being displaced goes too: its watchdog stops
	// as soon as it stops finding its own id there, and armConfirmSnapshots
	// writes the new one right after.
	removeApplyPending()

	time.AfterFunc(timeout, func() { s.expireConfirm(id) })
	return id, expires, snapshots, reloads
}

// chainedSnapshots merges the window being displaced into the new one.
//
// The old code dropped the pending window and kept its change, reasoning that
// a second change proves the operator is still connected. It does not: the
// second POST can come from another tab, from a token or from NetPulse. And
// the second window's snapshots were taken *after* the first change was
// applied, so reverting them restored the state the first change had already
// produced - the first change became permanent with nobody confirming it,
// which is the one thing the window exists to prevent (#1326).
//
// So the older snapshot of a config wins, and reverting the chain goes back
// to before the first change. A chain of changes keeps pushing the deadline
// out; what it cannot do any more is lose the state it started from.
func chainedSnapshots(prev *confirmEntry, snapshots map[string]string, reloads []string) (map[string]string, []string) {
	merged := make(map[string]string, len(prev.snapshots)+len(snapshots))
	for config, blob := range snapshots {
		merged[config] = blob
	}
	for config, blob := range prev.snapshots {
		merged[config] = blob
	}
	seen := make(map[string]bool, len(reloads)+len(prev.reloads))
	out := make([]string, 0, len(reloads)+len(prev.reloads))
	for _, r := range append(append([]string{}, reloads...), prev.reloads...) {
		if !seen[r] {
			seen[r] = true
			out = append(out, r)
		}
	}
	sort.Strings(out)
	return merged, out
}

// expireConfirm reverts the pending confirm when its timer fires, unless it
// was already kept/reverted (id no longer matches) in the meantime.
//
// It waits for the change in progress, whose snapshots were taken with this
// one applied: going back under it would let a later revert of that change
// bring this one back. If that change arms a window, this one is part of it.
func (s *Server) expireConfirm(id string) {
	if s.applyGate != nil { // a Server built without New, as some tests do
		s.applyGate <- struct{}{}
		defer s.releaseApplyGate()
	}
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

// keepConfirm cancels the pending confirm, keeping the applied changes. Not
// past the deadline: the window may still be there because its expiry waits
// for another change, but the watchdog does not wait and may have reverted it.
func (s *Server) keepConfirm(id string) bool {
	s.confirmMu.Lock()
	defer s.confirmMu.Unlock()
	if s.confirm == nil || s.confirm.id != id || !time.Now().Before(s.confirm.expires) {
		return false
	}
	s.confirm = nil
	s.confirmKept = id
	// Also stops the detached watchdog: it exits as soon as the marker with
	// its id is gone, so "Keep" holds even if the panel dies right after.
	removeApplyPending()
	return true
}

// wasKept says whether id is the last window that ended in a keep: from
// another tab, by reaching the new address or by the WAN check. Keeping it
// again is not an error, and a 404 is left to mean that it was not kept.
func (s *Server) wasKept(id string) bool {
	s.confirmMu.Lock()
	defer s.confirmMu.Unlock()
	return id != "" && s.confirmKept == id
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
func snapshotConfigs(configs ...string) (map[string]string, error) {
	out := map[string]string{}
	for _, c := range configs {
		v, err := executor.Snapshot(c)
		if err == nil {
			out[c] = v
			continue
		}
		if configIsAbsent(c, err) {
			// Nothing to snapshot and nothing to restore: a switch has no
			// wireless, and a config that is not there cannot be the one the
			// change is about to rewrite.
			log.Printf("netgrip: snapshot skipped, config %s is not present", c)
			continue
		}
		// Measured on OpenWrt 25.12.5: a corrupt config answers "uci: Parse
		// error (...)" with the same exit status as a missing one, and the
		// old code could not tell them apart. Both were skipped, the apply
		// went ahead, and the window was armed over a snapshot that did not
		// contain the config about to be rewritten - so the auto-revert
		// restored nothing at all (#1327).
		return nil, fmt.Errorf("cannot snapshot %s, refusing to apply a change that could not be undone: %w", c, err)
	}
	return out, nil
}

// configIsAbsent tells a config that does not exist from one that could not be
// read. Two signals rather than one: uci answers "Entry not found" for a name
// it does not know (measured on 25.12.5, where a parse error says something
// else), and the file under /etc/config is the ground truth behind that
// answer, which does not depend on the wording of a message.
func configIsAbsent(config string, err error) bool {
	if _, statErr := os.Stat(filepath.Join(uciConfigDir, config)); os.IsNotExist(statErr) {
		return true
	}
	return strings.Contains(err.Error(), "Entry not found")
}

// uciConfigDir is where uci keeps the files it exports. A var so a test can
// have a config that exists and one that does not, which is the whole
// distinction being made here.
var uciConfigDir = "/etc/config"

// captureRiskySnapshots exports the UCI configs a LAN change can touch.
func captureRiskySnapshots() (map[string]string, error) {
	return snapshotConfigs("network", "wireless")
}

// snapshotOrFail is what the handlers use: it takes the snapshots a risky
// change will be undone with and answers the caller when they could not be
// taken, because applying first and finding out afterwards is how a change
// ends up with no way back.
//
// Note it is called unconditionally, not only when confirm is set. The
// snapshot is what the change journal records, so a change applied without a
// confirm window used to leave no entry and could not be undone from the
// history page either (#1327).
func (s *Server) snapshotOrFail(w http.ResponseWriter, configs ...string) (map[string]string, bool) {
	snapshots, err := snapshotConfigs(configs...)
	if err != nil {
		log.Printf("netgrip: %v", err)
		writeError(w, http.StatusInternalServerError, err.Error())
		return nil, false
	}
	return snapshots, true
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
	case "sqm", "usteer":
		// Neither init script re-reads its config on reload: their service
		// has to be restarted for a revert to take effect on the running
		// stack (#1356).
		return executor.Op{Kind: "initd", Args: []string{name, "restart"}}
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
	// An older firewall or wireless config brings its client blocks with it.
	modules.EnforceSuspension()
	if _, ok := snapshots["network"]; ok {
		modules.SyncMACACL() // the ports of the bridge may be others again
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
	s.finishRiskyApplyReachable(w, probe, rolledBack, err, confirm, snapshots, reloads, "", confirmTimeout)
}

// finishRiskyApplyReachable is finishRiskyApply for a change that moves the
// panel's address: reachAt is where the operator has to end up and timeout is
// how long they have to get there.
func (s *Server) finishRiskyApplyReachable(w http.ResponseWriter, probe any, rolledBack bool, err error, confirm bool, snapshots map[string]string, reloads []string, reachAt string, timeout time.Duration) {
	if err != nil {
		writeModuleResult(w, probe, rolledBack, err)
		return
	}
	// A change that rolled itself back left nothing to undo.
	change := modules.Change{}
	if !rolledBack {
		change = modules.RecordChange(snapshots, reloads)
	}
	if confirm {
		id, expires := s.armConfirmReachable(snapshots, reloads, timeout, reachAt)
		body := map[string]any{
			"state":       probe,
			"rolled_back": rolledBack,
			"status":      "applied",
			"confirm":     map[string]any{"id": id, "expires": expires.Unix()},
		}
		// The change id lets a fleet coordinator undo this node after its
		// confirm window was kept, if keeping another node fails (#1356).
		if change.ID != "" {
			body["change"] = change.ID
		}
		writeJSON(w, body)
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
		// Counted on the monotonic clock, so it holds when NTP sets the wall
		// clock with the window open. Rounded up: 0 means it is over.
		"remaining": max(0, int64(math.Ceil(time.Until(expires).Seconds()))),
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
	if !s.keepConfirm(req.ID) && !s.wasKept(req.ID) {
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
