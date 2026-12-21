package modules

import (
	"strings"
	"testing"
)

func TestGatewayRenameScriptUpdatesOrCreatesTheHost(t *testing.T) {
	script := gatewayRenameScript("d8:d6:68:32:7c:46", "Wallbox")

	for _, want := range []string{
		"d8:d6:68:32:7c:46",
		"uci set dhcp.$sec.name='Wallbox'",
		"uci commit dhcp",
		"/etc/init.d/dnsmasq reload",
		"netgrip_host_d8d668327c46",
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("falta %q en el script:\n%s", want, script)
		}
	}
	if strings.Contains(script, ".ip=") {
		t.Fatalf("renombrar no debe fijar IP (#1363):\n%s", script)
	}
}
