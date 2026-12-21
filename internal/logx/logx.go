// Package logx owns one decision: which stream a log line leaves on.
//
// The init script hands both streams to procd, which tags stdout as
// daemon.info and stderr as daemon.err. So severity on the router is decided
// here, not there, and `logread -e netgrip` with a severity filter is only
// useful if this split is right.
//
// The split handler was written for the embedded netpulse agent (#885) and
// stayed private to that one subsystem. Meanwhile every library that logs
// through the package-level slog functions kept writing to stderr, because an
// unset slog.Default routes through the log package. That is how a successful
// scan reached a live gateway's syslog as an error (#1424):
//
//	daemon.err netgrip[8514]: 2026/12/21 20:36:54 INFO neighbor scan start radios=2
//
// The agent's own Logger is wired (netpulse_agent.go), but its probe package
// logs with package-level slog and never sees it, so the fix has to be the
// global default.
package logx

import (
	"context"
	"io"
	"log/slog"
	"os"
)

// Logger builds the program's logger: Debug and Info to stdout, Warn and
// Error to stderr.
//
// Debug is off unless NETGRIP_DEBUG is set: a client that comes and goes
// repeats those lines several times a minute and the router's log ring is
// small.
func Logger() *slog.Logger {
	return slog.New(NewSplitHandler(os.Stdout, os.Stderr, Level()))
}

// Level reads the configured verbosity.
func Level() slog.Level {
	if os.Getenv("NETGRIP_DEBUG") != "" {
		return slog.LevelDebug
	}
	return slog.LevelInfo
}

// SetDefault installs that logger as slog.Default, which is what library code
// using the package-level slog functions ends up writing through. Called at
// the top of main, before anything that can log.
func SetDefault() { setDefaultTo(os.Stdout, os.Stderr) }

// setDefaultTo is SetDefault over explicit writers, so a test can assert the
// routing of the real global path instead of a logger it built itself.
func setDefaultTo(info, errOut io.Writer) {
	slog.SetDefault(slog.New(NewSplitHandler(info, errOut, Level())))
}

// NewSplitHandler builds the level-split handler over two writers. Warn and
// above always go to errOut at Warn level, so a Debug setting does not change
// where errors land.
func NewSplitHandler(info, errOut io.Writer, level slog.Level) slog.Handler {
	return splitHandler{
		info: slog.NewTextHandler(info, &slog.HandlerOptions{Level: level}),
		err:  slog.NewTextHandler(errOut, &slog.HandlerOptions{Level: slog.LevelWarn}),
	}
}

type splitHandler struct {
	info slog.Handler
	err  slog.Handler
}

func (h splitHandler) Enabled(ctx context.Context, l slog.Level) bool {
	return h.info.Enabled(ctx, l) || h.err.Enabled(ctx, l)
}

func (h splitHandler) Handle(ctx context.Context, r slog.Record) error {
	if r.Level >= slog.LevelWarn {
		return h.err.Handle(ctx, r)
	}
	return h.info.Handle(ctx, r)
}

func (h splitHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return splitHandler{info: h.info.WithAttrs(attrs), err: h.err.WithAttrs(attrs)}
}

func (h splitHandler) WithGroup(name string) slog.Handler {
	return splitHandler{info: h.info.WithGroup(name), err: h.err.WithGroup(name)}
}
