package ubus

import (
	"encoding/json"
	"errors"
	"os/exec"
	"strconv"
	"strings"
	"testing"

	"github.com/gnacho/netgrip/internal/ubusconn"
)

// exitCodeError returns the error `ubus call` produces when it exits with a
// status code: the CLI exits with the ubus status, and a wired-only router
// answers UBUS_STATUS_NOT_FOUND (4) for network.wireless.
func exitCodeError(t *testing.T, code int) error {
	t.Helper()
	cmd := exec.Command("sh", "-c", "exit "+strconv.Itoa(code))
	err := cmd.Run()
	if err == nil {
		t.Fatalf("exit %d did not fail", code)
	}
	return err
}

func TestIsNotFound(t *testing.T) {
	if !IsNotFound(exitCodeError(t, ubusconn.StatusNotFound)) {
		t.Error("exit status 4 is a missing object, not a broken device")
	}
	if !IsNotFound(&ubusconn.StatusError{Op: "lookup", Object: "network.wireless", Code: ubusconn.StatusNotFound}) {
		t.Error("native lookup status 4 is a missing object")
	}
	if !IsNotFound(&ubusconn.StatusError{Op: "call", Object: "network.wireless", Method: "status", Code: ubusconn.StatusMethodNotFound}) {
		t.Error("missing method on an object with no wireless support is the same empty state")
	}
	if IsNotFound(nil) {
		t.Error("nil is not a missing object")
	}
	if IsNotFound(exitCodeError(t, 1)) {
		t.Error("generic failures must stay errors")
	}
	if IsNotFound(errors.New("dial unix /var/run/ubus/ubus.sock: connection refused")) {
		t.Error("a broken ubus connection must stay an error")
	}
}

// A wired-only router answers `ubus call network.wireless status` with status
// 4: the panel must render an empty Wi-Fi state instead of a 502.
func TestWirelessStatusAbsentIsEmpty(t *testing.T) {
	swapWirelessStatusRaw(t, func() (json.RawMessage, error) {
		return nil, &ubusconn.StatusError{Op: "lookup", Object: "network.wireless", Code: ubusconn.StatusNotFound}
	})
	radios, err := GetWirelessStatus()
	if err != nil {
		t.Fatalf("no wireless hardware must not be an error: %v", err)
	}
	if radios == nil {
		t.Fatal("want an empty slice, not nil")
	}
	if len(radios) != 0 {
		t.Fatalf("want no radios, got %+v", radios)
	}
}

func TestWirelessStatusBrokenUbusStaysError(t *testing.T) {
	swapWirelessStatusRaw(t, func() (json.RawMessage, error) {
		return nil, errors.New("dial unix /var/run/ubus/ubus.sock: connection refused")
	})
	if _, err := GetWirelessStatus(); err == nil {
		t.Fatal("a broken ubus connection must surface as an error")
	}
}

// netifd answers an object keyed by radio name, which arrives here as a map:
// the radios must still come out in the same order on every read, or whoever
// takes the first one of a band gets a different radio each time.
func TestWirelessStatusOrderIsStable(t *testing.T) {
	swapWirelessStatusRaw(t, func() (json.RawMessage, error) {
		return json.RawMessage(`{
			"radio2": {"up": true, "config": {"band": "5g", "channel": "149", "htmode": "HE80"}, "interfaces": []},
			"radio0": {"up": true, "config": {"band": "2g", "channel": "6", "htmode": "HE20", "txpower": 20}, "interfaces": [
				{"ifname": "phy0-ap0", "section": "default_radio0", "config": {"mode": "ap", "ssid": "Casa", "encryption": "sae"}},
				{"ifname": "phy0-ap1", "section": "wifinet2", "config": {"mode": "ap", "ssid": "Casa-Invitados", "encryption": "psk2"}}]},
			"radio3": {"up": false, "config": {"band": "6g", "channel": "37", "htmode": "HE160"}, "interfaces": []},
			"radio1": {"up": true, "config": {"band": "5g", "channel": "36", "htmode": "HE80"}, "interfaces": [
				{"ifname": "phy1-ap0", "section": "default_radio1", "config": {"mode": "ap", "ssid": "Casa", "encryption": "sae"}}]}
		}`), nil
	})
	// No uci, ubus or iw to fork: clients, hidden flags and BSSIDs stay empty.
	t.Setenv("PATH", t.TempDir())

	const want = "radio0,radio1,radio2,radio3"
	orders := map[string]int{}
	var first []WirelessRadio
	for i := 0; i < 50; i++ {
		radios, err := GetWirelessStatus()
		if err != nil {
			t.Fatal(err)
		}
		if first == nil {
			first = radios
		}
		names := make([]string, 0, len(radios))
		for _, r := range radios {
			names = append(names, r.Name)
		}
		orders[strings.Join(names, ",")]++
	}
	if len(orders) != 1 || orders[want] != 50 {
		t.Fatalf("50 reads gave %d different radio orders, want only %s: %v", len(orders), want, orders)
	}

	// Only the order is fixed: every radio keeps its fields and its interfaces.
	got, err := json.Marshal(first)
	if err != nil {
		t.Fatal(err)
	}
	const wantJSON = `[` +
		`{"name":"radio0","up":true,"band":"2g","channel":"6","htmode":"HE20","txpower":20,"interfaces":[` +
		`{"ifname":"phy0-ap0","ssid":"Casa","encryption":"sae","disabled":false,"hidden":false,"bssid":"","rname":"default_radio0","clients":[]},` +
		`{"ifname":"phy0-ap1","ssid":"Casa-Invitados","encryption":"psk2","disabled":false,"hidden":false,"bssid":"","rname":"wifinet2","clients":[]}]},` +
		`{"name":"radio1","up":true,"band":"5g","channel":"36","htmode":"HE80","txpower":0,"interfaces":[` +
		`{"ifname":"phy1-ap0","ssid":"Casa","encryption":"sae","disabled":false,"hidden":false,"bssid":"","rname":"default_radio1","clients":[]}]},` +
		`{"name":"radio2","up":true,"band":"5g","channel":"149","htmode":"HE80","txpower":0,"interfaces":[]},` +
		`{"name":"radio3","up":false,"band":"6g","channel":"37","htmode":"HE160","txpower":0,"interfaces":[]}]`
	if string(got) != wantJSON {
		t.Fatalf("radios =\n%s\nwant\n%s", got, wantJSON)
	}
}

func swapWirelessStatusRaw(t *testing.T, fn func() (json.RawMessage, error)) {
	t.Helper()
	old := wirelessStatusRaw
	wirelessStatusRaw = fn
	t.Cleanup(func() { wirelessStatusRaw = old })
}

// The client list names the network of each station from this field.
func TestWirelessStatusReadsInterfaceNetworks(t *testing.T) {
	old := wirelessStatusRaw
	t.Cleanup(func() { wirelessStatusRaw = old })
	wirelessStatusRaw = func() (json.RawMessage, error) {
		return json.RawMessage(`{"radio0":{"interfaces":[{"ifname":"phy0-ap1","config":{"mode":"ap","ssid":"things","network":["iot"]}}]}}`), nil
	}
	radios, err := GetWirelessStatus()
	if err != nil || len(radios) != 1 || len(radios[0].Interfaces) != 1 {
		t.Fatalf("radios = %+v, %v", radios, err)
	}
	if got := radios[0].Interfaces[0].Networks; len(got) != 1 || got[0] != "iot" {
		t.Errorf("networks = %v", got)
	}
}
