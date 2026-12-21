package modules

import (
	"log/slog"

	"github.com/gnacho/netgrip/internal/logx"
)

// The panel's init script hands both stdout and stderr to procd, which tags
// them as daemon.info and daemon.err. slog.Default() wrote everything to
// stderr, so the embedded agent's informational lines reached syslog as errors
// and any log-based alerting read a healthy association as a failure (#885).
//
// The split handler that fixes it now lives in internal/logx and is the whole
// program's default (#1424): it was private to this file, and the agent's
// probe package logs through the package-level slog functions, so injecting a
// Logger here never reached it.
func netPulseAgentLogger() *slog.Logger { return logx.Logger() }
