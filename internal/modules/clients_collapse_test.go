package modules

import "testing"

// A client reported by two interfaces at once (roaming) must stay as one
// row, and the row kept is the one that carries the association (#1002).
func TestCollapseByMACKeepsOneRowPerDevice(t *testing.T) {
	in := []Client{
		{MAC: "c0:1c:6a:6f:53:d9", Type: "wifi5", Iface: "phy2-ap0", IP: "192.168.1.77"},
		{MAC: "c0:1c:6a:6f:53:d9", Type: "wifi5", Iface: "phy3-ap0", IP: "192.168.1.77", Signal: -55, RxBytes: 100, TxBytes: 200},
		{MAC: "c0:1c:6a:6f:53:d9", Type: "wifi5", Iface: "phy3-ap0", IP: "192.168.1.77", Signal: -55, RxBytes: 10, TxBytes: 20},
		{MAC: "aa:bb:cc:dd:ee:ff", Type: "cable", Iface: "lan2", IP: "192.168.1.10"},
	}
	got := collapseByMAC(in)
	if len(got) != 2 {
		t.Fatalf("got %d rows, want 2: %#v", len(got), got)
	}
	if got[0].MAC != "c0:1c:6a:6f:53:d9" || got[0].Iface != "phy3-ap0" || got[0].Signal != -55 {
		t.Fatalf("kept the wrong row for the phone: %#v", got[0])
	}
	if got[0].RxBytes != 100 {
		t.Fatalf("tie-break should keep the row with more traffic, got %d", got[0].RxBytes)
	}
	if got[1].MAC != "aa:bb:cc:dd:ee:ff" || got[1].Type != "cable" {
		t.Fatalf("wired row changed: %#v", got[1])
	}
}

// A wireless association wins over the same MAC learned in the bridge FDB.
func TestCollapseByMACPrefersWireless(t *testing.T) {
	in := []Client{
		{MAC: "aa:bb:cc:dd:ee:ff", Type: "cable", Iface: "lan3", IP: "192.168.1.20", RxBytes: 9000, TxBytes: 9000},
		{MAC: "aa:bb:cc:dd:ee:ff", Type: "wifi24", Iface: "phy2-ap0", IP: "192.168.1.20", Signal: -48},
	}
	got := collapseByMAC(in)
	if len(got) != 1 {
		t.Fatalf("got %d rows, want 1", len(got))
	}
	if got[0].Type != "wifi24" || got[0].Signal != -48 {
		t.Fatalf("wireless association should win, got %#v", got[0])
	}
}

func TestCollapseByMACLeavesSingleRowsAlone(t *testing.T) {
	in := []Client{{MAC: "aa:bb:cc:dd:ee:01"}, {MAC: "aa:bb:cc:dd:ee:02"}}
	got := collapseByMAC(in)
	if len(got) != 2 {
		t.Fatalf("got %d rows, want 2", len(got))
	}
}
