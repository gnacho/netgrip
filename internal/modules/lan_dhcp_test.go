package modules

import (
	"testing"
)

// The API carries the lease in minutes both ways. The values are the web
// presets, the stock 12h and the 720h that picking "12 h" used to store.
func TestDHCPLeaseRoundTripMinutes(t *testing.T) {
	for _, tc := range []struct {
		minutes int
		uci     string
	}{
		{60, "60m"},
		{720, "720m"},
		{1440, "24h"},
		{10080, "168h"},
		{43200, "720h"},
	} {
		got := dhcpLeaseString(tc.minutes)
		if got != tc.uci {
			t.Errorf("dhcpLeaseString(%d) = %q, want %q", tc.minutes, got, tc.uci)
		}
		SetUciExecForTest(t, func(...string) ([]byte, error) { return []byte(got + "\n"), nil })
		if back := dhcpLeaseMinutes(); back != tc.minutes {
			t.Errorf("leasetime %q reads back as %d minutes, want %d", got, back, tc.minutes)
		}
	}
	SetUciExecForTest(t, func(...string) ([]byte, error) { return []byte("12h\n"), nil })
	if got := dhcpLeaseMinutes(); got != 720 {
		t.Errorf("stock 12h reads as %d minutes, want 720", got)
	}
}
