package modules

import "testing"

func TestKickClientRejectsBadMAC(t *testing.T) {
	for _, bad := range []string{"", "not-a-mac", "aa:bb:cc:dd:ee", "aa-bb-cc-dd-ee-ff", "zz:bb:cc:dd:ee:ff", "aa:bb:cc:dd:ee:ff:00"} {
		if err := KickClient(bad, ""); err == nil {
			t.Fatalf("%q should be rejected before touching ubus", bad)
		}
	}
}

func TestIsMACAddress(t *testing.T) {
	for _, ok := range []string{"aa:bb:cc:dd:ee:ff", "00:11:22:33:44:55"} {
		if !isMACAddress(ok) {
			t.Fatalf("%q should be a valid MAC", ok)
		}
	}
	for _, bad := range []string{"AA:BB:CC:DD:EE:FF", "aa:bb:cc:dd:ee", "a:b:c:d:e:f", "aa:bb:cc:dd:ee:gg"} {
		if isMACAddress(bad) {
			t.Fatalf("%q should not be a valid lowercased MAC", bad)
		}
	}
}
