package modules

import (
	"fmt"
	"testing"

	"github.com/gnacho/netgrip/internal/executor"
)

// uciSetValue returns the value of the last uci_set op for key.
func uciSetValue(ops []executor.Op, key string) (string, bool) {
	val, ok := "", false
	for _, op := range ops {
		if op.Kind == "uci_set" && len(op.Args) == 2 && op.Args[0] == key {
			val, ok = op.Args[1], true
		}
	}
	return val, ok
}

// TestGuestCreateInfraUsesBridgeAndZoneLabel pins the two invariants fw4 and
// netifd need: the guest interface is backed by a bridge (so every guest
// radio joins) and the forwarding src uses the zone label, not the network
// name (fw4 skips forwards whose src is not a zone name).
func TestGuestCreateInfraUsesBridgeAndZoneLabel(t *testing.T) {
	ops := guestCreateInfraOps("192.168.10.1", guestZoneLabel, "wan")
	if got, _ := uciSetValue(ops, "network.guest.device"); got != guestBridgeName {
		t.Fatalf("network.guest.device = %q, want %q", got, guestBridgeName)
	}
	if got, _ := uciSetValue(ops, "network."+guestBridgeSection+".type"); got != "bridge" {
		t.Fatalf("guest bridge type = %q, want bridge", got)
	}
	if got, _ := uciSetValue(ops, "network."+guestBridgeSection+".name"); got != guestBridgeName {
		t.Fatalf("guest bridge name = %q, want %q", got, guestBridgeName)
	}
	if got, _ := uciSetValue(ops, "network."+guestBridgeSection+".bridge_empty"); got != "1" {
		t.Fatalf("guest bridge bridge_empty = %q, want 1", got)
	}
	zoneName, _ := uciSetValue(ops, "firewall."+guestZoneSection+".name")
	if zoneName != "netgrip-guest" {
		t.Fatalf("guest zone name = %q, want netgrip-guest", zoneName)
	}
	src, _ := uciSetValue(ops, "firewall."+guestFwdName+".src")
	if src != zoneName {
		t.Fatalf("forwarding src = %q, want zone label %q", src, zoneName)
	}
	if src == "guest" {
		t.Fatalf("forwarding src must not be the network name %q", src)
	}
	if got, _ := uciSetValue(ops, "firewall."+guestFwdName+".dest"); got != "wan" {
		t.Fatalf("forwarding dest = %q, want wan", got)
	}
	foundList := false
	for _, op := range ops {
		if op.Kind == "uci_add_list" && len(op.Args) == 2 &&
			op.Args[0] == "firewall."+guestZoneSection+".network" && op.Args[1] == "guest" {
			foundList = true
		}
	}
	if !foundList {
		t.Fatalf("missing firewall zone network list op")
	}
}

// TestGuestReconfOpsUsesReconf pins #1461: guest wireless changes run one
// global wifi reconf instead of reloading the network per radio, which
// disconnected clients on the main WiFi.
func TestGuestReconfOpsUsesReconf(t *testing.T) {
	ops := guestReconfOps([]string{"radio0", "radio1", ""})
	if len(ops) != 1 {
		t.Fatalf("len(ops) = %d, want 1: %+v", len(ops), ops)
	}
	if ops[0].Kind != "wifi_reconf" || len(ops[0].Args) != 0 {
		t.Fatalf("op[0] = %+v, want wifi_reconf with no args", ops[0])
	}
	if got := guestReconfOps(nil); got != nil {
		t.Fatalf("guestReconfOps(nil) = %+v, want nil", got)
	}
}

