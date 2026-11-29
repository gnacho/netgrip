package modules

import (
	"encoding/json"
	"fmt"
	"os"
)

// lanStateFile remembers the LAN address an AP conversion replaced. The AP
// branch turns the LAN into a DHCP client (there is no server on that side),
// so without this the way back has no address to restore: the return trip
// failed the healthcheck and rolled back, leaving the router stuck in AP
// (measured on a lab router, #819).
var lanStateFile = "/etc/netgrip-lan.json"

type lanState struct {
	IPAddr  string `json:"ipaddr"`
	Netmask string `json:"netmask"`
}

func saveLanState(ipaddr, netmask string) error {
	if ipaddr == "" {
		return fmt.Errorf("the LAN has no static address to remember, refusing to convert to AP")
	}
	data, err := json.Marshal(lanState{IPAddr: ipaddr, Netmask: netmask})
	if err != nil {
		return fmt.Errorf("encode the LAN address: %w", err)
	}
	if err := os.WriteFile(lanStateFile, data, 0o600); err != nil {
		return fmt.Errorf("save the LAN address: %w", err)
	}
	return nil
}

func loadLanState() (lanState, bool) {
	data, err := os.ReadFile(lanStateFile)
	if err != nil {
		return lanState{}, false
	}
	return parseLanState(data)
}

// parseLanState is the pure half of loadLanState: a state file without an
// address is the same as no state at all.
func parseLanState(data []byte) (lanState, bool) {
	var st lanState
	if err := json.Unmarshal(data, &st); err != nil || st.IPAddr == "" {
		return lanState{}, false
	}
	return st, true
}

func clearLanState() {
	_ = os.Remove(lanStateFile)
}
