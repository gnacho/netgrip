package modules

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// cronFixture points the crontab and the cron service script at a temp dir.
// withService says whether the router has cron at all; an empty crontab
// leaves the file missing, which is how a fresh install looks.
func cronFixture(t *testing.T, withService bool, crontab string) {
	t.Helper()
	dir := t.TempDir()
	oldRoot, oldInit := cronRootPath, cronInitPath
	cronRootPath = filepath.Join(dir, "crontabs", "root")
	cronInitPath = filepath.Join(dir, "init.d", "cron")
	t.Cleanup(func() { cronRootPath, cronInitPath = oldRoot, oldInit })
	for _, p := range []string{cronRootPath, cronInitPath} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if withService {
		// Not executable on purpose: the restart after a write must not run
		// anything in a test.
		if err := os.WriteFile(cronInitPath, []byte("#!/bin/sh\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if crontab != "" {
		if err := os.WriteFile(cronRootPath, []byte(crontab), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func readCrontab(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(cronRootPath)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// A fresh install has the cron service and no crontab: that is an empty list
// the operator can add to, not a router without cron.
func TestProbeCronWithoutACrontabIsAnEmptyList(t *testing.T) {
	cronFixture(t, true, "")
	probe := ProbeCron()
	if !probe.Applicable {
		t.Fatal("a router with the cron service and no crontab must be applicable")
	}
	if probe.Tasks == nil || len(probe.Tasks) != 0 {
		t.Fatalf("tasks = %#v, want an empty list", probe.Tasks)
	}
}

func TestAddCronTaskCreatesTheFirstCrontab(t *testing.T) {
	cronFixture(t, true, "")
	probe, err := AddCronTask("0 4 * * *", "/sbin/reboot", "")
	if err != nil {
		t.Fatalf("the first task must create the crontab: %v", err)
	}
	if !probe.Applicable || len(probe.Tasks) != 1 || !probe.Tasks[0].Managed || probe.Tasks[0].Command != "/sbin/reboot" {
		t.Fatalf("probe = %+v", probe)
	}
	want := cronMarkerPrefix + cronTaskID("0 4 * * *", "/sbin/reboot") + "\n0 4 * * * /sbin/reboot\n"
	if got := readCrontab(t); got != want {
		t.Fatalf("crontab = %q, want %q", got, want)
	}
}

// The service says whether there is cron, not the file: a leftover crontab on
// a router without crond is not a working cron, and nothing is written there.
func TestCronWithoutTheServiceIsNotApplicable(t *testing.T) {
	cronFixture(t, false, "")
	if probe := ProbeCron(); probe.Applicable || probe.Tasks == nil {
		t.Fatalf("no service and no crontab: probe = %+v", probe)
	}
	if _, err := AddCronTask("0 4 * * *", "/sbin/reboot", ""); err == nil {
		t.Fatal("adding a task without the cron service must be refused")
	}
	if _, err := os.Stat(cronRootPath); !os.IsNotExist(err) {
		t.Fatalf("a crontab was written on a router without cron: %v", err)
	}

	const leftover = "0 4 * * * /usr/bin/logger backup\n"
	cronFixture(t, false, leftover)
	if probe := ProbeCron(); probe.Applicable {
		t.Fatalf("a crontab without the service: probe = %+v", probe)
	}
	if _, err := AddCronTask("0 4 * * *", "/sbin/reboot", ""); err == nil {
		t.Fatal("adding a task without the cron service must be refused")
	}
	if got := readCrontab(t); got != leftover {
		t.Fatalf("crontab = %q, want it untouched", got)
	}
}

// Only a missing file is an empty crontab. Any other read error stays an
// error, or the write would replace a crontab that could not be read.
func TestAddCronTaskDoesNotOverwriteAnUnreadableCrontab(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads any file")
	}
	const existing = "0 4 * * * /usr/bin/logger backup\n"
	cronFixture(t, true, existing)
	if err := os.Chmod(cronRootPath, 0); err != nil {
		t.Fatal(err)
	}
	_, err := AddCronTask("0 5 * * *", "/sbin/reboot", "")
	if err == nil || !strings.Contains(err.Error(), "cannot read the crontab") {
		t.Fatalf("err = %v, want a read error", err)
	}
	if err := os.Chmod(cronRootPath, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := readCrontab(t); got != existing {
		t.Fatalf("crontab = %q, want it untouched", got)
	}
}

func TestParseCrontab(t *testing.T) {
	data := `SHELL=/bin/sh
# backup diario
0 4 * * * /usr/bin/logger backup
# netgrip-cron-abc123
30 2 * * 1 /usr/bin/logger weekly
*/5 * * * * /sbin/netgrip -restore-fdb
`
	tasks := parseCrontab(data)
	if len(tasks) != 3 {
		t.Fatalf("got %d tasks, want 3: %+v", len(tasks), tasks)
	}
	// First: system task (no marker), with its description.
	if tasks[0].Managed || tasks[0].Schedule != "0 4 * * *" || tasks[0].Description != "backup diario" {
		t.Fatalf("task0 = %+v", tasks[0])
	}
	// Second: created by the panel, flagged and with its id.
	if !tasks[1].Managed || tasks[1].ID != "abc123" {
		t.Fatalf("task1 = %+v", tasks[1])
	}
	// Third: system again.
	if tasks[2].Managed {
		t.Fatalf("task2 should be system: %+v", tasks[2])
	}
}

func TestValidCronSchedule(t *testing.T) {
	for _, ok := range []string{"0 4 * * *", "*/5 * * * *", "0 0 1,15 * 1-5"} {
		if err := validCronSchedule(ok); err != nil {
			t.Fatalf("%q should be valid: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "0 4 * *", "0 4 * * * *", "0 4; rm -rf / * *", "@reboot"} {
		if err := validCronSchedule(bad); err == nil {
			t.Fatalf("%q should be rejected", bad)
		}
	}
}