// TestGuestRepairLegacyInfra covers the migration of installs created by
// older releases and the no-op path on healthy or custom configurations.
func TestGuestRepairLegacyInfra(t *testing.T) {
	t.Run("legacy no bridge and bad forwarding src", func(t *testing.T) {
		ops, netFix, fwFix := guestRepairOps("", false, false, true, "guest", "netgrip-guest", "wan")
		if !netFix || !fwFix {
			t.Fatalf("netFix=%v fwFix=%v, want both true", netFix, fwFix)
		}
		if got, _ := uciSetValue(ops, "network.guest.device"); got != guestBridgeName {
			t.Fatalf("network.guest.device = %q, want %q", got, guestBridgeName)
		}
		if got, _ := uciSetValue(ops, "network."+guestBridgeSection+".name"); got != guestBridgeName {
			t.Fatalf("bridge name = %q, want %q", got, guestBridgeName)
		}
		if got, _ := uciSetValue(ops, "network."+guestBridgeSection+".type"); got != "bridge" {
			t.Fatalf("bridge type = %q, want bridge", got)
		}
		if got, _ := uciSetValue(ops, "network."+guestBridgeSection+".bridge_empty"); got != "1" {
			t.Fatalf("bridge_empty = %q, want 1", got)
		}
		if got, _ := uciSetValue(ops, "firewall."+guestFwdName+".src"); got != "netgrip-guest" {
			t.Fatalf("forwarding src = %q, want netgrip-guest", got)
		}
	})

	t.Run("healthy config is a no-op", func(t *testing.T) {
		ops, netFix, fwFix := guestRepairOps(guestBridgeName, true, true, true, "netgrip-guest", "netgrip-guest", "wan")
		if netFix || fwFix || len(ops) != 0 {
			t.Fatalf("healthy config produced ops=%d netFix=%v fwFix=%v", len(ops), netFix, fwFix)
		}
	})

	t.Run("custom device is respected", func(t *testing.T) {
		ops, netFix, fwFix := guestRepairOps("br-custom", true, true, true, "netgrip-guest", "netgrip-guest", "wan")
		if netFix || fwFix || len(ops) != 0 {
			t.Fatalf("custom device produced ops=%d netFix=%v fwFix=%v", len(ops), netFix, fwFix)
		}
	})

	t.Run("missing bridge section for our bridge is recreated", func(t *testing.T) {
		ops, netFix, _ := guestRepairOps(guestBridgeName, false, false, true, "netgrip-guest", "netgrip-guest", "wan")
		if !netFix {
			t.Fatalf("netFix = false, want true")
		}
		if got, _ := uciSetValue(ops, "network."+guestBridgeSection+".type"); got != "bridge" {
			t.Fatalf("bridge type = %q, want bridge", got)
		}
		if got, _ := uciSetValue(ops, "network."+guestBridgeSection+".bridge_empty"); got != "1" {
			t.Fatalf("bridge_empty = %q, want 1", got)
		}
	})

	t.Run("bridge section without bridge_empty is repaired", func(t *testing.T) {
		ops, netFix, fwFix := guestRepairOps(guestBridgeName, true, false, true, "netgrip-guest", "netgrip-guest", "wan")
		if !netFix || fwFix {
			t.Fatalf("netFix=%v fwFix=%v, want netFix true and fwFix false", netFix, fwFix)
		}
		if got, _ := uciSetValue(ops, "network."+guestBridgeSection+".bridge_empty"); got != "1" {
			t.Fatalf("bridge_empty = %q, want 1", got)
		}
	})

	t.Run("missing forwarding is recreated", func(t *testing.T) {
		ops, _, fwFix := guestRepairOps(guestBridgeName, true, true, false, "", "netgrip-guest", "wan")
		if !fwFix {
			t.Fatalf("fwFix = false, want true")
		}
		if got, _ := uciSetValue(ops, "firewall."+guestFwdName+".src"); got != "netgrip-guest" {
			t.Fatalf("forwarding src = %q, want netgrip-guest", got)
		}
		if got, _ := uciSetValue(ops, "firewall."+guestFwdName+".dest"); got != "wan" {
			t.Fatalf("forwarding dest = %q, want wan", got)
		}
	})
}

// TestGuestSectionName pins the section naming contract between guestOps and
// ProbeGuest: the base section must always exist, extra radios get _N (#315).
func TestGuestSectionName(t *testing.T) {
	if got := guestSectionName(0); got != "netgrip_guest" {
		t.Fatalf("guestSectionName(0) = %q, want netgrip_guest", got)
	}
	if got := guestSectionName(1); got != "netgrip_guest_1" {
		t.Fatalf("guestSectionName(1) = %q, want netgrip_guest_1", got)
	}
	if got := guestSectionName(2); got != "netgrip_guest_2" {
		t.Fatalf("guestSectionName(2) = %q, want netgrip_guest_2", got)
	}
}

