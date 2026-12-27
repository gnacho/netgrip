package modules

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Email alone is enough for the monitor to watch the WAN, and an incomplete or
// disabled email config is not a channel (#1581).
func TestMonitorNotifiesWithEmailOnly(t *testing.T) {
	complete := EmailConfig{Enabled: true, Host: "smtp", From: "a@b", To: "c@d", Security: "none"}
	disabled, noHost, noRecipient := complete, complete, complete
	disabled.Enabled = false
	noHost.Host = ""
	noRecipient.To = ""

	cases := []struct {
		name string
		cfg  EmailConfig
		want int
	}{
		{"complete", complete, 1},
		{"disabled", disabled, 0},
		{"no host", noHost, 0},
		{"no recipient", noRecipient, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			t.Cleanup(SetEmailPathForTest(filepath.Join(dir, "email.json")))
			oldNtfy := ntfyConfigPath
			ntfyConfigPath = filepath.Join(dir, "ntfy.json")
			t.Cleanup(func() { ntfyConfigPath = oldNtfy })
			oldSeen := seenClientsPath
			seenClientsPath = filepath.Join(dir, "seen-clients.json")
			t.Cleanup(func() { seenClientsPath = oldSeen })
			t.Cleanup(func() { emailSend = SendEmail })
			var sent []string
			emailSend = func(_ EmailConfig, _, body string) error {
				sent = append(sent, body)
				return nil
			}
			if err := SaveEmailConfig(c.cfg); err != nil {
				t.Fatal(err)
			}
			if got := anyChannelEnabled(); got != (c.want > 0) {
				t.Errorf("anyChannelEnabled = %v, want %v", got, c.want > 0)
			}

			// The WAN is up now and was down on the previous tick.
			fakePoETools(t, map[string]string{"ubus": `[ "$2 $3" = "network.interface dump" ] || exit 4
echo '{"interface":[{"interface":"wan","up":true,"route":[{"target":"0.0.0.0","mask":0,"nexthop":"192.0.2.1"}]}]}'
`})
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
			down := false
			m := &Monitor{wanUp: &down}
			m.check()

			if len(sent) != c.want {
				t.Fatalf("emails sent = %v, want %d", sent, c.want)
			}
			if c.want > 0 && !strings.Contains(sent[0], "WAN recovered") {
				t.Fatalf("email = %q, want the WAN recovery", sent[0])
			}
		})
	}
}

// #1785: a device that leaves the network and comes back is not announced as
// new again, a device never seen before still is, and the seen set survives a
// restart of the monitor.
func TestNewClientNotAnnouncedAgainAfterReconnect(t *testing.T) {
	dir := t.TempDir()
	t.Cleanup(SetEmailPathForTest(filepath.Join(dir, "email.json")))
	oldNtfy := ntfyConfigPath
	ntfyConfigPath = filepath.Join(dir, "ntfy.json")
	t.Cleanup(func() { ntfyConfigPath = oldNtfy })
	oldSeen := seenClientsPath
	seenClientsPath = filepath.Join(dir, "seen-clients.json")
	t.Cleanup(func() { seenClientsPath = oldSeen })
	oldEmailSend := emailSend
	t.Cleanup(func() { emailSend = oldEmailSend })
	var sent []string
	emailSend = func(_ EmailConfig, _, body string) error {
		sent = append(sent, body)
		return nil
	}
	if err := SaveEmailConfig(EmailConfig{Enabled: true, Host: "smtp", From: "a@b", To: "c@d", Security: "none"}); err != nil {
		t.Fatal(err)
	}

	exp := strconv.FormatInt(time.Now().Add(6*time.Hour).Unix(), 10)
	const laptop = "aa:00:00:00:00:11"
	const phone = "aa:00:00:00:00:12"
	const stranger = "aa:00:00:00:00:13"
	leaseLines := map[string]string{
		laptop:   exp + " " + laptop + " 192.168.1.11 laptop *\n",
		phone:    exp + " " + phone + " 192.168.1.12 phone *\n",
		stranger: exp + " " + stranger + " 192.168.1.13 tablet *\n",
	}
	leaseFile := filepath.Join(dir, "dhcp.leases")
	var online []string
	// setOnline makes exactly these devices connected: a lease for each, and
	// the bridge FDB knows them on lan1.
	setOnline := func(macs ...string) {
		online = macs
		var b strings.Builder
		for _, mac := range macs {
			b.WriteString(leaseLines[mac])
		}
		if err := os.WriteFile(leaseFile, []byte(b.String()), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	SetClientsSeamsForTest(t, ClientsSeams{
		LeaseFile: leaseFile,
		ArpFile:   filepath.Join(dir, "missing.arp"),
		BridgeFdb: func() map[string][]string {
			if len(online) == 0 {
				return map[string][]string{}
			}
			return map[string][]string{"lan1": online}
		},
		ProbeMode:       func() *ModeProbe { return &ModeProbe{Mode: "router"} },
		ServiceEnabled:  func(string) bool { return true },
		CableBlocked:    func() map[string]bool { return nil },
		ClientMetaPath:  filepath.Join(dir, "meta.json"),
		QuotaConfigFile: filepath.Join(dir, "quota.json"),
		QuotaStateFile:  filepath.Join(dir, "quota-state.json"),
	})
	oldBridge := lanBridgeFn
	lanBridgeFn = func() string { return "br-lan" }
	t.Cleanup(func() { lanBridgeFn = oldBridge })
	oldUsteer := usteerNetworkFn
	usteerNetworkFn = func() ([]UsteerAP, error) { return nil, errNoUsteer }
	t.Cleanup(func() { usteerNetworkFn = oldUsteer })

	m := &Monitor{}

	// First run after the update: learns the connected devices, announces none.
	setOnline(laptop, phone)
	m.checkNewClients()
	if len(sent) != 0 {
		t.Fatalf("first run announced %v, want no announcement", sent)
	}

	// The phone leaves and comes back: it is not new.
	setOnline(laptop)
	m.checkNewClients()
	setOnline(laptop, phone)
	m.checkNewClients()
	if len(sent) != 0 {
		t.Fatalf("phone reconnecting was announced as new: %v", sent)
	}

	// A device never seen before is still announced.
	setOnline(laptop, phone, stranger)
	m.checkNewClients()
	if len(sent) != 1 || !strings.Contains(sent[0], stranger) {
		t.Fatalf("new device announcements = %v, want one for %s", sent, stranger)
	}

	// After a restart of the monitor the seen set is read back from disk: the
	// phone leaves and comes back again and is still not announced.
	m = &Monitor{}
	setOnline(laptop)
	m.checkNewClients()
	setOnline(laptop, phone, stranger)
	m.checkNewClients()
	if len(sent) != 1 {
		t.Fatalf("after restart announcements = %v, want only the first stranger", sent)
	}
}
