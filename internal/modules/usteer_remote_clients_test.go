package modules

import (
	"os"
	"path/filepath"
	"testing"
)

// Shapes copied from a live gateway running usteer with three remote APs
// (#1466); MACs and addresses replaced.
const (
	usteerLocalInfo = `{
	"hostapd.phy2-ap0": {"bssid": "94:83:c4:00:00:01", "ssid": "home", "freq": 2437, "n_assoc": 2, "load": 10},
	"hostapd.phy3-ap0": {"bssid": "94:83:c4:00:00:02", "ssid": "home", "freq": 5500, "n_assoc": 1, "load": 4}
}`
	usteerRemoteInfo = `{
	"10.0.0.2#hostapd.phy0-ap0": {"bssid": "94:83:c4:00:02:01", "ssid": "home", "freq": 5560, "n_assoc": 2, "load": 3},
	"10.0.0.2#hostapd.phy1-ap0": {"bssid": "94:83:c4:00:02:02", "ssid": "home", "freq": 2437, "n_assoc": 1, "load": 7},
	"10.0.0.4#hostapd.phy1-ap0": {"bssid": "94:83:c4:00:04:02", "ssid": "home", "freq": 2412, "n_assoc": 1, "load": 2}
}`
	// Only local interfaces as top-level keys: this is the call that could
	// never attach anything to a remote AP.
	usteerConnectedClients = `{
	"hostapd.phy2-ap0": {
		"aa:00:00:00:00:01": {"signal": -33, "created": 23054, "connected": 21000},
		"aa:00:00:00:00:02": {"signal": -61, "created": 100, "connected": 90}
	},
	"hostapd.phy3-ap0": {
		"aa:00:00:00:00:03": {"signal": -48, "created": 500, "connected": 400}
	}
}`
	usteerGetClients = `{
	"bb:00:00:00:00:01": {
		"10.0.0.4#hostapd.phy1-ap0": {"connected": true, "signal": -50}
	},
	"bb:00:00:00:00:02": {
		"10.0.0.2#hostapd.phy0-ap0": {"connected": true, "signal": -58},
		"10.0.0.4#hostapd.phy1-ap0": {"connected": false, "signal": -86},
		"hostapd.phy3-ap0": {"connected": false, "signal": -57}
	},
	"bb:00:00:00:00:03": {
		"10.0.0.2#hostapd.phy0-ap0": {"connected": true, "signal": -70}
	},
	"bb:00:00:00:00:04": {
		"10.0.0.2#hostapd.phy0-ap0": {"connected": false, "signal": -80},
		"10.0.0.4#hostapd.phy1-ap0": {"connected": false, "signal": -82}
	},
	"bb:00:00:00:00:05": {
		"10.0.0.2#hostapd.phy1-ap0": {"connected": true, "signal": -80},
		"10.0.0.4#hostapd.phy1-ap0": {"connected": true, "signal": -66}
	},
	"aa:00:00:00:00:02": {
		"10.0.0.2#hostapd.phy1-ap0": {"connected": true, "signal": -65},
		"10.0.0.4#hostapd.phy1-ap0": {"connected": true, "signal": -80},
		"hostapd.phy2-ap0": {"connected": true, "signal": -61}
	}
}`
)

// apClients indexes the parsed mesh by interface key -> set of MACs.
func apClients(aps []UsteerAP) map[string]map[string]int {
	out := map[string]map[string]int{}
	for _, ap := range aps {
		m := map[string]int{}
		for _, c := range ap.Clients {
			m[c.MAC] = c.Signal
		}
		out[ap.Iface] = m
	}
	return out
}

func TestUsteerAttachesStationsOfRemoteAPs(t *testing.T) {
	aps := parseUsteerNetwork([]byte(usteerLocalInfo), []byte(usteerRemoteInfo),
		[]byte(usteerConnectedClients), []byte(usteerGetClients))
	got := apClients(aps)

	cases := []struct {
		iface, mac string
		signal     int
	}{
		{"10.0.0.4#hostapd.phy1-ap0", "BB:00:00:00:00:01", -50},
		{"10.0.0.2#hostapd.phy0-ap0", "BB:00:00:00:00:02", -58},
		// Second station on the same remote AP: must not be mistaken for a
		// local interface once the first one has been attached.
		{"10.0.0.2#hostapd.phy0-ap0", "BB:00:00:00:00:03", -70},
	}
	for _, c := range cases {
		sig, ok := got[c.iface][c.mac]
		if !ok {
			t.Errorf("%s is associated to %s but the AP lists no such client (got %v)", c.mac, c.iface, got[c.iface])
			continue
		}
		if sig != c.signal {
			t.Errorf("%s on %s: signal %d, want %d", c.mac, c.iface, sig, c.signal)
		}
	}
}