// TestPickGuestSubnet covers subnet selection at creation: default, custom,
// collisions (error for requested, auto-pick for the default) and rejection of
// non-private, network/broadcast and malformed addresses.
func TestPickGuestSubnet(t *testing.T) {
	cases := []struct {
		name      string
		requested string
		existing  []string
		want      string
		wantErr   bool
	}{
		{
			name:      "default",
			requested: "",
			want:      "192.168.10.0/24",
		},
		{
			name:      "custom valid",
			requested: "192.168.10.1",
			want:      "192.168.10.0/24",
		},
		{
			name:      "custom valid other private",
			requested: "10.0.0.1",
			want:      "10.0.0.0/24",
		},
		{
			name:      "custom colliding with LAN",
			requested: "192.168.1.1",
			existing:  []string{"192.168.1.0/24"},
			wantErr:   true,
		},
		{
			name:     "default auto-picks past collisions",
			existing: []string{"192.168.10.0/24", "192.168.11.0/24"},
			want:     "192.168.12.0/24",
		},
		{
			name:     "default normalizes non-canonical existing",
			existing: []string{"192.168.10.5/24"},
			want:     "192.168.11.0/24",
		},
		{
			name:      "public IP rejected",
			requested: "8.8.8.8",
			wantErr:   true,
		},
		{
			name:      "network address rejected",
			requested: "192.168.10.0",
			wantErr:   true,
		},
		{
			name:      "broadcast address rejected",
			requested: "192.168.10.255",
			wantErr:   true,
		},
		{
			name:      "loopback rejected",
			requested: "127.0.0.1",
			wantErr:   true,
		},
		{
			name:      "link-local rejected",
			requested: "169.254.1.1",
			wantErr:   true,
		},
		{
			name:      "malformed rejected",
			requested: "not-an-ip",
			wantErr:   true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := pickGuestSubnet(tc.requested, tc.existing...)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("pickGuestSubnet(%q, %v) = %q, want error", tc.requested, tc.existing, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("pickGuestSubnet(%q, %v) error: %v", tc.requested, tc.existing, err)
			}
			if got != tc.want {
				t.Fatalf("pickGuestSubnet(%q, %v) = %q, want %q", tc.requested, tc.existing, got, tc.want)
			}
		})
	}
}

// TestPickGuestSubnetExhausted verifies the auto-pick is bounded: when every
// candidate /24 collides the picker errors instead of looping forever.
func TestPickGuestSubnetExhausted(t *testing.T) {
	var taken []string
	for i := 0; i < guestMaxSubnetTries; i++ {
		taken = append(taken, fmt.Sprintf("192.168.%d.0/24", 10+i))
	}
	if _, err := pickGuestSubnet("", taken...); err == nil {
		t.Fatalf("pickGuestSubnet default with %d collisions = nil error, want error", len(taken))
	}
}

// TestSubnetCIDR pins the ipaddr/netmask to CIDR normalization used to feed
// the collision check.
func TestSubnetCIDR(t *testing.T) {
	cases := []struct {
		ip, mask string
		want     string
	}{
		{"192.168.1.1", "255.255.255.0", "192.168.1.0/24"},
		{"10.0.0.1", "255.255.0.0", "10.0.0.0/16"},
		{"192.168.1.1", "255.0.255.0", ""}, // non-contiguous mask
		{"", "255.255.255.0", ""},
		{"192.168.1.1", "", ""},
	}
	for _, tc := range cases {
		if got := subnetCIDR(tc.ip, tc.mask); got != tc.want {
			t.Fatalf("subnetCIDR(%q, %q) = %q, want %q", tc.ip, tc.mask, got, tc.want)
		}
	}
}

// TestGuestRouterIP ensures a requested host is kept and a picked subnet gets
// its first host as the router address.
func TestGuestRouterIP(t *testing.T) {
	if got := guestRouterIP("192.168.10.5", "192.168.10.0/24"); got != "192.168.10.5" {
		t.Fatalf("guestRouterIP(requested) = %q, want 192.168.10.5", got)
	}
	if got := guestRouterIP("", "192.168.11.0/24"); got != "192.168.11.1" {
		t.Fatalf("guestRouterIP(default) = %q, want 192.168.11.1", got)
	}
}
