package modules

import (
	"context"
	"os/exec"
	"time"
)

// tc is local and normally answers in milliseconds, but it blocks on a device
// whose driver is mid-reset or on a netlink dump the kernel never finishes.
// Every tc call in the traffic modules runs under this deadline so it cannot
// hold the request that triggered it (#1046). A var so tests can shorten it.
var tcCommandTimeout = 8 * time.Second

// tcRun runs a tc command and returns its combined output. Callers already
// inspect the text for "File exists" and "Exclusivity", so stdout and stderr
// are kept together exactly as before.
func tcRun(args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), tcCommandTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "tc", args...)
	cmd.WaitDelay = 5 * time.Second
	return cmd.CombinedOutput()
}
