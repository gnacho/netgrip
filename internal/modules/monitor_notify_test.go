package modules

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// pendingNotificationCount is the queue length under its lock.
func pendingNotificationCount() int {
	notifyQueueMu.Lock()
	defer notifyQueueMu.Unlock()
	return len(notifyQueue)
}

func resetNotifyQueue(t *testing.T) {
	t.Helper()
	t.Cleanup(func() {
		notifyQueueMu.Lock()
		notifyQueue = nil
		notifyQueueMu.Unlock()
	})
	notifyQueueMu.Lock()
	notifyQueue = nil
	notifyQueueMu.Unlock()
}

// The WAN down notice is sent when there is no Internet: it used to be lost.
// It is queued and delivered once the connection is back, before the recovery
// notice (#1680).
func TestWanDownNoticeIsQueuedAndDeliveredOnRecovery(t *testing.T) {
	dir := t.TempDir()
	t.Cleanup(SetEmailPathForTest(filepath.Join(dir, "email.json")))
	oldNtfy := ntfyConfigPath
	ntfyConfigPath = filepath.Join(dir, "ntfy.json")
	t.Cleanup(func() { ntfyConfigPath = oldNtfy })
	resetNotifyQueue(t)

	if err := SaveEmailConfig(EmailConfig{Enabled: true, Host: "smtp", From: "a@b", To: "c@d", Security: "none"}); err != nil {
		t.Fatal(err)
	}
	up := true
	var sent []string
	oldSend := emailSend
	emailSend = func(_ EmailConfig, _, body string) error {
		if !up {
			return errors.New("network is unreachable")
		}
		sent = append(sent, body)
		return nil
	}
	t.Cleanup(func() { emailSend = oldSend })

	wanFile := filepath.Join(dir, "wan.json")
	writeWan := func(on bool) {
		doc := `{"interface":[{"interface":"wan","up":false}]}`
		if on {
			doc = `{"interface":[{"interface":"wan","up":true,"route":[{"target":"0.0.0.0","mask":0,"nexthop":"192.0.2.1"}]}]}`
		}
		if err := os.WriteFile(wanFile, []byte(doc), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeWan(true)
	fakePoETools(t, map[string]string{"ubus": `[ "$2 $3" = "network.interface dump" ] || exit 4
cat ` + wanFile + "\n"})
	SetUciExecForTest(t, func(...string) ([]byte, error) { return nil, errors.New("no uci in test") })
	SetGatewaySSHForTest(t, func(string) (string, error) { return "", nil })
	SetClientsSeamsForTest(t, ClientsSeams{
		LeaseFile:      filepath.Join(dir, "missing.leases"),
		ArpFile:        filepath.Join(dir, "missing.arp"),
		BridgeFdb:      func() map[string][]string { return nil },
		ProbeMode:      func() *ModeProbe { return &ModeProbe{Mode: "router"} },
		ServiceEnabled: func(string) bool { return false },
		CableBlocked:   func() map[string]bool { return nil },
		ClientMetaPath: filepath.Join(dir, "meta.json"),
	})

	m := &Monitor{}
	m.check() // learns the WAN is up; nothing is announced

	up = false
	writeWan(false)
	m.check()
	if len(sent) != 0 {
		t.Fatalf("a notice got out with no route: %q", sent)
	}
	if got := pendingNotificationCount(); got != 1 {
		t.Fatalf("queued = %d, want the lost WAN down notice", got)
	}

	up = true
	writeWan(true)
	m.check()
	if len(sent) != 2 || !strings.Contains(sent[0], "WAN down") || !strings.Contains(sent[1], "WAN recovered") {
		t.Fatalf("sent on recovery = %q, want WAN down then WAN recovered", sent)
	}
	if got := pendingNotificationCount(); got != 0 {
		t.Fatalf("queued after recovery = %d, want 0", got)
	}
}

// A send that still fails leaves the notice queued for the next flush.
func TestPendingNotificationsStayQueuedWhileSendingFails(t *testing.T) {
	dir := t.TempDir()
	t.Cleanup(SetEmailPathForTest(filepath.Join(dir, "email.json")))
	oldNtfy := ntfyConfigPath
	ntfyConfigPath = filepath.Join(dir, "ntfy.json")
	t.Cleanup(func() { ntfyConfigPath = oldNtfy })
	resetNotifyQueue(t)
	if err := SaveEmailConfig(EmailConfig{Enabled: true, Host: "smtp", From: "a@b", To: "c@d", Security: "none"}); err != nil {
		t.Fatal(err)
	}
	oldSend := emailSend
	emailSend = func(_ EmailConfig, _, _ string) error { return errors.New("still down") }
	t.Cleanup(func() { emailSend = oldSend })

	notifyAll("NetGrip", "one", "one", false)
	if got := pendingNotificationCount(); got != 1 {
		t.Fatalf("queued = %d, want 1", got)
	}
	flushPendingNotifications()
	if got := pendingNotificationCount(); got != 1 {
		t.Fatalf("queued after a failed flush = %d, want 1", got)
	}

	emailSend = func(_ EmailConfig, _, body string) error {
		if body != "one" {
			t.Fatalf("delivered %q, want the queued notice", body)
		}
		return nil
	}
	flushPendingNotifications()
	if got := pendingNotificationCount(); got != 0 {
		t.Fatalf("queued after a successful flush = %d, want 0", got)
	}
}

// New client notices went out one after another with the monitor lock held,
// delaying the monitor loop and every notice behind them (#1680).
func TestNewClientNoticesAreSentWithoutTheMonitorLock(t *testing.T) {
	r := newSeenRig(t)
	resetNotifyQueue(t)
	r.tick(seenA) // learn who is there

	heldDuringSend := false
	oldSend := emailSend
	emailSend = func(_ EmailConfig, _, body string) error {
		if strings.Contains(body, "New client") {
			if r.m.mu.TryLock() {
				r.m.mu.Unlock()
			} else {
				heldDuringSend = true
			}
		}
		r.sent = append(r.sent, body)
		return nil
	}
	t.Cleanup(func() { emailSend = oldSend })

	r.want("a new one joins", r.tick(seenA, seenB), seenB)
	if heldDuringSend {
		t.Fatal("the new client notice was sent with the monitor lock held")
	}
}
