package modules

import (
	"path/filepath"
	"strings"
	"testing"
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
			m := &Monitor{wanUp: &down, knownMACs: map[string]bool{}}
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
