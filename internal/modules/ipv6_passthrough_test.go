package modules

import (
	"testing"

	"github.com/gnacho/netgrip/internal/executor"
)

func TestPassthroughEnabled(t *testing.T) {
	cases := []struct {
		ra, dhcpv6, ndp, master string
		want                    bool
	}{
		{"relay", "relay", "relay", "1", true},
		{"relay", "relay", "relay", "0", false},
		{"server", "server", "disabled", "1", false},
		{"", "", "", "", false},
	}
	for _, c := range cases {
		if got := passthroughEnabled(c.ra, c.dhcpv6, c.ndp, c.master); got != c.want {
			t.Errorf("passthroughEnabled(%q,%q,%q,%q) = %v, want %v",
				c.ra, c.dhcpv6, c.ndp, c.master, got, c.want)
		}
	}
}

func TestParseWan6Prefix(t *testing.T) {
	withAssignment := `{"ipv6-prefix-assignment":[{"address":"2001:db8:1234:5600::","mask":56,"local-address":"2001:db8:1234:5600::1"}]}`
	if got := parseWan6Prefix(withAssignment); got != "2001:db8:1234:5600::/56" {
		t.Fatalf("prefix = %q", got)
	}
	withPrefix := `{"ipv6-prefix":[{"address":"2001:db8:aaaa::","mask":48}]}`
	if got := parseWan6Prefix(withPrefix); got != "2001:db8:aaaa::/48" {
		t.Fatalf("prefix = %q", got)
	}
	if got := parseWan6Prefix(`{"up":true}`); got != "" {
		t.Fatalf("no prefix expected, got %q", got)
	}
	if got := parseWan6Prefix("not json"); got != "" {
		t.Fatalf("garbage must yield no prefix, got %q", got)
	}
}

func TestIPv6PassthroughOps(t *testing.T) {
	enable := ipv6PassthroughOps("wan6", true)
	want := map[string]string{
		"network.lan.ipv6":  "1",
		"network.wan6.ipv6": "1",
		"dhcp.lan.ra":       "relay",
		"dhcp.lan.dhcpv6":   "relay",
		"dhcp.lan.ndp":      "relay",
		"dhcp.wan6.master":  "1",
	}
	got := map[string]string{}
	for _, op := range enable {
		if op.Kind == "uci_set" {
			got[op.Args[0]] = op.Args[1]
		}
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("enable: %s = %q, want %q", k, got[k], v)
		}
	}
	if !hasOpArg(enable, "uci_commit", "dhcp") || !hasOpArg(enable, "initd", "odhcpd") {
		t.Fatalf("enable ops miss the commit or the odhcpd restart: %+v", enable)
	}

	disable := ipv6PassthroughOps("wan6", false)
	got = map[string]string{}
	for _, op := range disable {
		if op.Kind == "uci_set" {
			got[op.Args[0]] = op.Args[1]
		}
	}
	if got["dhcp.lan.ra"] != "server" || got["dhcp.lan.dhcpv6"] != "server" || got["dhcp.wan6.master"] != "0" {
		t.Fatalf("disable must return to the server settings: %+v", got)
	}
	if _, ok := got["network.lan.ipv6"]; ok {
		t.Fatalf("disable must not force the LAN back on: %+v", got)
	}
}

func hasOpArg(ops []executor.Op, kind, arg string) bool {
	for _, op := range ops {
		if op.Kind != kind {
			continue
		}
		for _, a := range op.Args {
			if a == arg {
				return true
			}
		}
	}
	return false
}
