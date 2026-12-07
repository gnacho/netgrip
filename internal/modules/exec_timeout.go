package modules

import (
	"context"
	"os/exec"
	"time"
)

// Deadlines for the short commands the panel runs to render a page (#1046).
// A wedged apk or opkg waits on a lock and never answers, so without a
// deadline the request that asked hangs until the browser gives up.
var probeTimeout = 10 * time.Second

func runProbe(name string, args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), probeTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = 5 * time.Second
	return cmd.Run()
}

func probeOutput(name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), probeTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = 5 * time.Second
	return cmd.Output()
}
