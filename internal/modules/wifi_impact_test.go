package modules

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/gnacho/netgrip/internal/ubus"
)

// Only the network the browser is actually on can cut its link, so the rules
// are a table: what the edit touches against where the browser sits.
func TestAssessWifiImpact(t *testing.T) {
	assocs := []WifiAssociation{
		{Section: "default_radio0", SSID: "Casa", MACs: []string{"aa:bb:cc:dd:ee:01", "aa:bb:cc:dd:ee:02"}},
		{Section: "default_radio1", SSID: "Casa", MACs: []string{"aa:bb:cc:dd:ee:03"}},
		{Section: "guest_radio0", SSID: "Invitados", MACs: []string{"aa:bb:cc:dd:ee:09"}},
	}

	cases := []struct {
		name    string
		req     WifiImpactRequest
		mac     string
		onWifi  bool
		cuts    bool
		reasons []string
		section string
	}{
		{
			name:    "renaming the network this browser is on cuts it",
			req:     WifiImpactRequest{Sections: []string{"default_radio0"}, NextSSID: "CasaNueva"},
			mac:     "aa:bb:cc:dd:ee:01",
			onWifi:  true,
			cuts:    true,
			reasons: []string{WifiImpactSSID},
			section: "default_radio0",
		},
		{
			name:    "the same SSID across radios: editing the other band still cuts it",
			req:     WifiImpactRequest{Sections: []string{"default_radio0", "default_radio1"}, NextSSID: "Casa2"},
			mac:     "aa:bb:cc:dd:ee:03",
			onWifi:  true,
			cuts:    true,
			reasons: []string{WifiImpactSSID},
			section: "default_radio1",
		},
		{
			name:    "changing the key cuts it",
			req:     WifiImpactRequest{Sections: []string{"default_radio0"}, SecurityChanges: true},
			mac:     "aa:bb:cc:dd:ee:01",
			onWifi:  true,
			cuts:    true,
			reasons: []string{WifiImpactSecurity},
			section: "default_radio0",
		},
		{
			name:    "turning the network off cuts it",
			req:     WifiImpactRequest{Sections: []string{"default_radio0"}, Disables: true},
			mac:     "aa:bb:cc:dd:ee:01",
			onWifi:  true,
			cuts:    true,
			reasons: []string{WifiImpactDisabled},
			section: "default_radio0",
		},
		{
			name:    "everything at once reports every reason",
			req:     WifiImpactRequest{Sections: []string{"default_radio0"}, NextSSID: "Otra", SecurityChanges: true, Disables: true},
			mac:     "aa:bb:cc:dd:ee:01",
			onWifi:  true,
			cuts:    true,
			reasons: []string{WifiImpactDisabled, WifiImpactSSID, WifiImpactSecurity},
			section: "default_radio0",
		},
		{
			name:    "editing the guest network from the main one does not cut it",
			req:     WifiImpactRequest{Sections: []string{"guest_radio0"}, NextSSID: "Invitados2", SecurityChanges: true},
			mac:     "aa:bb:cc:dd:ee:01",
			onWifi:  true,
			cuts:    false,
			reasons: []string{},
			section: "default_radio0",
		},
		{
			name:    "saving without touching the name or key does not cut it",
			req:     WifiImpactRequest{Sections: []string{"default_radio0"}},
			mac:     "aa:bb:cc:dd:ee:01",
			onWifi:  true,
			cuts:    false,
			reasons: []string{},
			section: "default_radio0",
		},
		{
			name:    "keeping the same name is not a rename",
			req:     WifiImpactRequest{Sections: []string{"default_radio0"}, NextSSID: "Casa"},
			mac:     "aa:bb:cc:dd:ee:01",
			onWifi:  true,
			cuts:    false,
			reasons: []string{},
			section: "default_radio0",
		},
		{
			name:    "a browser the router cannot place on WiFi claims nothing",
			req:     WifiImpactRequest{Sections: []string{"default_radio0"}, NextSSID: "Otra"},
			mac:     "aa:bb:cc:dd:ee:ff",
			onWifi:  false,
			cuts:    false,
			reasons: []string{},
		},
		{
			name:    "no MAC at all claims nothing",
			req:     WifiImpactRequest{Sections: []string{"default_radio0"}, NextSSID: "Otra"},
			mac:     "",
			onWifi:  false,
			cuts:    false,
			reasons: []string{},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := AssessWifiImpact(tc.req, tc.mac, assocs)
			if got.OnWifi != tc.onWifi {
				t.Fatalf("OnWifi = %v, want %v", got.OnWifi, tc.onWifi)
			}
			if got.CutsLink != tc.cuts {
				t.Fatalf("CutsLink = %v, want %v (reasons %v)", got.CutsLink, tc.cuts, got.Reasons)
			}
			if got.Section != tc.section {
				t.Errorf("Section = %q, want %q", got.Section, tc.section)
			}
			if len(got.Reasons) != len(tc.reasons) {
				t.Fatalf("Reasons = %v, want %v", got.Reasons, tc.reasons)
			}
			for i := range tc.reasons {
				if got.Reasons[i] != tc.reasons[i] {
					t.Errorf("Reasons[%d] = %q, want %q", i, got.Reasons[i], tc.reasons[i])
				}
			}
		})
	}
}

