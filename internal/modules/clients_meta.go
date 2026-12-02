package modules

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
)

// clientMetaPath is a var so tests can point it at a temp dir.
var clientMetaPath = "/etc/netgrip/clients.json"

// ClientMeta is user-assigned metadata for one client (its MAC).
type ClientMeta struct {
	Name       string `json:"name,omitempty"`
	DeviceType string `json:"device_type,omitempty"`
}

// clientMetaMu serialises writes; reads re-parse the JSON on every call
// so manual edits to the file take effect without a service restart
// (#165). The JSON is tiny (one entry per renamed client) so the cost
// is negligible.
var clientMetaMu sync.Mutex

// clientMeta reads the metadata map (MAC -> metadata) fresh from disk.
func clientMeta() map[string]ClientMeta {
	clientMetaMu.Lock()
	defer clientMetaMu.Unlock()
	return readClientMetaLocked()
}

// readClientMetaLocked parses the JSON on disk into a new map. Caller
// MUST hold clientMetaMu (the write path mutates the same file).
func readClientMetaLocked() map[string]ClientMeta {
	out := map[string]ClientMeta{}
	if data, err := os.ReadFile(clientMetaPath); err == nil {
		_ = json.Unmarshal(data, &out)
	}
	return out
}

// writeClientMeta persists the metadata map to disk. An empty map
// removes the file so a full reset is observable on disk. Caller MUST
// hold clientMetaMu.
func writeClientMeta(data map[string]ClientMeta) error {
	_ = os.MkdirAll("/etc/netgrip", 0o750)
	if len(data) == 0 {
		_ = os.Remove(clientMetaPath)
		return nil
	}
	buf, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(clientMetaPath, buf, 0o600)
}

// clientMetaPayload is the response shape for GET /api/clients/meta.
type clientMetaPayload struct {
	Meta map[string]ClientMeta `json:"meta"`
}

// GetClientMeta returns all user-assigned client metadata.
func GetClientMeta() clientMetaPayload {
	return clientMetaPayload{Meta: clientMeta()}
}

// SetClientMeta assigns a custom name and/or device type to a client
// MAC and persists it. If both fields are empty the entry is removed
// entirely (#165). Returns the updated metadata map.
func SetClientMeta(mac, name, deviceType string) (clientMetaPayload, error) {
	invalidateClients()
	mac = normalizeMac(mac)
	if mac == "" {
		return clientMetaPayload{}, os.ErrInvalid
	}
	name = strings.TrimSpace(name)
	if name != "" {
		// El nombre vive en la reserva DHCP del gateway: una sola copia,
		// visible desde todos los nodos. El JSON local solo guarda el tipo
		// de equipo.
		if err := setClientName(mac, name); err != nil {
			return clientMetaPayload{}, err
		}
	}
	clientMetaMu.Lock()
	defer clientMetaMu.Unlock()
	data := readClientMetaLocked()
	if deviceType == "" {
		delete(data, mac)
	} else {
		data[mac] = ClientMeta{DeviceType: deviceType}
	}
	if err := writeClientMeta(data); err != nil {
		return clientMetaPayload{}, err
	}
	return clientMetaPayload{Meta: data}, nil
}

// normalizeMac lowercases and trims a MAC, returning "" if not a valid shape.
func normalizeMac(mac string) string {
	mac = strings.ToLower(strings.TrimSpace(mac))
	if !reMac.MatchString(mac) {
		return ""
	}
	return mac
}

// setClientName writes the single name for a client. On the gateway it edits
// (or creates) the DHCP reservation; on an AP it does the same on the gateway
// over the read-only ssh key.
func setClientName(mac, name string) error {
	if len(name) > 32 || strings.ContainsAny(name, "'\"\n\r") {
		return fmt.Errorf("invalid name")
	}
	ip := clientIPFor(mac)
	if ip == "" {
		return fmt.Errorf("no address for %s yet; connect it once", mac)
	}
	if lanApplicable() {
		_, _, err := SetReservation(mac, ip, name, true)
		return err
	}
	return gatewaySSHExec(gatewayRenameScript(mac, ip, name))
}

// clientIPFor returns the address the client has right now (lease, arp or
// reservation), which is what a new reservation needs.
func clientIPFor(mac string) string {
	for _, c := range ListClients("") {
		if strings.EqualFold(c.MAC, mac) && c.IP != "" {
			return c.IP
		}
	}
	return ""
}

// gatewayRenameScript updates the name of the host section for mac, creating
// netgrip_host_<mac> when the gateway has no reservation for it yet.
func gatewayRenameScript(mac, ip, name string) string {
	section := "netgrip_host_" + strings.ReplaceAll(mac, ":", "")
	return fmt.Sprintf(`sec=$(uci show dhcp | grep -i "mac=.*%s" | head -1 | sed "s/^dhcp\.\([^.]*\)\..*/\1/")
[ -z "$sec" ] && { uci set dhcp.%s=host; uci set dhcp.%s.mac=%s; uci set dhcp.%s.ip=%s; sec=%s; }
uci set dhcp.$sec.name='%s'
uci commit dhcp
/etc/init.d/dnsmasq reload`, mac, section, section, mac, section, ip, section, name)
}
