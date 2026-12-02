package modules

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// wifiPeer simulates a node's WiFi surface: the interfaces it broadcasts, the
// answer to the write and whether the keep lands.
type wifiPeer struct {
	interfaces []fleetWifiIface
	write      func(w http.ResponseWriter, r *http.Request, body map[string]any)
	confirm    func(w http.ResponseWriter, id string)
	// captured
	payloads  []map[string]any
	confirmed []string
}

func (p *wifiPeer) server(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/api/login", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Password string `json:"password"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body.Password != "good" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		http.SetCookie(w, &http.Cookie{Name: "netgrip_http_session", Value: "ok", Path: "/"})
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/api/wifi", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			_ = json.NewEncoder(w).Encode(map[string]any{"interfaces": p.interfaces})
		case http.MethodPost:
			raw, _ := io.ReadAll(r.Body)
			var body map[string]any
			_ = json.Unmarshal(raw, &body)
			p.payloads = append(p.payloads, body)
			if p.write != nil {
				p.write(w, r, body)
				return
			}
			_, _ = w.Write([]byte(`{"status":"applied","rolled_back":false,"confirm":{"id":"abc","expires":1}}`))
		}
	})
	mux.HandleFunc("/api/config/confirm", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			ID string `json:"id"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if p.confirm != nil {
			p.confirm(w, body.ID)
			return
		}
		p.confirmed = append(p.confirmed, body.ID)
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func TestFleetWifiAppliesToTheNamedSSIDAndKeepsIt(t *testing.T) {
	peer := &wifiPeer{interfaces: []fleetWifiIface{
		{Section: "default_radio0", SSID: "Casa"},
		{Section: "default_radio1", SSID: "casa "}, // case and spaces are ignored
		{Section: "guest_radio0", SSID: "Invitados"},
	}}
	seedFleet(t, []FleetNode{{ID: "a", Name: "rt1", Address: peer.server(t).URL, Password: "good"}})

	rows, err := ApplyFleetWifi(nil, true, FleetWifiConfig{
		FromSSID:   "Casa",
		SSID:       "Casa Nueva",
		Encryption: "sae-mixed",
		Key:        "clave-larga",
	})
	if err != nil {
		t.Fatalf("ApplyFleetWifi: %v", err)
	}
	if rows[0].State != fleetApplied {
		t.Fatalf("row = %+v", rows[0])
	}
	if rows[0].Detail != "2 interfaces" {
		t.Fatalf("detail = %q, want the two matching interfaces", rows[0].Detail)
	}
	if len(peer.payloads) != 1 {
		t.Fatalf("payloads = %d, want one write", len(peer.payloads))
	}
	payload := peer.payloads[0]
	if payload["ssid"] != "Casa Nueva" || payload["encryption"] != "sae-mixed" || payload["key"] != "clave-larga" {
		t.Fatalf("payload = %+v", payload)
	}
	sections, _ := payload["sections"].([]any)
	if len(sections) != 2 {
		t.Fatalf("sections = %+v, want the two matching ones", payload["sections"])
	}
	if len(peer.confirmed) != 1 || peer.confirmed[0] != "abc" {
		t.Fatalf("confirmed = %v, want the keep", peer.confirmed)
	}
}

func TestFleetWifiSkipsNodesWithoutTheSSID(t *testing.T) {
	peer := &wifiPeer{interfaces: []fleetWifiIface{{Section: "default_radio0", SSID: "Otra"}}}
	seedFleet(t, []FleetNode{{ID: "a", Name: "rt1", Address: peer.server(t).URL, Password: "good"}})

	rows, err := ApplyFleetWifi(nil, true, FleetWifiConfig{FromSSID: "Casa", SSID: "Casa Nueva"})
	if err != nil {
		t.Fatalf("ApplyFleetWifi: %v", err)
	}
	if rows[0].State != fleetSkipped || !strings.Contains(rows[0].Error, "no AP broadcasts") {
		t.Fatalf("row = %+v, want skipped with the reason", rows[0])
	}
	if len(peer.payloads) != 0 {
		t.Fatal("a node without the SSID must not be written")
	}
}

func TestFleetWifiReportsARollbackAndDoesNotKeepIt(t *testing.T) {
	peer := &wifiPeer{
		interfaces: []fleetWifiIface{{Section: "default_radio0", SSID: "Casa"}},
		write: func(w http.ResponseWriter, _ *http.Request, _ map[string]any) {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"status":"rolled_back","rolled_back":true,"error":"wifi reload failed"}`))
		},
	}
	seedFleet(t, []FleetNode{{ID: "a", Name: "rt1", Address: peer.server(t).URL, Password: "good"}})

	rows, _ := ApplyFleetWifi(nil, true, FleetWifiConfig{FromSSID: "Casa", SSID: "Casa Nueva"})
	if rows[0].State != fleetRolledBack || rows[0].Error != "wifi reload failed" {
		t.Fatalf("row = %+v", rows[0])
	}
	if len(peer.confirmed) != 0 {
		t.Fatal("a rolled back change must not be kept")
	}
}

func TestFleetWifiIsUnconfirmedWhenTheKeepFails(t *testing.T) {
	peer := &wifiPeer{
		interfaces: []fleetWifiIface{{Section: "default_radio0", SSID: "Casa"}},
		confirm: func(w http.ResponseWriter, _ string) {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"no pending confirm"}`))
		},
	}
	seedFleet(t, []FleetNode{{ID: "a", Name: "rt1", Address: peer.server(t).URL, Password: "good"}})

	rows, _ := ApplyFleetWifi(nil, true, FleetWifiConfig{FromSSID: "Casa", SSID: "Casa Nueva"})
	if rows[0].State != fleetUnconfirmed || !strings.Contains(rows[0].Error, "no pending confirm") {
		t.Fatalf("row = %+v, want unconfirmed with the keep error", rows[0])
	}
}

func TestFleetWifiNeedsWhatToChange(t *testing.T) {
	if _, err := ApplyFleetWifi(nil, true, FleetWifiConfig{SSID: "Casa"}); err == nil {
		t.Fatal("from_ssid is required")
	}
	if _, err := ApplyFleetWifi(nil, true, FleetWifiConfig{FromSSID: "Casa"}); err == nil {
		t.Fatal("a template with nothing to change is an error")
	}
}
