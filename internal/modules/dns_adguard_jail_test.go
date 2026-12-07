package modules

import (
	"os"
	"path/filepath"
	"testing"
)

const adGuardInitFixtureJailed = `#!/bin/sh /etc/rc.common
USE_PROCD=1
	procd_append_param command --config "$config_file"
	procd_append_param command --no-check-update
	procd_set_param user "$user"
	procd_set_param group "$group"
`

func useTempJail(t *testing.T, script string) {
	t.Helper()
	dir := t.TempDir()
	init := filepath.Join(dir, "adguardhome")
	if script != "" {
		if err := os.WriteFile(init, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	oldInit, oldCaps, oldProc := adGuardInitPath, adGuardCapabilities, adGuardProcRoot
	adGuardInitPath = init
	adGuardCapabilities = filepath.Join(dir, "caps.json")
	adGuardProcRoot = filepath.Join(dir, "proc")
	t.Cleanup(func() {
		adGuardInitPath, adGuardCapabilities, adGuardProcRoot = oldInit, oldCaps, oldProc
	})
}

func TestParseAdGuardInitJail(t *testing.T) {
	noUpdate, jail := parseAdGuardInitJail(adGuardInitFixtureJailed)
	if !noUpdate || !jail {
		t.Fatalf("noUpdate=%v jail=%v, want both", noUpdate, jail)
	}
	noUpdate, jail = parseAdGuardInitJail("USE_PROCD=1\nprocd_set_param command /usr/bin/AdGuardHome\n")
	if noUpdate || jail {
		t.Fatalf("bare script: noUpdate=%v jail=%v, want neither", noUpdate, jail)
	}
}

func TestParseProcStatusUser(t *testing.T) {
	status := "Name:\tAdGuardHome\nUid:\t853\t853\t853\t853\nGid:\t853\t853\t853\t853\n"
	uid, ok := parseProcStatusUser(status)
	if !ok || uid != 853 {
		t.Fatalf("uid=%d ok=%v, want 853", uid, ok)
	}
	if _, ok := parseProcStatusUser("Name:\tx\n"); ok {
		t.Fatal("status without Uid accepted")
	}
}

func TestProbeAdGuardJailHealthy(t *testing.T) {
	useTempJail(t, adGuardInitFixtureJailed)
	proc := adGuardProcRoot
	if err := os.MkdirAll(filepath.Join(proc, "321"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(proc, "321", "comm"), []byte("AdGuardHome\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(proc, "321", "status"), []byte("Name:\tAdGuardHome\nUid:\t853\t853\t853\t853\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(adGuardCapabilities, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	SetUciExecForTest(t, func(args ...string) ([]byte, error) {
		key := args[len(args)-1]
		switch key {
		case "adguardhome.config.user", "adguardhome.config.group":
			return []byte("adguardhome\n"), nil
		case "adguardhome.config.work_dir":
			return []byte("/var/lib/adguardhome\n"), nil
		case "adguardhome.config.config_file":
			return []byte("/etc/adguardhome/adguardhome.yaml\n"), nil
		}
		return nil, os.ErrNotExist
	})

	probe := ProbeAdGuardJail()
	if !probe.Installed || !probe.NoUpdateCheck || !probe.Jail || !probe.Capabilities {
		t.Fatalf("probe = %+v, want the package's jail recognised", probe)
	}
	if probe.User != "adguardhome" || probe.WorkDir != "/var/lib/adguardhome" {
		t.Fatalf("probe = %+v, want the UCI values", probe)
	}
	// uid 853 is not in the test machine's /etc/passwd, so the raw uid is fine.
	if probe.RunUser == "root" {
		t.Fatalf("run user = %q, want a non-root owner", probe.RunUser)
	}
	if len(probe.Warnings) != 0 {
		t.Fatalf("warnings = %v, want none", probe.Warnings)
	}
}

func TestProbeAdGuardJailFlagsWeakened(t *testing.T) {
	useTempJail(t, "USE_PROCD=1\nprocd_set_param command /usr/bin/AdGuardHome\n")
	SetUciExecForTest(t, func(args ...string) ([]byte, error) {
		if args[len(args)-1] == "adguardhome.config.user" {
			return []byte("root\n"), nil
		}
		return nil, os.ErrNotExist
	})

	probe := ProbeAdGuardJail()
	if len(probe.Warnings) < 3 {
		t.Fatalf("warnings = %v, want root, no --no-check-update and no jail", probe.Warnings)
	}
}

func TestProbeAdGuardJailWithoutPackage(t *testing.T) {
	useTempJail(t, "")
	if probe := ProbeAdGuardJail(); probe.Installed {
		t.Fatalf("probe = %+v, want Installed=false without the init script", probe)
	}
}
