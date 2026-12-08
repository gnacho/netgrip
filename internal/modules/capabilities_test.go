package modules

import (
	"fmt"
	"os"
	"testing"
)

// fakeCaps wires the seams: binaries and files present, nothing else.
func fakeCaps(t *testing.T, bins, files []string, pwm bool) *int {
	t.Helper()
	calls := 0
	haveBin := map[string]bool{}
	for _, b := range bins {
		haveBin[b] = true
	}
	haveFile := map[string]bool{}
	for _, f := range files {
		haveFile[f] = true
	}
	SetCapabilitySeamsForTest(t,
		func(name string) (string, error) {
			calls++
			if haveBin[name] {
				return "/usr/bin/" + name, nil
			}
			return "", fmt.Errorf("not found")
		},
		func(path string) (os.FileInfo, error) {
			if haveFile[path] {
				return nil, nil
			}
			return nil, os.ErrNotExist
		},
	)
	oldGlob := capGlob
	capGlob = func(pattern string) ([]string, error) {
		if pwm {
			return []string{"/sys/class/hwmon/hwmon2/pwm1"}, nil
		}
		return nil, nil
	}
	t.Cleanup(func() { capGlob = oldGlob })
	return &calls
}

func TestProbeCapabilities(t *testing.T) {
	fakeCaps(t, []string{"ttyd", "apk", "iw", "tc"}, []string{"/etc/config/acme", "/sys/class/hwmon"}, true)

	caps := ProbeCapabilities()
	if !caps.Binaries["ttyd"] || !caps.Binaries["iw"] || caps.Binaries["uqmi"] {
		t.Fatalf("binaries = %+v", caps.Binaries)
	}
	if !caps.Files["/etc/config/acme"] || caps.Files["/etc/init.d/travelmate"] {
		t.Fatalf("files = %+v", caps.Files)
	}
	if !caps.Features["hwmon_pwm"] {
		t.Fatalf("features = %+v", caps.Features)
	}
	if caps.PM != "apk" {
		t.Fatalf("pm = %q", caps.PM)
	}
	// Every declared dependency appears in the answer, present or not: a
	// missing key is a UI asking a question the endpoint does not answer.
	for _, name := range capabilityBinaries {
		if _, ok := caps.Binaries[name]; !ok {
			t.Errorf("%s missing from binaries", name)
		}
	}
	for _, path := range capabilityFiles {
		if _, ok := caps.Files[path]; !ok {
			t.Errorf("%s missing from files", path)
		}
	}
}

func TestCapabilitiesAreCached(t *testing.T) {
	calls := fakeCaps(t, []string{"apk"}, nil, false)
	first := ProbeCapabilities()
	before := *calls
	second := ProbeCapabilities()
	if *calls != before {
		t.Fatalf("the second probe hit the seams again: %d -> %d", before, *calls)
	}
	if first.PM != second.PM {
		t.Fatalf("cached answer changed: %q vs %q", first.PM, second.PM)
	}
}

func TestCapabilityPackageManager(t *testing.T) {
	fakeCaps(t, []string{"opkg"}, nil, false)
	if caps := ProbeCapabilities(); caps.PM != "opkg" {
		t.Fatalf("pm = %q, want opkg", caps.PM)
	}
	fakeCaps(t, nil, nil, false)
	if caps := ProbeCapabilities(); caps.PM != "" {
		t.Fatalf("pm = %q, want empty", caps.PM)
	}
}

func TestCapabilitiesDoNotInventPaths(t *testing.T) {
	fakeCaps(t, nil, nil, false)
	caps := ProbeCapabilities()
	for path, ok := range caps.Files {
		if ok {
			t.Errorf("%s reported present in an empty system", path)
		}
	}
	if caps.Features["thermal"] {
		t.Error("thermal reported in an empty system")
	}
}
