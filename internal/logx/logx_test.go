package logx

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
)

// procd tags stdout as daemon.info and stderr as daemon.err, so the split is
// what keeps an informational agent line out of syslog's error bucket (#885).
func TestSplitLevelHandlerRoutesByLevel(t *testing.T) {
	var info, errOut bytes.Buffer
	log := slog.New(NewSplitHandler(&info, &errOut, slog.LevelInfo))

	log.Info("iw evento", "action", "disassoc", "mac", "5c:cf:7f:1c:0b:06", "iface", "")

	if !strings.Contains(info.String(), "level=INFO") || !strings.Contains(info.String(), "iw evento") {
		t.Errorf("info line must go to stdout: %q", info.String())
	}
	if errOut.Len() != 0 {
		t.Errorf("info line leaked to stderr: %q", errOut.String())
	}

	info.Reset()
	log.Warn("agent ended", "err", "boom")
	if info.Len() != 0 {
		t.Errorf("warn line leaked to stdout: %q", info.String())
	}
	if !strings.Contains(errOut.String(), "level=WARN") {
		t.Errorf("warn line must go to stderr: %q", errOut.String())
	}

	errOut.Reset()
	log.Error("push failed")
	if !strings.Contains(errOut.String(), "level=ERROR") {
		t.Errorf("error line must go to stderr: %q", errOut.String())
	}
}

func TestSplitLevelHandlerDropsDebugAtInfo(t *testing.T) {
	var info, errOut bytes.Buffer
	log := slog.New(NewSplitHandler(&info, &errOut, slog.LevelInfo))

	log.Debug("iw evento", "mac", "5c:cf:7f:1c:0b:06")
	if info.Len() != 0 || errOut.Len() != 0 {
		t.Fatalf("debug must be dropped at info level: out=%q err=%q", info.String(), errOut.String())
	}

	log = slog.New(NewSplitHandler(&info, &errOut, slog.LevelDebug))
	log.Debug("iw evento", "mac", "5c:cf:7f:1c:0b:06")
	if !strings.Contains(info.String(), "level=DEBUG") {
		t.Errorf("debug must reach stdout when enabled: %q", info.String())
	}
}

func TestSplitLevelHandlerKeepsAttrs(t *testing.T) {
	var info, errOut bytes.Buffer
	log := slog.New(NewSplitHandler(&info, &errOut, slog.LevelInfo)).With("slug", "rt-lab")

	log.Info("started")
	if !strings.Contains(info.String(), "slug=rt-lab") {
		t.Errorf("attributes must survive the split: %q", info.String())
	}
}

// TestSetDefaultRoutesLibraryLines reproduces #1424 over the path that
// actually failed: not a logger this test builds, but the package-level slog
// functions, which is how the netpulse agent's probe package logs
// (agent@v1.5.9/probe/local.go:309). With no default installed those lines go
// through the log package to stderr, and procd tags them daemon.err.
func TestSetDefaultRoutesLibraryLines(t *testing.T) {
	var info, errOut bytes.Buffer
	setDefaultTo(&info, &errOut)

	slog.Info("neighbor scan start", "radios", 2, "ifaces", "phy3-ap0,phy2-ap0")
	if !strings.Contains(info.String(), "neighbor scan start") {
		t.Fatalf("a successful scan must leave on stdout: out=%q err=%q", info.String(), errOut.String())
	}
	if errOut.Len() != 0 {
		t.Fatalf("informational line still on the error channel: %q", errOut.String())
	}

	// And the opposite is not sacrificed: a real failure must stay where
	// syslog forwarding and `logread` severity filters expect it.
	info.Reset()
	slog.Error("push failed", "err", "connection refused")
	if info.Len() != 0 {
		t.Fatalf("error line leaked to stdout: %q", info.String())
	}
	if !strings.Contains(errOut.String(), "push failed") {
		t.Fatalf("error line must stay on stderr: %q", errOut.String())
	}
}

// TestLevelHonoursDebugEnv: the router's log ring is small, so Debug stays off
// unless asked for.
func TestLevelHonoursDebugEnv(t *testing.T) {
	if got := Level(); got != slog.LevelInfo {
		t.Fatalf("default level: got %v", got)
	}
	t.Setenv("NETGRIP_DEBUG", "1")
	if got := Level(); got != slog.LevelDebug {
		t.Fatalf("NETGRIP_DEBUG ignored: got %v", got)
	}
}
