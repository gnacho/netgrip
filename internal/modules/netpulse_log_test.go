package modules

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
	log := slog.New(newSplitLevelHandler(&info, &errOut, slog.LevelInfo))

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
	log := slog.New(newSplitLevelHandler(&info, &errOut, slog.LevelInfo))

	log.Debug("iw evento", "mac", "5c:cf:7f:1c:0b:06")
	if info.Len() != 0 || errOut.Len() != 0 {
		t.Fatalf("debug must be dropped at info level: out=%q err=%q", info.String(), errOut.String())
	}

	log = slog.New(newSplitLevelHandler(&info, &errOut, slog.LevelDebug))
	log.Debug("iw evento", "mac", "5c:cf:7f:1c:0b:06")
	if !strings.Contains(info.String(), "level=DEBUG") {
		t.Errorf("debug must reach stdout when enabled: %q", info.String())
	}
}

func TestSplitLevelHandlerKeepsAttrs(t *testing.T) {
	var info, errOut bytes.Buffer
	log := slog.New(newSplitLevelHandler(&info, &errOut, slog.LevelInfo)).With("slug", "rt-lab")

	log.Info("started")
	if !strings.Contains(info.String(), "slug=rt-lab") {
		t.Errorf("attributes must survive the split: %q", info.String())
	}
}
