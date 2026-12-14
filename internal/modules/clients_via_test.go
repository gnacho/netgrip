package modules

import (
	"path/filepath"
	"testing"
)

// The case that produced the complaint (#1243): on the gateway, a wireless
// client of another AP is learned on the uplink port, so the FDB alone makes
// it look wired. Measured on the house gateway: all 32 associated stations
// also appear in its FDB. usteer is what tells them apart.
func TestListClientsMarksWirelessClientsBehindAnAP(t *testing.T) {
	dir := t.TempDir()
	SetClientsSeamsForTest(t, ClientsSeams{
		LeaseFile: filepath.Join(dir, "missing.leases"),
		ArpFile:   filepath.Join(dir, "missing.arp"),
		// Port 5 is the wire towards an AP; the MAC is a wireless station
		// that AP reports to usteer.
		BridgeFdb: func() map[string][]string {
			return map[string][]string{
				"lan5": {"aa:bb:cc:dd:ee:01"},
				"lan1": {"aa:bb:cc:dd:ee:02"}, // a real wired device
			}
		},
		ProbeMode:      func() *ModeProbe { return &ModeProbe{Mode: "router"} },
		ServiceEnabled: func(string) bool { return true },
		CableBlocked:   func() map[string]bool { return nil },
		ClientMetaPath: filepath.Join(dir, "meta.json"),
	})

	prevUsteer := usteerNetworkFn
	t.Cleanup(func() { usteerNetworkFn = prevUsteer })
	usteerNetworkFn = func() ([]UsteerAP, error) {
		return []UsteerAP{
			{Freq: 5180, Clients: []UsteerClient{{MAC: "AA:BB:CC:DD:EE:01", Signal: -52}}},
		}, nil
	}

	clients := ListClients("")
	byMAC := map[string]Client{}
	for _, c := range clients {
		byMAC[c.MAC] = c
	}

	behindAP, ok := byMAC["aa:bb:cc:dd:ee:01"]
	if !ok {
		t.Fatal("the client behind the AP disappeared from the list")
	}
	if behindAP.Via != "wireless-ap" {
		t.Errorf("Via = %q, want wireless-ap: it is a wireless station, not a wired one", behindAP.Via)
	}
	if behindAP.ViaBand != "5g" {
		t.Errorf("ViaBand = %q, want 5g", behindAP.ViaBand)
	}
	// Type stays cable on purpose: blocking it from here goes through the
	// firewall, which is the mechanism that works for a client this router
	// does not terminate itself.
	if behindAP.Type != "cable" {
		t.Errorf("Type = %q, want cable (blocking goes through the firewall)", behindAP.Type)
	}

	wired, ok := byMAC["aa:bb:cc:dd:ee:02"]
	if !ok {
		t.Fatal("the wired client disappeared from the list")
	}
	if wired.Via != "" {
		t.Errorf("the wired client got Via = %q, want empty", wired.Via)
	}
}

// Without usteer there is no source that can tell a wireless client behind an
// AP from a wired one, so the listing must keep its previous behaviour rather
// than guess in the other direction.
func TestListClientsWithoutUsteerLeavesWiredAlone(t *testing.T) {
	dir := t.TempDir()
	SetClientsSeamsForTest(t, ClientsSeams{
		LeaseFile:      filepath.Join(dir, "missing.leases"),
		ArpFile:        filepath.Join(dir, "missing.arp"),
		BridgeFdb:      func() map[string][]string { return map[string][]string{"lan5": {"aa:bb:cc:dd:ee:01"}} },
		ProbeMode:      func() *ModeProbe { return &ModeProbe{Mode: "router"} },
		ServiceEnabled: func(string) bool { return true },
		CableBlocked:   func() map[string]bool { return nil },
		ClientMetaPath: filepath.Join(dir, "meta.json"),
	})

	prevUsteer := usteerNetworkFn
	t.Cleanup(func() { usteerNetworkFn = prevUsteer })
	usteerNetworkFn = func() ([]UsteerAP, error) { return nil, errNoUsteer }

	for _, c := range ListClients("") {
		if c.Via != "" {
			t.Errorf("client %s got Via=%q with no usteer to prove it", c.MAC, c.Via)
		}
	}
}
