package modules

import (
	"path/filepath"
	"testing"
	"time"
)

// quotaTick called notifyAll with quotaMu held, so a slow channel blocked
// quota reads and writes for the whole send (#1680).
func TestQuotaNoticeGoesOutWithTheLockReleased(t *testing.T) {
	dir, clock := setupQuotaTick(t, "2027-08-10", "2027-08")
	clock.now, clock.ok = time.Date(2027, 8, 10, 12, 0, 0, 0, time.UTC), true
	t.Cleanup(SetEmailPathForTest(filepath.Join(dir, "email.json")))
	oldNtfy := ntfyConfigPath
	ntfyConfigPath = filepath.Join(dir, "ntfy.json")
	t.Cleanup(func() { ntfyConfigPath = oldNtfy })
	resetNotifyQueue(t)
	if err := SaveEmailConfig(EmailConfig{Enabled: true, Host: "smtp", From: "a@b", To: "c@d", Security: "none"}); err != nil {
		t.Fatal(err)
	}
	// Both quotas notify as soon as their limit is crossed.
	if err := saveQuotaConfig(map[string]Quota{
		quotaDailyMAC:   {MAC: quotaDailyMAC, IP: "192.168.1.50", Period: "daily", Limit: 1, Action: "notify"},
		quotaMonthlyMAC: {MAC: quotaMonthlyMAC, IP: "192.168.1.60", Period: "monthly", Limit: 1, Action: "notify"},
	}); err != nil {
		t.Fatal(err)
	}
	oldSend := emailSend
	var sent []string
	held := false
	emailSend = func(_ EmailConfig, _, body string) error {
		if quotaMu.TryLock() {
			quotaMu.Unlock()
		} else {
			held = true
		}
		sent = append(sent, body)
		return nil
	}
	t.Cleanup(func() { emailSend = oldSend })

	quotaTick()
	if len(sent) == 0 {
		t.Fatal("no quota notice was sent")
	}
	if held {
		t.Fatal("notifyAll ran with quotaMu held, blocking quota reads and writes")
	}
}
