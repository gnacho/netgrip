package modules

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A package manager that never answers ends the job at its deadline, and the
// next install gets in.
func TestHungInstallGivesTheTurnBack(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "opkg"), []byte("#!/bin/sh\nwhile :; do :; done\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	prev := deadlineAction
	deadlineAction = 500 * time.Millisecond
	t.Cleanup(func() { deadlineAction = prev })

	for range 2 {
		if _, err := StartInstallPackages([]string{"sqm-scripts"}); err != nil {
			t.Fatal(err)
		}
		if err := PackagesBusy(); err == nil {
			t.Error("the running job does not have the turn")
		}
		for end := time.Now().Add(10 * time.Second); JobStatus().Phase != InstallPhaseError; time.Sleep(5 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("job = %+v, want it ended by the deadline", JobStatus())
			}
		}
	}
}
