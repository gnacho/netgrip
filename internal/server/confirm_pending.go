package server

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/gnacho/netgrip/internal/modules"
)

// The confirm window promises that a change nobody confirms goes back. Until
// now that promise was kept by a time.AfterFunc and a pointer in the server
// struct, so it only held while this process did: a crash, a procd restart, a
// self-update or a reboot inside the window left the change applied forever,
// with nothing left to say it was ever provisional. That is the one case the
// window exists for, because a change that takes the router off the network
// is also a change that can take the panel down with it.
//
// The fix is the shape access.go already uses for the panel port: a marker on
// flash plus a detached shell watchdog that can put the configuration back
// without this process, and a check at boot for the case that outlives even
// the watchdog.

// applyPendingPath is the marker of an unconfirmed risky apply. On flash, not
// in /tmp: the whole point is for it to still be there when the process that
// armed it is gone. A var so tests can redirect it.
var applyPendingPath = "/etc/netgrip/apply-pending"

// watchdogGrace is how long past the deadline the detached script waits
// before reverting on its own. The in-process timer owns the normal path; the
// script is only the net under a process that died, and it must never beat a
// server that is still running and about to revert, or about to be told to
// keep the change.
const watchdogGrace = 10 * time.Second

// applyPending is the on-disk record of a pending window. Snapshots are
// referred to by blob hash rather than inlined: the journal already stores
// the same content under the same hash (modules.StoreSnapshotBlob is
// content-addressed), and the watchdog is a shell script, which can feed a
// file to `uci import` but cannot carry a config in its argv.
type applyPending struct {
	ID      string            `json:"id"`
	Expires int64             `json:"expires"`
	BootID  string            `json:"boot_id"`
	Blobs   map[string]string `json:"blobs"`
	Reloads []string          `json:"reloads"`
	// ReachAt is the address the change moved the panel to, carried across a
	// restart so a window re-armed on boot still keeps itself when the
	// operator gets there (#1328).
	ReachAt string `json:"reach_at,omitempty"`
}

// reSafeName guards the names that reach the generated script. They come from
// this codebase, not from a request, but a shell script built by string
// concatenation only stays safe while that is checked rather than assumed.
var reSafeName = regexp.MustCompile(`^[a-z0-9_-]+$`)

func writeApplyPending(p *applyPending) error {
	if err := os.MkdirAll(filepath.Dir(applyPendingPath), 0o755); err != nil {
		return err
	}
	b, err := json.Marshal(p)
	if err != nil {
		return err
	}
	tmp := applyPendingPath + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, applyPendingPath)
}

func readApplyPending() (*applyPending, bool) {
	b, err := os.ReadFile(applyPendingPath)
	if err != nil {
		return nil, false
	}
	var p applyPending
	if err := json.Unmarshal(b, &p); err != nil {
		return nil, false
	}
	if p.ID == "" || len(p.Blobs) == 0 {
		return nil, false
	}
	return &p, true
}

func removeApplyPending() {
	if err := os.Remove(applyPendingPath); err != nil && !os.IsNotExist(err) {
		log.Printf("netgrip: could not clear the pending apply marker: %v", err)
	}
}

// persistApplyPending records the window on flash and arms the detached
// watchdog. Best effort by design: a router that cannot write the marker
// still gets the in-process window it had before, which is strictly better
// than refusing the change.
// timeoutFor is the fresh window a pending apply gets when it is re-armed
// after a reboot. A change that moved the panel's address needs the longer
// one, for the same reason it had it the first time (#1328).
func timeoutFor(p *applyPending) time.Duration {
	if p.ReachAt != "" {
		return addressConfirmTimeout
	}
	return confirmTimeout
}

func persistApplyPending(id string, expires time.Time, snapshots map[string]string, reloads []string, reachAt string) {
	if len(snapshots) == 0 {
		return
	}
	blobs := make(map[string]string, len(snapshots))
	for config, content := range snapshots {
		if !reSafeName.MatchString(config) {
			log.Printf("netgrip: confirm %s: refusing to persist config name %q", id, config)
			return
		}
		hash, err := modules.StoreSnapshotBlob(content)
		if err != nil {
			log.Printf("netgrip: confirm %s: cannot store the snapshot of %s, the window will not survive a restart: %v", id, config, err)
			return
		}
		blobs[config] = hash
	}
	p := &applyPending{
		ID:      id,
		Expires: expires.Unix(),
		BootID:  modules.BootID(),
		Blobs:   blobs,
		Reloads: reloads,
		ReachAt: reachAt,
	}
	if err := writeApplyPending(p); err != nil {
		log.Printf("netgrip: confirm %s: cannot write the pending marker, the window will not survive a restart: %v", id, err)
		return
	}
	armApplyWatchdog(p)
}

// armApplyWatchdog starts the detached revert script. A var so tests can
// replace it with a no-op; nothing changes it at runtime.
var armApplyWatchdog = func(p *applyPending) {
	wait := int(time.Until(time.Unix(p.Expires, 0).Add(watchdogGrace)).Seconds())
	if wait < 1 {
		wait = 1
	}
	// No context deadline on purpose: this sleeps until the window closes, so
	// a CommandContext would kill the very thing being armed (same reason as
	// the panel watchdog, #1046).
	cmd := exec.Command("sh", "-c", applyWatchdogScript(p, wait))
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		log.Printf("netgrip: confirm %s: could not arm the revert watchdog: %v", p.ID, err)
		return
	}
	go func() { _ = cmd.Wait() }()
}

