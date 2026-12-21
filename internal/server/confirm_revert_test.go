package server

import (
	"strings"
	"testing"

	"github.com/gnacho/netgrip/internal/executor"
)

func TestRevertOrderAndReloads(t *testing.T) {
	got := orderedConfigs(map[string]string{"dhcp": "", "zz": "", "firewall": "", "network": "", "aa": "", "wireless": ""})
	if strings.Join(got, ",") != "network,wireless,firewall,dhcp,aa,zz" {
		t.Fatalf("restore order = %v", got)
	}
	// "wireless" has no init script: it must reload through wifi, or a
	// Wi-Fi revert leaves the radio on the settings it was meant to undo.
	if op := reloadFor("wireless"); op.Kind != "wifi_reload" {
		t.Fatalf("wireless reload = %+v, want wifi_reload", op)
	}
	if op := reloadFor("dhcp"); op.Kind != "initd" || op.Args[0] != "dnsmasq" {
		t.Fatalf("dhcp reload = %+v, want dnsmasq", op)
	}
	for _, n := range []string{"network", "wireless", "firewall", "dhcp", "uhttpd"} {
		if err := executor.Validate(reloadFor(n)); err != nil {
			t.Fatalf("reload op for %s is not allowlisted: %v", n, err)
		}
	}
}
