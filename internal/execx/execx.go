// Package execx runs external commands with a deadline (#1046).
//
// The panel shells out to uci, ubus, tc, nft, apk and company from several
// packages. A command that never returns (a lock, a netlink dump the kernel
// does not finish, a stub binary) must cost its deadline, not the request
// that asked for it, so every caller goes through these three functions.
package execx

import (
	"context"
	"os/exec"
	"strings"
	"time"
)

// Budgets shared by the callers. Probes must answer quickly; actions may
// touch flash or restart a daemon. Vars so tests can shorten them.
var (
	Probe  = 10 * time.Second
	Action = 60 * time.Second
)

// Output returns stdout only, for probes whose output is parsed: a warning on
// stderr must not become data.
func Output(timeout time.Duration, name string, args ...string) ([]byte, error) {
	return run(timeout, "", false, name, args...)
}

// Combined returns stdout and stderr, for the calls whose error text is shown
// or matched.
func Combined(timeout time.Duration, name string, args ...string) ([]byte, error) {
	return run(timeout, "", true, name, args...)
}

// Stdin is Combined with a pipe on stdin, for the calls that feed a program
// from a string (uci import, nft -f -).
func Stdin(timeout time.Duration, input, name string, args ...string) ([]byte, error) {
	return run(timeout, input, true, name, args...)
}

func run(timeout time.Duration, stdin string, combined bool, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	// A child that leaves a pipe open after the deadline kills it must not
	// keep Wait blocked.
	cmd.WaitDelay = 5 * time.Second
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	if combined {
		return cmd.CombinedOutput()
	}
	return cmd.Output()
}
