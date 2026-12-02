package modules

import (
	"path/filepath"
	"strings"
	"testing"
)

// En un AP sin dnsmasq, los clientes que no están en sus radios (cableados y
// WiFi de otros nodos) llegan por los leases del gateway y se marcan remotos.
func TestListClientsOnAPAddsGatewayClientsAsRemote(t *testing.T) {
	dir := t.TempDir()
	SetClientsSeamsForTest(t, ClientsSeams{
		LeaseFile: filepath.Join(dir, "missing.leases"),
		ArpFile:   filepath.Join(dir, "missing.arp"),
		BridgeFdb: func() map[string][]string { return nil },
		ProbeMode: func() *ModeProbe { return &ModeProbe{Mode: "ap"} },
	})
	SetGatewaySSHForTest(t, func(command string) (string, error) {
		if strings.Contains(command, "dhcp.leases") {
			return "1796253212 d8:d6:68:32:7c:46 192.168.1.50 cargador-coche *\n", nil
		}
		return "", nil
	})

	clients := ListClients("")
	var got *Client
	for i := range clients {
		if strings.EqualFold(clients[i].MAC, "d8:d6:68:32:7c:46") {
			got = &clients[i]
		}
	}
	if got == nil {
		t.Fatalf("el cliente del gateway no aparece: %+v", clients)
	}
	if !got.Remote {
		t.Fatalf("deberia estar marcado como remoto: %+v", got)
	}
	if got.Name != "cargador-coche" || got.IP != "192.168.1.50" {
		t.Fatalf("identidad mal: %+v", got)
	}
	if !got.Reservable {
		t.Fatalf("con IP deberia poder reservarse: %+v", got)
	}
}
