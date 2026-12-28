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

const cronSystemLine = "45 5 * * * /etc/init.d/banip reload"

func managedCronTasks(tasks []CronTask) []CronTask {
	var out []CronTask
	for _, task := range tasks {
		if task.Managed {
			out = append(out, task)
		}
	}
	return out
}

// The id is a hash of schedule and command, so the same task added twice
// shares it. Removing one must leave the other.
func TestRemoveCronTaskRemovesOneOfTwoEqualTasks(t *testing.T) {
	cronFixture(t, true, cronSystemLine+"\n")
	for _, desc := range []string{"uno", "dos"} {
		if _, err := AddCronTask("0 4 * * *", "/sbin/reboot", desc); err != nil {
			t.Fatal(err)
		}
	}
	probe, err := RemoveCronTask(cronTaskID("0 4 * * *", "/sbin/reboot"))
	if err != nil {
		t.Fatal(err)
	}
	if got := managedCronTasks(probe.Tasks); len(got) != 1 || got[0].Command != "/sbin/reboot" {
		t.Fatalf("panel tasks left = %+v, want exactly one", got)
	}
	if len(probe.Tasks) != 2 || !strings.Contains(readCrontab(t), cronSystemLine+"\n") {
		t.Fatalf("the system task must stay: %q", readCrontab(t))
	}
}

// Removing a task leaves its description comment behind: it is not deleted,
// since a task added without one may sit under somebody else's comment. The
// next task added without a description must not pick it up.
func TestAddedCronTaskDoesNotInheritALeftoverDescription(t *testing.T) {
	cronFixture(t, true, cronSystemLine+"\n")
	if _, err := AddCronTask("0 3 * * *", "/usr/bin/backup", "copia nocturna"); err != nil {
		t.Fatal(err)
	}
	if _, err := RemoveCronTask(cronTaskID("0 3 * * *", "/usr/bin/backup")); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(readCrontab(t), "# copia nocturna\n") {
		t.Fatalf("the comment is not the panel's to delete: %q", readCrontab(t))
	}
	probe, err := AddCronTask("0 4 * * *", "/sbin/reboot", "")
	if err != nil {
		t.Fatal(err)
	}
	got := managedCronTasks(probe.Tasks)
	if len(got) != 1 || got[0].Command != "/sbin/reboot" {
		t.Fatalf("panel tasks = %+v", got)
	}
	if got[0].Description != "" {
		t.Fatalf("the new task inherited %q from the removed one", got[0].Description)
	}
}

// A task is one line. With a line break inside, the rest lands on a line of
// its own that the panel would not recognise as part of the task.
func TestAddCronTaskRefusesALineBreak(t *testing.T) {
	const before = cronSystemLine + "\n"
	for name, task := range map[string][2]string{
		"newline in the command":         {"0 4 * * *", "/bin/true\n* * * * * /bin/false"},
		"carriage return in the command": {"0 4 * * *", "/bin/true\r/bin/false"},
		"newline in the schedule":        {"0 4 *\n* *", "/bin/true"},
		"newline after the schedule":     {"0 4 * * *\n", "/bin/true"},
	} {
		t.Run(name, func(t *testing.T) {
			cronFixture(t, true, before)
			if _, err := AddCronTask(task[0], task[1], ""); err == nil {
				t.Errorf("schedule %q command %q was accepted", task[0], task[1])
			}
			if got := readCrontab(t); got != before {
				t.Errorf("the crontab changed: %q", got)
			}
		})
	}
}

