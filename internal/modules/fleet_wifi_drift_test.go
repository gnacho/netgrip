package modules

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

func TestEvaluateFleetWifiDriftEqual(t *testing.T) {
	same := []fleetWifiNet{{SSID: "Casa", Encryption: "sae-mixed", HasKey: true, KeyKnown: true, KeyHash: "h1"}}
	r := evaluateFleetWifiDrift([]fleetWifiGroup{
		{ID: "gw", Name: "Gateway", Local: true, Reachable: true, Nets: same},
		{ID: "ap1", Name: "AP 1", Reachable: true, Nets: []fleetWifiNet{same[0]}},
	})
	if !r.Equal || r.SSIDMismatch || r.KeyMismatch || !r.KeysCompared || r.Unreachable != 0 {
		t.Fatalf("report = %+v, want equal", r)
	}
	if len(r.Members) != 2 || len(r.Members[1].SSIDs) != 1 || r.Members[1].SSIDs[0] != "Casa" {
		t.Fatalf("members = %+v", r.Members)
	}
}

func TestEvaluateFleetWifiDriftSSIDAndKeyMismatch(t *testing.T) {
	base := fleetWifiNet{SSID: "Casa", Encryption: "sae-mixed", HasKey: true, KeyKnown: true, KeyHash: "h1"}
	gw := fleetWifiGroup{ID: "gw", Reachable: true, Nets: []fleetWifiNet{base}}

	otherSSID := base
	otherSSID.SSID = "Otra"
	r := evaluateFleetWifiDrift([]fleetWifiGroup{gw, {ID: "ap1", Reachable: true, Nets: []fleetWifiNet{otherSSID}}})
	if r.Equal || !r.SSIDMismatch || r.KeyMismatch {
		t.Fatalf("ssid diff report = %+v", r)
	}

	otherKey := base
	otherKey.KeyHash = "h2"
	r = evaluateFleetWifiDrift([]fleetWifiGroup{gw, {ID: "ap1", Reachable: true, Nets: []fleetWifiNet{otherKey}}})
	if r.Equal || r.SSIDMismatch || !r.KeyMismatch {
		t.Fatalf("key diff report = %+v", r)
	}
}

// A member read with a viewer token cannot read keys; the report must not
// claim a password mismatch it could not verify.
func TestEvaluateFleetWifiDriftUnknownKeysNotClaimed(t *testing.T) {
	gwNet := fleetWifiNet{SSID: "Casa", Encryption: "sae-mixed", HasKey: true, KeyKnown: true, KeyHash: "h1"}
	apNet := fleetWifiNet{SSID: "Casa", Encryption: "sae-mixed", HasKey: true, KeyKnown: false}
	r := evaluateFleetWifiDrift([]fleetWifiGroup{
		{ID: "gw", Reachable: true, Nets: []fleetWifiNet{gwNet}},
		{ID: "ap1", Reachable: true, Nets: []fleetWifiNet{apNet}},
	})
	if r.KeysCompared || r.KeyMismatch || r.SSIDMismatch || !r.Equal {
		t.Fatalf("report = %+v, want equal with keys not compared", r)
	}
}

func TestEvaluateFleetWifiDriftUnreachable(t *testing.T) {
	net1 := fleetWifiNet{SSID: "Casa", Encryption: "sae-mixed", KeyKnown: true}
	r := evaluateFleetWifiDrift([]fleetWifiGroup{
		{ID: "gw", Reachable: true, Nets: []fleetWifiNet{net1}},
		{ID: "ap1", Reachable: false, Error: "timeout"},
	})
	if r.Equal || r.Unreachable != 1 {
		t.Fatalf("report = %+v, want unequal with one unreachable", r)
	}
}

func TestFleetMainWifiSectionFiltersGuestAndIoT(t *testing.T) {
	for _, tc := range []struct {
		section string
		want    bool
	}{
		{"default_radio0", true},
		{"netgrip_guest", false},
		{"netgrip_guest_1", false},
		{"netgrip_iot", false},
		{"netgrip_iot_0", false},
		{"", false},
	} {
		if got := isFleetMainWifiSection(tc.section); got != tc.want {
			t.Errorf("isFleetMainWifiSection(%q) = %v, want %v", tc.section, got, tc.want)
		}
	}
}

func TestFleetWifiDriftReportReadsPeerKeys(t *testing.T) {
	t.Cleanup(SetFleetConfigPathForTest(filepath.Join(t.TempDir(), "fleet.json")))
	oldLocal := fleetLocalWifiFn
	t.Cleanup(func() { fleetLocalWifiFn = oldLocal })
	fleetLocalWifiFn = func() ([]fleetWifiNet, error) {
		return []fleetWifiNet{{
			SSID: "Casa", Encryption: "sae-mixed", HasKey: true, KeyKnown: true, KeyHash: keyHash("secreto1"),
		}}, nil
	}
	peerKey := "secreto1"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/login":
			w.WriteHeader(http.StatusNoContent)
		case "/api/wifi":
			_ = json.NewEncoder(w).Encode(map[string]any{"interfaces": []map[string]any{
				{"section": "default_radio0", "ssid": "Casa", "encryption": "sae-mixed", "has_key": true},
				{"section": "netgrip_guest", "ssid": "Invitados", "encryption": "psk2", "has_key": true},
			}})
		case "/api/wifi/key":
			_ = json.NewEncoder(w).Encode(map[string]string{"key": peerKey})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	if err := SaveFleetConfig(FleetConfig{Nodes: []FleetNode{
		{ID: "ap1", Name: "AP 1", Address: srv.URL, Password: "pw"},
	}}); err != nil {
		t.Fatal(err)
	}
	SetFleetRosterSeamsForTest(t, func() (string, string) { return "gw", "Gateway" }, nil, nil)

	r := FleetWifiDriftReport()
	if !r.Equal || !r.KeysCompared || r.KeyMismatch || r.SSIDMismatch {
		t.Fatalf("report = %+v, want equal and keys compared", r)
	}
	// The guest SSID must not count, and the key itself must never travel.
	if len(r.Members) != 2 || len(r.Members[1].SSIDs) != 1 || r.Members[1].SSIDs[0] != "Casa" {
		t.Fatalf("members = %+v", r.Members)
	}

	peerKey = "secreto2"
	r = FleetWifiDriftReport()
	if r.Equal || !r.KeyMismatch || r.SSIDMismatch {
		t.Fatalf("key change report = %+v, want key mismatch", r)
	}
}
