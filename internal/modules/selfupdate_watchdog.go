package modules

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

// The watchdog is the second half of #1274: it is what rescues a router
// whose updated binary never starts.
//
// The updater reports success before restarting, because it is the process
// being replaced (#1046). A binary that installs cleanly and dies at start
// is retried by procd ten times, five seconds apart, and then procd gives
// up: the panel is down, the rescue copy of the previous binary is sitting
// in /tmp and nothing consumes it. The confirm record (#1274 part B) stops
// the version lie but cannot bring the panel back.
//
// So the updater arms a one-shot shell watchdog before the restart:
//
//   - it runs detached (own process group), which is what keeps the
//     restart of the service from reaching it;
//   - it sleeps past procd's respawn window (~60 s for ten tries at five
//     seconds), then polls the panel on the address it serves;
//   - if nothing answers and the armed marker is still there (meaning no
//     process ever opened the panel's port), it stops the service, copies
//     the rescue binary back over the panel binary, starts the service once,
//     and records whether the copy worked (#1888);
//   - it renames the armed marker to done, so it can never fire twice.
//
// One attempt, no loop: a watchdog that restores a binary that also fails
// to start would only trade one dead panel for another. The rescue copy
// lives on tmpfs, so this only covers the restart window of the same boot;
// after a reboot the unconfirmed record from part B is what tells the panel
// what happened.
// Watchdog bookkeeping paths, on tmpfs: they span only the restart window
// of the same boot, and a reboot is exactly when they must be gone. Vars so
// tests can point them at a temporary directory.
var (
	rollbackArmedPath = "/tmp/netgrip.rollback.armed"
	rollbackDonePath  = "/tmp/netgrip.rollback.done"
	rollbackLogPath   = "/tmp/netgrip.rollback.log"
)

// The script is written per update: tmpfs, gone at reboot, and always the
// one that belongs to the update being applied. A var so tests can point it
// at a temporary directory.
var watchdogScriptPath = "/tmp/netgrip.watchdog.sh"

// watchdogInitScript is the service the watchdog stops before the copy and
// starts after it. A var so tests can point it at a stub.
var watchdogInitScript = "/etc/init.d/netgrip"

// watchdogDelay is how long the watchdog sleeps before its first check. It
// has to cover procd's full respawn window, which is ten tries five seconds
// apart, plus a margin for a slow start. The script reads overrides from
// the environment, so a test shrinks it without touching this default.
var watchdogDelay = 90 * time.Second

// runDetached starts the script outside the panel's process group. The
// service restart kills procd's group; a child in that group would die with
// the panel it is supposed to rescue. Setpgid gives the script its own
// group, so nothing the init script does reaches it.
var runDetached = func(scriptPath string) error {
	cmd := exec.Command("sh", scriptPath)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	// The script outlives this process on purpose. Waiting for it would tie
	// the updater to a sleep; not reaping leaves a zombie until init reaps
	// it, which procd does.
	go func() { _ = cmd.Wait() }()
	return nil
}

// armUpdateWatchdog writes the script and the armed marker and starts it
// detached. It is called right before the restart, once per update, and
// only when there is a rescue copy to restore: promising a rollback without
// the file to roll back to would be worse than saying the update cannot be
// undone.
func armUpdateWatchdog(currentBin, prev, version string) error {
	if currentBin == "" || prev == "" {
		return nil
	}
	if st, err := os.Stat(prev); err != nil || st.Size() == 0 {
		return nil
	}
	script, err := buildWatchdogScript(currentBin, prev, version)
	if err != nil {
		return err
	}
	if err := os.WriteFile(watchdogScriptPath, []byte(script), 0755); err != nil {
		return err
	}
	// A previous boot could have left a done marker in tmpfs if it rolled
	// back and nobody rebooted. This update starts with a clean slate: done
	// only means a previous watchdog already fired, and this update
	// deserves its own one attempt.
	_ = os.Remove(rollbackDonePath)
	_ = os.Remove(rollbackArmedPath)
	if err := os.WriteFile(rollbackArmedPath, []byte(version), 0644); err != nil {
		return err
	}
	return runDetached(watchdogScriptPath)
}

// clearRollbackArmed runs once whatever version came back has opened the
// panel's port: from then on the watchdog's decision window is over and its
// marker must not survive for a stale run to consume. Called from
// ConfirmSelfUpdate, which main runs right after the listen succeeds, not
// at the start of the process: a version that starts and then cannot open
// the port must still be rolled back (#1888).
func clearRollbackArmed() {
	_ = os.Remove(rollbackArmedPath)
}