// A PoE schedule rewrites the same crontab. The blank line that keeps the
// leftover comment apart has to survive it.
func TestPoEScheduleDoesNotHandALeftoverDescriptionToTheNextTask(t *testing.T) {
	cronFixture(t, true, cronSystemLine+"\n")
	if _, err := AddCronTask("0 3 * * *", "/usr/bin/backup", "copia nocturna"); err != nil {
		t.Fatal(err)
	}
	if _, err := RemoveCronTask(cronTaskID("0 3 * * *", "/usr/bin/backup")); err != nil {
		t.Fatal(err)
	}
	if _, err := AddCronTask("0 4 * * *", "/sbin/reboot", ""); err != nil {
		t.Fatal(err)
	}
	if err := writeCronRoot(poeCrontab(readCrontab(t), PoESchedule{Port: "lan1", OnTime: "07:00"})); err != nil {
		t.Fatal(err)
	}
	got := managedCronTasks(ProbeCron().Tasks)
	var reboot *CronTask
	for i := range got {
		if got[i].Command == "/sbin/reboot" {
			reboot = &got[i]
		}
	}
	if reboot == nil {
		t.Fatalf("the reboot task is gone: %+v\n%s", got, readCrontab(t))
	}
	if reboot.Description != "" {
		t.Fatalf("after a PoE schedule the task inherited %q", reboot.Description)
	}
}

// A marker whose task was deleted by hand sits above somebody else's line.
// Only the marker goes: the line under it is not the task it was written for.
func TestRemoveCronTaskKeepsALineThatIsNotItsTask(t *testing.T) {
	id := cronTaskID("0 4 * * *", "/sbin/reboot")
	cronFixture(t, true, cronMarkerPrefix+id+"\n"+cronSystemLine+"\n")
	probe, err := RemoveCronTask(id)
	if err != nil {
		t.Fatal(err)
	}
	if got := readCrontab(t); got != cronSystemLine+"\n" {
		t.Fatalf("crontab = %q, want only the system line", got)
	}
	if len(probe.Tasks) != 1 || probe.Tasks[0].Managed {
		t.Fatalf("probe = %+v, want the system task alone", probe)
	}
}

// The check on the line under the marker must recognise what AddCronTask
// wrote, however the operator spaced the schedule or the command.
func TestRemoveCronTaskRecognisesItsOwnLineWhateverTheSpacing(t *testing.T) {
	const command = `/usr/bin/logger "a  b"`
	for _, schedule := range []string{"0 4 * * *", "0  4 * * *", " 0 4 * * *", "0 4 * * * ", "0\t4 * * *"} {
		cronFixture(t, true, cronSystemLine+"\n")
		if _, err := AddCronTask(schedule, command, "con espacios"); err != nil {
			t.Fatalf("%q: %v", schedule, err)
		}
		probe, err := RemoveCronTask(cronTaskID(schedule, command))
		if err != nil {
			t.Fatalf("%q: %v", schedule, err)
		}
		if len(probe.Tasks) != 1 || probe.Tasks[0].Managed || strings.Contains(readCrontab(t), "logger") {
			t.Fatalf("%q: the task was left behind: %q", schedule, readCrontab(t))
		}
	}
}

// Crontabs written before the blank line was added keep working: the marker
// format is the same, and the task under it is still recognised.
func TestRemoveCronTaskRemovesATaskWrittenWithoutTheBlankLine(t *testing.T) {
	id := cronTaskID("0 4 * * *", "/sbin/reboot")
	cronFixture(t, true, cronSystemLine+"\n# reinicio\n"+cronMarkerPrefix+id+"\n0 4 * * * /sbin/reboot\n")
	if _, err := RemoveCronTask(id); err != nil {
		t.Fatal(err)
	}
	if got := readCrontab(t); got != cronSystemLine+"\n# reinicio\n" {
		t.Fatalf("crontab = %q", got)
	}
}

// A PoE schedule line has an internal marker above it; the cron card must not
// show that marker as if the user had written it (#1681).
func TestPoEScheduleMarkerIsNotItsDescription(t *testing.T) {
	cronFixture(t, true, cronSystemLine+"\n")
	sched := PoESchedule{Port: "lan1", OnTime: "07:00", OffTime: "22:00"}
	if err := writeCronRoot(poeCrontab(readCrontab(t), sched)); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, task := range ProbeCron().Tasks {
		if strings.Contains(task.Command, "poe lan1 ") {
			found = true
			if strings.Contains(task.Description, "netgrip-poe") || task.Description != "" {
				t.Fatalf("description = %q, want no internal marker", task.Description)
			}
		}
	}
	if !found {
		t.Fatalf("no PoE task listed: %+v", ProbeCron().Tasks)
	}
}
