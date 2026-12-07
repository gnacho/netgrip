package modules

import (
	"time"

	"github.com/gnacho/netgrip/internal/execx"
)

// Deadlines for the probes and the config writes the panel runs (#1046).
// Probes are local and must answer quickly; writes may touch flash or restart
// a daemon and get a wider budget. Vars so tests can shorten them.
var (
	deadlineProbe  = execx.Probe
	deadlineAction = execx.Action
)

// deadlineOutput runs a probe and returns stdout only, so a warning on stderr
// cannot become data.
func deadlineOutput(name string, args ...string) ([]byte, error) {
	return execx.Output(deadlineProbe, name, args...)
}

// deadlineStdout is deadlineOutput with an explicit budget, for probes that
// parse stdout but legitimately take longer than a plain read.
func deadlineStdout(timeout time.Duration, name string, args ...string) ([]byte, error) {
	return execx.Output(timeout, name, args...)
}

// deadlineCombined keeps stdout and stderr, for the calls whose error text is
// shown or matched.
func deadlineCombined(timeout time.Duration, name string, args ...string) ([]byte, error) {
	return execx.Combined(timeout, name, args...)
}

// deadlineStdin is deadlineCombined with a pipe on stdin, for the calls that
// restore a ruleset from a string (nft -f -) or import a UCI section.
func deadlineStdin(timeout time.Duration, input, name string, args ...string) ([]byte, error) {
	return execx.Stdin(timeout, input, name, args...)
}