// buildWatchdogScript renders the one-shot script. Substitution is by
// token on purpose, not fmt.Sprintf: the script's own text carries percent
// signs (the date format) that a format string would eat. All the tokens
// are replaced in one pass, so a value that happens to contain the name of
// another slot is not filled in turn.
// The three inputs are our own paths and a release tag; the tag comes from
// release metadata, so every value goes through q.
func buildWatchdogScript(currentBin, prev, version string) (string, error) {
	if strings.TrimSpace(currentBin) == "" || strings.TrimSpace(prev) == "" {
		return "", fmt.Errorf("watchdog needs both the panel binary and the rescue copy, got %q and %q", currentBin, prev)
	}
	r := strings.NewReplacer(
		"__BIN__", q(currentBin),
		"__PREV__", q(prev),
		"__VERSION__", q(version),
		"__DELAY__", fmt.Sprintf("%d", int(watchdogDelay.Seconds())),
		// The marker paths come from the package vars, not from the script
		// text: the same script body runs on the router (/tmp) and in the
		// gate tests (temporary directories).
		"__MARKER__", q(rollbackArmedPath),
		"__DONE__", q(rollbackDonePath),
		"__LOG__", q(rollbackLogPath),
		"__INITD__", q(watchdogInitScript),
	)
	return r.Replace(watchdogScript), nil
}

// q quotes a value for an assignment in the script. Single quotes, so the
// shell reads it back literally and expands nothing inside it.
func q(s string) string { return shellQuote(s) }

// watchdogScript is POSIX sh on purpose: busybox ash on the router, and the
// same text runs on a host for the gate test. Delays and the check target
// come from the environment with uci as the fallback, so a test can shrink
// the sleeps and a person can run it by hand without editing it.
var watchdogScript = `#!/bin/sh
# netgrip one-shot update watchdog. Written by the panel right before the
# post-update restart; runs detached, outside procd's process group.
# Rescues the router once if the updated binary never starts (#1274).
BIN=__BIN__
PREV=__PREV__
VERSION=__VERSION__
DELAY=__DELAY__

MARKER=__MARKER__
DONE=__DONE__
LOG=__LOG__
INITD=__INITD__

sleep "$DELAY"

[ -f "$DONE" ] && exit 0
[ -f "$MARKER" ] || exit 0

# Which port and scheme the panel serves: uci first (the panel may be on
# 443 with secure access), then the environment (tests, manual runs), then
# the panel's own default (cmd/netgrip/main.go, -port 8090).
port=$(uci -q get netgrip.main.port 2>/dev/null)
[ -n "$port" ] || port=${NETGRIP_WATCH_PORT:-8090}
https=$(uci -q get netgrip.main.https 2>/dev/null)
[ -n "$https" ] || https=${NETGRIP_WATCH_HTTPS:-0}

panel_up() {
	if [ "$https" = "1" ]; then
		curl -ksf --max-time 5 "https://127.0.0.1:$port/" >/dev/null 2>&1 && return 0
		wget --no-check-certificate -q -O /dev/null -T 5 "https://127.0.0.1:$port/" 2>/dev/null && return 0
	else
		curl -sf --max-time 5 "http://127.0.0.1:$port/" >/dev/null 2>&1 && return 0
		wget -q -O /dev/null -T 5 "http://127.0.0.1:$port/" 2>/dev/null && return 0
	fi
	return 1
}

tries=${NETGRIP_WATCH_TRIES:-6}
pollwait=${NETGRIP_WATCH_POLLWAIT:-5}
n=0
while [ "$n" -lt "$tries" ]; do
	if panel_up; then
		rm -f "$MARKER"
		exit 0
	fi
	sleep "$pollwait"
	n=$((n+1))
done

# Still armed and still silent: nothing ever confirmed this update. One
# rollback attempt, then the marker becomes done so this can never loop.
# Stop first: a version that hangs is still running, and copying over a
# running binary fails with "Text file busy". If the copy still fails (the
# stop could not end it), unlink the binary and create it again, the way
# the updater installs it: the running process keeps its own inode (#1888).
if [ -s "$PREV" ]; then
	"$INITD" stop >/dev/null 2>&1
	if cp "$PREV" "$BIN" 2>/dev/null || { rm -f "$BIN" && cp "$PREV" "$BIN"; }; then
		echo "$(date '+%Y-%m-%d %H:%M:%S') rolled back to the previous binary: update to $VERSION never answered" >> "$LOG"
	else
		echo "$(date '+%Y-%m-%d %H:%M:%S') rollback failed: could not copy $PREV over $BIN after update to $VERSION" >> "$LOG"
	fi
	"$INITD" start >/dev/null 2>&1
fi
mv "$MARKER" "$DONE"
exit 0
`
