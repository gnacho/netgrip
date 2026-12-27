package ubus

import (
	"encoding/json"
	"errors"
	"os/exec"
	"strconv"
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
