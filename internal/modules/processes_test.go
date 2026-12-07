package modules

import (
	"os"
	"path/filepath"
	"testing"
)

func useTempProc(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Cleanup(func() {
		procDir = "/proc"
		rcdDir = "/etc/rc.d"
		initdDir = "/etc/init.d"
	})
	procDir = filepath.Join(dir, "proc")
	if err := os.MkdirAll(procDir, 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestParseProcessStat(t *testing.T) {
	// A comm with a space and a closing paren is where a naive split fails.
	line := "1234 (my daemon (x)) S 1 1234 1234 0 -1 4194304 1234 0 0 0 11 22 0 0 20 0 1 0 999 1 300 0 0 0 0 0 0 0 0 0 0 0 0 17 0 0 0 0 0 0\n"
	p, ok := parseProcessStat(line)
	if !ok {
		t.Fatal("valid stat line rejected")
	}
	if p.PID != 1234 || p.Name != "my daemon (x)" || p.State != "S" || p.PPID != 1 {
		t.Fatalf("parsed %+v", p)
	}
	if p.CPUTicks != 33 {
		t.Fatalf("cpu ticks = %d, want 11+22", p.CPUTicks)
	}
	if p.RSSKB != 300*4 {
		t.Fatalf("rss = %d KB, want 1200", p.RSSKB)
	}
	if _, ok := parseProcessStat("garbage"); ok {
		t.Fatal("garbage accepted")
	}
}

func TestParseProcessCmdline(t *testing.T) {
	if got := parseProcCmdline("/sbin/netgrip\x00-listen\x000.0.0.0\x00"); got != "/sbin/netgrip -listen 0.0.0.0" {
		t.Fatalf("cmdline = %q", got)
	}
	if got := parseProcCmdline(""); got != "" {
		t.Fatalf("empty cmdline = %q", got)
	}
}

func TestProbeProcessesReadsProcAndCaps(t *testing.T) {
	dir := useTempProc(t)
	for _, p := range []struct{ pid, stat, cmd string }{
		{"10", "10 (netgrip) S 1 0 0 0 -1 0 0 0 0 0 5 7 0 0 20 0 1 0 999 1 200 0 0 0 0 0 0 0 0 0 0 0 0 17 0 0 0 0 0 0\n", "/usr/sbin/netgrip\x00-server\x00"},
		{"11", "11 (kworker/0:1) S 2 0 0 0 -1 0 0 0 0 0 0 1 0 0 20 0 1 0 999 1 50 0 0 0 0 0 0 0 0 0 0 0 0 17 0 0 0 0 0 0\n", ""},
	} {
		d := filepath.Join(dir, "proc", p.pid)
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "stat"), []byte(p.stat), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "cmdline"), []byte(p.cmd), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// A directory that looks like a pid but has no stat must be skipped.
	if err := os.MkdirAll(filepath.Join(dir, "proc", "12"), 0o755); err != nil {
		t.Fatal(err)
	}

	probe := ProbeProcesses(10)
	if probe.Total != 2 || len(probe.Processes) != 2 || probe.Truncated {
		t.Fatalf("probe = %+v", probe)
	}
	if probe.Processes[0].Name != "netgrip" || probe.Processes[0].Kernel {
		t.Fatalf("first = %+v, want the userland process by RSS", probe.Processes[0])
	}
	if !probe.Processes[1].Kernel {
		t.Fatalf("second = %+v, want a kernel thread", probe.Processes[1])
	}
	capped := ProbeProcesses(1)
	if len(capped.Processes) != 1 || !capped.Truncated || capped.Total != 2 {
		t.Fatalf("cap ignored: %+v", capped)
	}
}

func TestProbeStartupReadsRcD(t *testing.T) {
	dir := useTempProc(t)
	rcdDir = filepath.Join(dir, "rc.d")
	initdDir = filepath.Join(dir, "init.d")
	for _, d := range []string{rcdDir, initdDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, link := range []string{"S95netgrip", "K10dropbear", "S20dnsmasq"} {
		if err := os.Symlink("/etc/init.d/x", filepath.Join(rcdDir, link)); err != nil {
			t.Fatal(err)
		}
	}
	for _, script := range []string{"netgrip", "dropbear", "dnsmasq", "disabled-svc"} {
		if err := os.WriteFile(filepath.Join(initdDir, script), []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	probe := ProbeStartup()
	byName := map[string]StartupService{}
	for _, s := range probe.Services {
		byName[s.Name] = s
	}
	if len(probe.Services) != 4 {
		t.Fatalf("services = %+v, want 4 (3 links plus the disabled script)", probe.Services)
	}
	if s := byName["netgrip"]; !s.Enabled || s.SLink != "S95netgrip" || !s.Script {
		t.Errorf("netgrip = %+v", s)
	}
	if s := byName["dropbear"]; s.Enabled || s.KLink != "K10dropbear" {
		t.Errorf("dropbear = %+v, want disabled with a K link", s)
	}
	if s := byName["disabled-svc"]; s.Enabled || s.Script != true {
		t.Errorf("disabled-svc = %+v, want disabled with a script", s)
	}
}

func TestSetStartupEnabledValidatesAndVerifies(t *testing.T) {
	dir := useTempProc(t)
	rcdDir = filepath.Join(dir, "rc.d")
	initdDir = filepath.Join(dir, "init.d")
	_ = os.MkdirAll(rcdDir, 0o755)
	_ = os.MkdirAll(initdDir, 0o755)

	for _, bad := range []string{"", "../etc/passwd", "foo;reboot", "con espacio"} {
		if _, _, err := SetStartupEnabled(bad, true); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
	if _, _, err := SetStartupEnabled("missing", true); err == nil {
		t.Fatal("a service without an init script must fail")
	}

	if err := os.WriteFile(filepath.Join(initdDir, "netgrip"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	var calls []string
	old := startupToggle
	startupToggle = func(script, action string) error {
		calls = append(calls, action)
		// Mimic rc.common: enable creates the S link, disable removes it.
		if action == "enable" {
			return os.Symlink("/etc/init.d/netgrip", filepath.Join(rcdDir, "S95netgrip"))
		}
		return os.Remove(filepath.Join(rcdDir, "S95netgrip"))
	}
	t.Cleanup(func() { startupToggle = old })

	if _, _, err := SetStartupEnabled("netgrip", true); err != nil {
		t.Fatalf("enable: %v", err)
	}
	if _, _, err := SetStartupEnabled("netgrip", false); err != nil {
		t.Fatalf("disable: %v", err)
	}
	if len(calls) != 2 || calls[0] != "enable" || calls[1] != "disable" {
		t.Fatalf("init script calls = %v", calls)
	}
}
