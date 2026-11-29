package modules

import (
	"context"
	"io"
	"log/slog"
	"os"
)

// The panel's init script hands both stdout and stderr to procd, which tags
// them as daemon.info and daemon.err. slog.Default() writes everything to
// stderr, so the embedded agent's informational lines reached syslog as errors
// and any log-based alerting read a healthy association as a failure (#885).
// Info and Debug go to stdout, Warn and Error stay on stderr.
//
// Debug is off unless NETGRIP_DEBUG is set: a client that comes and goes
// repeats those lines several times a minute, and the router's log ring is
// small.
func netPulseAgentLogger() *slog.Logger {
	level := slog.LevelInfo
	if os.Getenv("NETGRIP_DEBUG") != "" {
		level = slog.LevelDebug
	}
	return slog.New(newSplitLevelHandler(os.Stdout, os.Stderr, level))
}

// newSplitLevelHandler builds the level-split handler over two writers. Warn
// and above always go to errOut at Warn level, so a Debug setting does not
// change where errors land.
func newSplitLevelHandler(info, errOut io.Writer, level slog.Level) slog.Handler {
	return splitLevelHandler{
		info: slog.NewTextHandler(info, &slog.HandlerOptions{Level: level}),
		err:  slog.NewTextHandler(errOut, &slog.HandlerOptions{Level: slog.LevelWarn}),
	}
}

type splitLevelHandler struct {
	info slog.Handler
	err  slog.Handler
}

func (h splitLevelHandler) Enabled(ctx context.Context, l slog.Level) bool {
	return h.info.Enabled(ctx, l) || h.err.Enabled(ctx, l)
}

func (h splitLevelHandler) Handle(ctx context.Context, r slog.Record) error {
	if r.Level >= slog.LevelWarn {
		return h.err.Handle(ctx, r)
	}
	return h.info.Handle(ctx, r)
}

func (h splitLevelHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return splitLevelHandler{info: h.info.WithAttrs(attrs), err: h.err.WithAttrs(attrs)}
}

func (h splitLevelHandler) WithGroup(name string) slog.Handler {
	return splitLevelHandler{info: h.info.WithGroup(name), err: h.err.WithGroup(name)}
}