func TestAssessWifiImpactMatchesMACCaseInsensitively(t *testing.T) {
	assocs := []WifiAssociation{{Section: "r0", SSID: "Casa", MACs: []string{"AA:BB:CC:DD:EE:01"}}}
	got := AssessWifiImpact(WifiImpactRequest{Sections: []string{"r0"}, NextSSID: "X"}, "aa:bb:cc:dd:ee:01", assocs)
	if !got.OnWifi || !got.CutsLink {
		t.Fatalf("mixed-case MAC not matched: %+v", got)
	}
}

func TestWifiAssociationsFlattenRadios(t *testing.T) {
	radios := []ubus.WirelessRadio{
		{Name: "radio0", Interfaces: []ubus.WirelessInterface{
			{RFaceName: "default_radio0", SSID: "Casa", Clients: []ubus.WirelessClient{{MAC: "AA:BB:CC:DD:EE:01"}}},
			{RFaceName: "guest_radio0", SSID: "Invitados", Clients: nil},
		}},
		{Name: "radio1", Interfaces: []ubus.WirelessInterface{
			{RFaceName: "default_radio1", SSID: "Casa", Clients: []ubus.WirelessClient{{MAC: "aa:bb:cc:dd:ee:02"}}},
		}},
	}
	got := wifiAssociations(radios)
	if len(got) != 3 {
		t.Fatalf("got %d associations, want 3: %+v", len(got), got)
	}
	if got[0].Section != "default_radio0" || got[0].MACs[0] != "aa:bb:cc:dd:ee:01" {
		t.Errorf("first association = %+v", got[0])
	}
	if len(got[1].MACs) != 0 {
		t.Errorf("guest should carry no MACs, got %v", got[1].MACs)
	}
}

func TestProbeWifiImpactReadsARP(t *testing.T) {
	dir := t.TempDir()
	arp := filepath.Join(dir, "arp")
	body := "IP address       HW type     Flags       HW address            Mask     Device\n" +
		"192.168.1.50     0x1         0x2         aa:bb:cc:dd:ee:01     *        br-lan\n"
	if err := os.WriteFile(arp, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	prev := arpFile
	arpFile = arp
	t.Cleanup(func() { arpFile = prev })

	if got := clientMACForIP("192.168.1.50"); got != "aa:bb:cc:dd:ee:01" {
		t.Errorf("clientMACForIP = %q, want aa:bb:cc:dd:ee:01", got)
	}
	if got := clientMACForIP("192.168.1.99"); got != "" {
		t.Errorf("unknown address should resolve to nothing, got %q", got)
	}
	if got := clientMACForIP(""); got != "" {
		t.Errorf("empty address should resolve to nothing, got %q", got)
	}
}

func TestProbeWifiImpactWithoutMACClaimsNothing(t *testing.T) {
	prev := arpFile
	arpFile = filepath.Join(t.TempDir(), "missing")
	t.Cleanup(func() { arpFile = prev })

	got := ProbeWifiImpact(WifiImpactRequest{Sections: []string{"default_radio0"}, NextSSID: "X", ClientIP: "192.168.1.50"})
	if got.OnWifi || got.CutsLink {
		t.Fatalf("no ARP entry should claim nothing, got %+v", got)
	}
	if got.Reasons == nil {
		t.Error("Reasons should be an empty slice, not nil: the UI maps over it")
	}
}
