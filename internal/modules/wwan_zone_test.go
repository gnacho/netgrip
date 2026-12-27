package modules

import (
	"fmt"
	"strings"
	"testing"
)

// firewallWithWan is the shape `uci show firewall` has on a router that routes.
const firewallWithWan = `firewall.lan=zone
firewall.lan.name='lan'
firewall.wan=zone
firewall.wan.name='wan'
firewall.wan.masq='1'
`

// firewallWithoutWan has zones but none that could carry an uplink: no zone
// named wan and nothing masquerading.
const firewallWithoutWan = `firewall.lan=zone
firewall.lan.name='lan'
firewall.guest=zone
firewall.guest.name='guest'
`

// uciFirewall installs a stub for `uci show firewall` and drops the memoized
// reads, which otherwise survive from whatever ran before for uciShowTTL.
func uciFirewall(t *testing.T, body string, readErr error) {
	t.Helper()
	for _, key := range []string{"ucishow|firewall", "ucishow|network"} {
		InvalidateKey(key)
		t.Cleanup(func() { InvalidateKey(key) })
	}
	SetUciExecForTest(t, func(args ...string) ([]byte, error) {
		if len(args) > 1 && args[0] == "show" && args[1] == "firewall" {
			if readErr != nil {
				return nil, readErr
			}
			return []byte(body), nil
		}
		return nil, fmt.Errorf("uci: Entry not found")
	})
}

// The defect: wanZoneSection returned an empty string both when the firewall
// had no suitable zone and when it could not be read at all, and the create
// path read that empty string as "no zone needed". The interface was then
// created, brought up and reported as the new uplink with no NAT and no
// forwarding, so nothing behind the router reached the internet through it
// while the panel said it had worked (#1568).
//
// The read failure is the realistic half: uciExec goes through deadlineOutput,
// so a slow `uci show firewall` is enough to produce it, and it says nothing
// about whether the zone exists. It almost certainly does.
func TestAFailedFirewallReadIsNotTheSameAsNoZone(t *testing.T) {
	uciFirewall(t, "", fmt.Errorf("uci: deadline exceeded"))
	zone, read := wanZoneSection()
	if read {
		t.Error("a failed read reported as read")
	}
	if zone != "" {
		t.Errorf("zone %q from a failed read", zone)
	}
}

func TestAReadFirewallWithNoSuitableZoneIsReportedAsRead(t *testing.T) {
	uciFirewall(t, firewallWithoutWan, nil)
	zone, read := wanZoneSection()
	if !read {
		t.Error("a successful read reported as failed")
	}
	if zone != "" {
		t.Errorf("zone %q, want none: there is no wan zone and nothing masquerades", zone)
	}
}

func TestTheWanZoneIsFoundWhenItIsThere(t *testing.T) {
	uciFirewall(t, firewallWithWan, nil)
	zone, read := wanZoneSection()
	if !read || zone != "wan" {
		t.Errorf("zone %q read %v, want \"wan\" true", zone, read)
	}
}

// Both halves have to refuse, and say which one it was, because the remedies
// are opposite. Neither may return a zone: returning "" with no error is the
// defect.
func TestNoUplinkIsPlacedOutsideEveryZone(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		readErr    error
		want       string
	}{
		{
			name:    "firewall cannot be read",
			readErr: fmt.Errorf("uci: deadline exceeded"),
			want:    "could not read the firewall configuration",
		},
		{
			name: "firewall has no zone for an uplink",
			body: firewallWithoutWan,
			want: "no wan zone and no masquerading zone",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			uciFirewall(t, tc.body, tc.readErr)
			zone, err := wanZoneForNewUplink("usb0")
			if err == nil {
				t.Fatalf("accepted, returning zone %q: the uplink would have had no NAT", zone)
			}
			if zone != "" {
				t.Errorf("refused but still returned zone %q", zone)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error %q does not contain %q", err, tc.want)
			}
			// Saying no is only useful if it says why it matters and what
			// the interface was.
			if !strings.Contains(err.Error(), "NAT") || !strings.Contains(err.Error(), "usb0") {
				t.Errorf("error %q does not say what would have happened to what", err)
			}
		})
	}
}

func TestAnUplinkGetsTheWanZoneWhenThereIsOne(t *testing.T) {
	uciFirewall(t, firewallWithWan, nil)
	zone, err := wanZoneForNewUplink("usb0")
	if err != nil || zone != "wan" {
		t.Errorf("zone %q err %v, want \"wan\" nil", zone, err)
	}
}

// End to end through the create path, which is where the user met this: the
// gate has to be wired in, not just exist. Both cases return before
// executor.Apply, so nothing is written.
func TestCreatingAUsbUplinkStopsAtTheFirewallGate(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		readErr    error
	}{
		{name: "firewall cannot be read", readErr: fmt.Errorf("uci: deadline exceeded")},
		{name: "firewall has no zone for an uplink", body: firewallWithoutWan},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := fakeSysNet(t, "cdc_ether", true)
			old := sysClassNet
			sysClassNet = root
			t.Cleanup(func() { sysClassNet = old })
			uciFirewall(t, tc.body, tc.readErr)

			_, err := CreateWwan("usb0")
			if err == nil {
				t.Fatal("the uplink was created with no firewall zone and reported as working")
			}
			if !strings.Contains(err.Error(), "firewall") {
				t.Errorf("refused for another reason, so the gate was not reached: %v", err)
			}
		})
	}
}

// Removal is the opposite trade and must not become strict by accident: a
// failed read there costs a dead section name in the zone's network list,
// which fw4 ignores, while refusing would leave the interface in place.
func TestRemovalToleratesAnEmptyZone(t *testing.T) {
	ops := wwanDeleteOps("wanusb", "")
	if len(ops) == 0 {
		t.Fatal("removing with no zone produced no operations: the interface would stay")
	}
	// The reload is still there and is wanted; what must not appear is a write
	// to the firewall configuration naming a zone nobody read.
	for _, op := range ops {
		if op.Kind == "initd" {
			continue
		}
		if strings.Contains(strings.Join(op.Args, " "), "firewall.") {
			t.Errorf("writes to the firewall config with no zone known: %v", op)
		}
	}
}
