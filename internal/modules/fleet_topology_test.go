package modules

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestFetchTopologyPeerReadsTheEndpoint(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/login":
			http.SetCookie(w, &http.Cookie{Name: "netgrip_session", Value: "tok", Path: "/"})
			w.WriteHeader(http.StatusNoContent)
		case "/api/topology":
			c, err := r.Cookie("netgrip_session")
			if err != nil || c.Value != "tok" {
				http.Error(w, "no cookie", http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(TopologyNode{
				Role:  "ap",
				Ports: []TopologyPort{},
				Wifi: []TopologyWifiNetwork{
					{SSID: "casa", Band: "5g", Group: TopologyGroupMain, Clients: []TopologyWifiClient{{MAC: "aa:bb:cc:dd:ee:ff"}}},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	node := FleetNode{
		ID: "rt2", Name: "rt2",
		Address:  strings.TrimPrefix(srv.URL, "http://"),
		Password: "secreta",
	}
	got := fetchTopologyPeer(node)
	if !got.Reachable || got.Node == nil {
		t.Fatalf("no leyo el nodo: %+v", got)
	}
	if got.Node.Role != "ap" || len(got.Node.Wifi) != 1 {
		t.Fatalf("topologia inesperada: %+v", got.Node)
	}
}

func TestFetchTopologyPeerReportsOldPanels(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/login":
			http.SetCookie(w, &http.Cookie{Name: "netgrip_session", Value: "tok", Path: "/"})
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	node := FleetNode{
		ID: "rt2", Name: "rt2",
		Address:  strings.TrimPrefix(srv.URL, "http://"),
		Password: "secreta",
	}
	got := fetchTopologyPeer(node)
	if got.Reachable {
		t.Fatalf("un 404 no es alcanzable: %+v", got)
	}
	if !strings.Contains(got.Error, "update this node first") {
		t.Fatalf("mensaje poco claro: %q", got.Error)
	}
}

// dropGhostWiredClients is the fix for the ghost device class NetPulse hit
// in #2347/#2348: a wifi client of one fleet member's AP is also learned on
// the gateway's uplink port by the bridge FDB, and without this it would
// render twice.
func TestDropGhostWiredClientsRemovesAWifiClientSeenOnAnUplinkPort(t *testing.T) {
	gateway := TopologyNode{
		Ports: []TopologyPort{
			{Name: "lan1", Devices: []TopologyPortDevice{
				{MAC: "aa:bb:cc:dd:ee:ff"}, // phone, really a wifi client of the AP below
				{MAC: "11:22:33:44:55:66"}, // genuine wired device on this same port
			}},
		},
	}
	ap := TopologyNode{
		Wifi: []TopologyWifiNetwork{
			{SSID: "casa", Band: "5g", Clients: []TopologyWifiClient{{MAC: "aa:bb:cc:dd:ee:ff"}}},
		},
	}
	nodes := []TopologyFleetNode{
		{ID: "local", Local: true, Node: &gateway},
		{ID: "ap", Node: &ap},
	}

	dropGhostWiredClients(nodes)

	devices := nodes[0].Node.Ports[0].Devices
	if len(devices) != 1 || devices[0].MAC != "11:22:33:44:55:66" {
		t.Fatalf("el fantasma no se quito, o se quito el real: %+v", devices)
	}
}

func TestDropGhostWiredClientsKeepsEverythingWithNoWifiClients(t *testing.T) {
	gateway := TopologyNode{
		Ports: []TopologyPort{
			{Name: "lan1", Devices: []TopologyPortDevice{{MAC: "11:22:33:44:55:66"}}},
		},
	}
	nodes := []TopologyFleetNode{{ID: "local", Local: true, Node: &gateway}}

	dropGhostWiredClients(nodes)

	if len(nodes[0].Node.Ports[0].Devices) != 1 {
		t.Fatalf("no deberia haber quitado nada: %+v", nodes[0].Node.Ports[0].Devices)
	}
}
