package modules

import "testing"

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
