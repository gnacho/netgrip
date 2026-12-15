package main

import (
	"encoding/json"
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

// A missing package has to carry what it enables and the command for the
// manager this router has: a bare name leaves the reader where they were
// before running the doctor (#1275).
func TestMissingPackagesCarryPurposeAndInstallCommand(t *testing.T) {
	got := missingPackages([]string{"owut", "nlbwmon"}, "apk")
	if len(got) != 2 {
		t.Fatalf("got %d packages, want 2", len(got))
	}
	if got[0].Name != "owut" || got[0].Install != "apk add owut" {
		t.Fatalf("first package = %+v, want owut with an apk command", got[0])
	}
	if got[0].Purpose == "" {
		t.Fatal("owut has no purpose; a bare name is what this change removes")
	}
	if got[1].Install != "apk add nlbwmon" {
		t.Fatalf("second install = %q", got[1].Install)
	}
	for _, pkg := range got {
		if pkg.Note != "" {
			t.Fatalf("%s carries a note with a manager present: %q", pkg.Name, pkg.Note)
		}
	}
}

func TestMissingPackagesUseOpkgOnOlderFirmware(t *testing.T) {
	got := missingPackages([]string{"qrencode"}, "opkg")
	if len(got) != 1 || got[0].Install != "opkg install qrencode" {
		t.Fatalf("got %+v, want an opkg command", got)
	}
}

// With no package manager the purpose still prints, and the command is
// replaced by the reason: telling somebody to install a package on a
// firmware that cannot is advice nobody can follow.
func TestMissingPackagesSayWhyThereIsNoCommand(t *testing.T) {
	got := missingPackages([]string{"owut"}, "")
	if len(got) != 1 {
		t.Fatalf("got %d packages, want 1", len(got))
	}
	if got[0].Install != "" {
		t.Fatalf("install = %q, want it empty without a manager", got[0].Install)
	}
	if got[0].Note == "" {
		t.Fatal("no note explaining the empty command")
	}
	if got[0].Purpose == "" {
		t.Fatal("the purpose must survive a missing package manager")
	}
}

func TestMissingPackagesIsNilWhenNothingIsMissing(t *testing.T) {
	if got := missingPackages(nil, "apk"); got != nil {
		t.Fatalf("got %+v, want nil so the JSON field is omitted", got)
	}
}

// Every package the doctor checks has to say what it enables, or the
// output goes back to bare names for that one.
func TestEveryOptionalPackageHasAPurpose(t *testing.T) {
	for _, pkg := range optionalPackages {
		if packagePurpose[pkg] == "" {
			t.Errorf("optional package %q has no purpose in packagePurpose", pkg)
		}
	}
}

// missing_tools keeps its shape: the detail is a new field, so anything
// already parsing the JSON is unaffected.
func TestDoctorJSONKeepsMissingToolsAndAddsTheDetail(t *testing.T) {
	info := doctorInfo{
		Missing: []string{"owut"},
		PM:      "apk",
	}
	info.MissingDetail = missingPackages(info.Missing, info.PM)

	data, err := json.Marshal(info)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var back map[string]any
	if err := json.Unmarshal(data, &back); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	tools, ok := back["missing_tools"].([]any)
	if !ok || len(tools) != 1 || tools[0] != "owut" {
		t.Fatalf("missing_tools = %v, want the plain list it always was", back["missing_tools"])
	}
	detail, ok := back["missing_packages"].([]any)
	if !ok || len(detail) != 1 {
		t.Fatalf("missing_packages = %v, want one entry", back["missing_packages"])
	}
	first, _ := detail[0].(map[string]any)
	if first["install"] != "apk add owut" {
		t.Fatalf("install in JSON = %v", first["install"])
	}
}
