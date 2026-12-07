package modules

import (
	"context"
	"os/exec"
	"strings"
	"time"
)

// Deadlines for the probes and the config writes the panel runs (#1046).
// Probes are local and must answer quickly; writes may touch flash or restart
// a daemon and get a wider budget. Vars so tests can shorten them.
var (
	deadlineProbe  = 10 * time.Second
	deadlineAction = 60 * time.Second
)

// deadlineOutput runs a probe and returns stdout only, so a warning on stderr
// cannot become data.
func deadlineOutput(name string, args ...string) ([]byte, error) {
	return deadlineStdout(deadlineProbe, name, args...)
}

// deadlineStdout is deadlineOutput with an explicit budget, for probes that
// parse stdout but legitimately take longer than a plain read.
func deadlineStdout(timeout time.Duration, name string, args ...string) ([]byte, error) {
	return deadlineRun(timeout, false, name, args...)
}

// deadlineCombined keeps stdout and stderr, for the calls whose error text is
// shown or matched.
func deadlineCombined(timeout time.Duration, name string, args ...string) ([]byte, error) {
	return deadlineRun(timeout, true, name, args...)
}

// deadlineStdin is deadlineCombined with a pipe on stdin, for the calls that
// restore a ruleset from a string (nft -f -).
func deadlineStdin(timeout time.Duration, input, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = 5 * time.Second
	cmd.Stdin = strings.NewReader(input)
	return cmd.CombinedOutput()
}

func deadlineRun(timeout time.Duration, combined bool, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = 5 * time.Second
	if combined {
		return cmd.CombinedOutput()
	}
	return cmd.Output()
}
