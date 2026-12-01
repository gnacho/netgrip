package main

import (
	"strings"
	"testing"

	"github.com/gnacho/netgrip/internal/modules"
)

// The report line is what users paste into docs/HARDWARE_MATRIX.md: its
// fields and their order are part of the contract, so they are pinned here.
func TestDoctorReportLineHasEveryFieldInAFixedOrder(t *testing.T) {
	info := doctorInfo{
		Model:    "Flint 2",
		Target:   "mediatek/filogic",
		Arch:     "aarch64_cortex-a53",
		OpenWrt:  "24.10.1",
		RAMMB:    1024,
		Version:  "1.2.3",
		Missing:  []string{"owut", "sqm-scripts"},
		SelfTest: modules.SelfTestResult{Checks: []modules.SelfTestCheck{{Key: "gateway", OK: true}, {Key: "wan", OK: true}, {Key: "dns", OK: false}}},
	}
	got := doctorReportLine(info)
	want := "model=Flint 2 target=mediatek/filogic arch=aarch64_cortex-a53 openwrt=24.10.1 " +
		"ram=1024 MB netgrip=1.2.3 selftest=2/3 missing=owut, sqm-scripts"
	if got != want {
		t.Fatalf("report line:\n got %q\nwant %q", got, want)
	}
}

// A router without /etc/openwrt_release or /proc/meminfo must produce a line
// that says so, not a line full of zeros that looks like real data.
func TestDoctorReportLineSaysUnknownInsteadOfInventingValues(t *testing.T) {
	got := doctorReportLine(doctorInfo{Version: "1.2.3"})
	for _, want := range []string{"model=unknown", "target=unknown", "arch=unknown", "openwrt=unknown", "ram=unknown", "selftest=not run", "missing=none"} {
		if !strings.Contains(got, want) {
			t.Fatalf("%q does not contain %q", got, want)
		}
	}
}

func TestDoctorPackageCheckDoesNotPanicWithoutAPackageManager(t *testing.T) {
	// On a dev machine there is neither apk nor opkg; the check must answer
	// false, not fail the whole command.
	_ = packageInstalled("definitely-not-a-package")
}
