package modules

import (
	"os"
	"path/filepath"
	"testing"
)

func TestProbeUnmanagedServices(t *testing.T) {
	dir := t.TempDir()
	rcd := filepath.Join(dir, "rc.d")
	initd := filepath.Join(dir, "init.d")
	for _, d := range []string{rcd, initd} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, link := range []string{"S95netgrip", "S19dnsmasq", "S99openclash", "S50nft-qos", "K10old"} {
		if err := os.Symlink("/etc/init.d/x", filepath.Join(rcd, link)); err != nil {
			t.Fatal(err)
		}
	}
	for _, script := range []string{"netgrip", "dnsmasq", "openclash", "nft-qos", "old", "orphan"} {
		if err := os.WriteFile(filepath.Join(initd, script), []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	running := func(name string) bool { return name == "openclash" }
	probe := probeUnmanagedServices(rcd, initd, running)
	if len(probe.Services) != 2 {
		t.Fatalf("services = %+v, want openclash and nft-qos", probe.Services)
	}
	if probe.Services[0].Name != "nft-qos" || probe.Services[1].Name != "openclash" {
		t.Fatalf("order = %+v, want sorted by name", probe.Services)
	}
	if !probe.Services[1].Running {
		t.Fatalf("openclash should be running: %+v", probe.Services[1])
	}
	if probe.Services[0].Running {
		t.Fatalf("nft-qos should not be running: %+v", probe.Services[0])
	}
}

func TestProbeUnmanagedServicesSkipsMissingScripts(t *testing.T) {
	dir := t.TempDir()
	rcd := filepath.Join(dir, "rc.d")
	initd := filepath.Join(dir, "init.d")
	_ = os.MkdirAll(rcd, 0o755)
	_ = os.MkdirAll(initd, 0o755)
	if err := os.Symlink("/etc/init.d/gone", filepath.Join(rcd, "S99gone")); err != nil {
		t.Fatal(err)
	}
	probe := probeUnmanagedServices(rcd, initd, func(string) bool { return false })
	if len(probe.Services) != 0 {
		t.Fatalf("a link without an init script must not be listed: %+v", probe.Services)
	}
}
