package modules

import (
	"slices"
	"strings"
	"testing"
)

// The shaping set is deliberate: tc-tiny carries the binary, the qdiscs live
// in kmod-sched-core and the ingress policer is its own package. ip-full is
// not here on purpose (bigger, and it replaces the ip the firmware ships).
func TestShapingPackagesIsTheMinimalSet(t *testing.T) {
	want := []string{"tc-tiny", "kmod-sched-core", "kmod-sched-act-police"}
	if !slices.Equal(ShapingPackages, want) {
		t.Fatalf("ShapingPackages = %v, want %v", ShapingPackages, want)
	}
	for _, p := range ShapingPackages {
		if strings.Contains(p, "ip-full") {
			t.Fatalf("ip-full is not the shaping package: %v", ShapingPackages)
		}
	}
}

// Applying a limit without tc must say what is missing without naming a
// package the operator would have to hunt for elsewhere.
func TestApplyClientLimitsWithoutTcSaysWhatIsMissing(t *testing.T) {
	prev := tcReady
	tcReady = func() bool { return false }
	defer func() { tcReady = prev }()
	_, _, err := ApplyClientLimits(nil)
	if err == nil || !strings.Contains(err.Error(), "shaping support") {
		t.Fatalf("err = %v, want a message about the shaping support", err)
	}
}
