package modules

import (
	"path/filepath"
	"strings"
	"testing"
)

// Un AP no lista los clientes del gateway: solo los suyos. El lease del
// gateway sirve para ponerles nombre, no para añadir equipos a la lista.
func TestListClientsOnAPDoesNotAddGatewayOnlyClients(t *testing.T) {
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
	if len(clients) != 0 {
		t.Fatalf("un AP sin radios no debe listar clientes del gateway: %+v", clients)
	}
}