func TestUsteerIgnoresSightingsThatAreNotAssociations(t *testing.T) {
	aps := parseUsteerNetwork([]byte(usteerLocalInfo), []byte(usteerRemoteInfo),
		[]byte(usteerConnectedClients), []byte(usteerGetClients))
	for iface, macs := range apClients(aps) {
		if _, ok := macs["BB:00:00:00:00:04"]; ok {
			t.Errorf("BB:00:00:00:00:04 is only seen in probes (connected=false) but is attached to %s", iface)
		}
		if iface == "10.0.0.4#hostapd.phy1-ap0" {
			if _, ok := macs["BB:00:00:00:00:02"]; ok {
				t.Errorf("BB:00:00:00:00:02 is attached to an AP it is only sighted by")
			}
		}
	}
}

func TestUsteerAttachesEachStationToOneAP(t *testing.T) {
	aps := parseUsteerNetwork([]byte(usteerLocalInfo), []byte(usteerRemoteInfo),
		[]byte(usteerConnectedClients), []byte(usteerGetClients))
	where := map[string][]string{}
	for iface, macs := range apClients(aps) {
		for mac := range macs {
			where[mac] = append(where[mac], iface)
		}
	}
	for mac, ifaces := range where {
		if len(ifaces) != 1 {
			t.Errorf("%s attached to %d APs %v; a station is associated to one", mac, len(ifaces), ifaces)
		}
	}
	// Connected on a local AP and, stale, on two remote ones: the local
	// interface is this router watching it live.
	if got := where["AA:00:00:00:00:02"]; len(got) != 1 || got[0] != "hostapd.phy2-ap0" {
		t.Errorf("AA:00:00:00:00:02: attached to %v, want the local hostapd.phy2-ap0", got)
	}
	// Connected on two remote APs only: the strongest signal.
	if got := where["BB:00:00:00:00:05"]; len(got) != 1 || got[0] != "10.0.0.4#hostapd.phy1-ap0" {
		t.Errorf("BB:00:00:00:00:05: attached to %v, want the stronger 10.0.0.4#hostapd.phy1-ap0", got)
	}
}

func TestUsteerWithoutGetClientsKeepsTheLocalView(t *testing.T) {
	// An older usteer, or the call failing: no remote clients, but the local
	// ones must come through exactly as before.
	got := apClients(parseUsteerNetwork([]byte(usteerLocalInfo), []byte(usteerRemoteInfo),
		[]byte(usteerConnectedClients), nil))
	if len(got["hostapd.phy2-ap0"]) != 2 || len(got["hostapd.phy3-ap0"]) != 1 {
		t.Errorf("local clients changed without get_clients: %v", got)
	}
	if len(got["10.0.0.2#hostapd.phy0-ap0"]) != 0 {
		t.Errorf("remote clients invented without get_clients: %v", got)
	}
}

func TestUsteerRemoteClientsReachTheWirelessMap(t *testing.T) {
	// The visible half of #1466: ListClients marks a station wireless when
	// usteerWirelessByBand knows it. A station of a remote 2.4 GHz AP must be
	// there, or the Clients page files it as wired.
	aps := parseUsteerNetwork([]byte(usteerLocalInfo), []byte(usteerRemoteInfo),
		[]byte(usteerConnectedClients), []byte(usteerGetClients))
	prev := usteerNetworkFn
	t.Cleanup(func() { usteerNetworkFn = prev })
	usteerNetworkFn = func() ([]UsteerAP, error) { return aps, nil }

	bands := usteerWirelessByBand()
	if bands["bb:00:00:00:00:01"] != "2g" {
		t.Errorf("remote 2.4 GHz station: band %q, want 2g", bands["bb:00:00:00:00:01"])
	}
	if bands["bb:00:00:00:00:02"] != "5g" {
		t.Errorf("remote 5 GHz station: band %q, want 5g", bands["bb:00:00:00:00:02"])
	}
}

// TestUsteerLiveCapture runs the parser over a capture from a real gateway
// when USTEER_CAPTURE_DIR points at one (local_info.json, remote_info.json,
// connected_clients.json, get_clients.json). Skipped otherwise: the capture
// holds real MAC addresses and is not committed.
func TestUsteerLiveCapture(t *testing.T) {
	dir := os.Getenv("USTEER_CAPTURE_DIR")
	if dir == "" {
		t.Skip("USTEER_CAPTURE_DIR not set")
	}
	read := func(n string) []byte {
		b, err := os.ReadFile(filepath.Join(dir, n))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	aps := parseUsteerNetwork(read("local_info.json"), read("remote_info.json"),
		read("connected_clients.json"), read("get_clients.json"))
	local, remote := 0, 0
	seen := map[string]int{}
	for _, ap := range aps {
		for _, c := range ap.Clients {
			seen[c.MAC]++
			if ap.Local {
				local++
			} else {
				remote++
			}
		}
	}
	for mac, n := range seen {
		if n > 1 {
			t.Errorf("%s attached %d times", mac, n)
		}
	}
	t.Logf("live capture: %d APs, %d local stations, %d remote stations", len(aps), local, remote)
}