// shQuote single-quotes a value for embedding in a shell script.
func shQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// reloadShell is reloadFor expressed as a shell command, for the watchdog.
// It has to agree with reloadFor: "wireless" has no init script (the radios
// are netifd's, reloaded with `wifi reload`) and "dhcp" is served by dnsmasq.
// Restoring the file without reloading what reads it is what left a Wi-Fi
// revert on the new SSID.
func reloadShell(name string) string {
	switch name {
	case "wireless":
		return "wifi reload"
	case "dhcp":
		return "/etc/init.d/dnsmasq reload"
	case "sqm", "usteer":
		return fmt.Sprintf("/etc/init.d/%s restart", name)
	default:
		return fmt.Sprintf("/etc/init.d/%s reload", name)
	}
}

// applyWatchdogScript builds the detached revert. It mirrors
// executor.Restore (revert the staged delta, import, commit) and
// revertSnapshots (restore in order, then reload everything touched),
// because the two have to agree: whichever of them runs, the router must end
// up in the same place.
//
// Values are embedded rather than parsed out of the marker so the script
// needs no jq, and the id is re-checked every second so a window that was
// kept, reverted or replaced stops this script instead of having it undo a
// later change.
func applyWatchdogScript(p *applyPending, wait int) string {
	var restore strings.Builder
	names := []string{}
	seen := map[string]bool{}
	add := func(n string) {
		if n != "" && !seen[n] && reSafeName.MatchString(n) {
			seen[n] = true
			names = append(names, n)
		}
	}
	for _, config := range orderedConfigs(p.Blobs) {
		blob := modules.SnapshotBlobPath(p.Blobs[config])
		// uci revert first: an import leaves the staged delta in the savedir
		// untouched, and the commit right after would write it straight back
		// in. Checked on OpenWrt 25.12.5 (#1323).
		fmt.Fprintf(&restore, "uci revert %s 2>/dev/null\n", config)
		fmt.Fprintf(&restore, "uci import %s < %s && uci commit %s\n", config, shQuote(blob), config)
		switch config {
		case "network", "wireless", "firewall", "dhcp":
			add(config)
		}
	}
	for _, r := range p.Reloads {
		add(r)
	}
	// Clear the marker before the reloads: a reload that takes the link down
	// must not leave a marker behind claiming the change is still pending.
	restore.WriteString("rm -f \"$marker\"\n")
	for _, n := range orderedNames(names) {
		restore.WriteString(reloadShell(n) + "\n")
	}
	restore.WriteString("logger -t netgrip \"confirm watchdog: nobody confirmed, configuration restored\"\n")

	return fmt.Sprintf(`marker=%s
id=%s
restore() {
%s}
i=0
while [ $i -lt %d ]; do
  grep -q "\"id\":\"$id\"" "$marker" 2>/dev/null || exit 0
  sleep 1
  i=$((i+1))
done
grep -q "\"id\":\"$id\"" "$marker" 2>/dev/null || exit 0
restore`,
		shQuote(applyPendingPath), shQuote(p.ID), restore.String(), wait,
	)
}

// snapshotsFromPending reads the snapshots a marker points at.
func snapshotsFromPending(p *applyPending) (map[string]string, error) {
	out := make(map[string]string, len(p.Blobs))
	for config, hash := range p.Blobs {
		b, err := os.ReadFile(modules.SnapshotBlobPath(hash))
		if err != nil {
			return nil, fmt.Errorf("read the snapshot of %s: %w", config, err)
		}
		out[config] = string(b)
	}
	return out, nil
}

// ResolvePendingApplyOnBoot picks up a window whose process did not survive
// it. Called once at startup, before serving.
//
// Unlike the panel-port window, a reboot is not taken as confirmation here.
// There the change is the door you came back through, so arriving proves it
// works; here the change is the network itself, and the router may well have
// come back with nobody watching. The promise was "this goes back unless you
// confirm", so it goes back.
//
// What a reboot does buy is time: the window is re-armed in full rather than
// with whatever was left of it, so an operator who reconnects after the boot
// gets a fair chance to keep the change. A process that was merely restarted
// (same boot id) keeps the original deadline, and one already past it is
// reverted now.
func (s *Server) ResolvePendingApplyOnBoot() {
	p, ok := readApplyPending()
	if !ok {
		return
	}
	snapshots, err := snapshotsFromPending(p)
	if err != nil {
		// Without the snapshots there is nothing to put back, and leaving the
		// marker would keep arming watchdogs that cannot restore anything.
		log.Printf("netgrip: pending apply %s cannot be resolved, dropping the marker: %v", p.ID, err)
		removeApplyPending()
		return
	}

	rebooted := p.BootID != "" && p.BootID != modules.BootID()
	left := time.Until(time.Unix(p.Expires, 0))
	switch {
	case rebooted:
		log.Printf("netgrip: pending apply %s survived a reboot, re-arming the confirm window", p.ID)
		id, expires := s.armConfirmReachable(snapshots, p.Reloads, timeoutFor(p), p.ReachAt)
		log.Printf("netgrip: pending apply re-armed as %s, expires %s", id, expires.UTC().Format(time.RFC3339))
	case left > 0:
		log.Printf("netgrip: pending apply %s survived a restart, %s left to confirm", p.ID, left.Round(time.Second))
		id, expires := s.armConfirmReachable(snapshots, p.Reloads, left, p.ReachAt)
		log.Printf("netgrip: pending apply re-armed as %s, expires %s", id, expires.UTC().Format(time.RFC3339))
	default:
		log.Printf("netgrip: pending apply %s expired while the panel was down, reverting", p.ID)
		removeApplyPending()
		if err := revertSnapshots(snapshots, p.Reloads); err != nil {
			log.Printf("netgrip: pending apply %s: revert FAILED: %v", p.ID, err)
		}
	}
}
