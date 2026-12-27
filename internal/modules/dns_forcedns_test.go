package modules

import (
	"slices"
	"strings"
	"testing"

	"github.com/gnacho/netgrip/internal/executor"
)

func TestParseDHCPOptionExport(t *testing.T) {
	const guest = "\nconfig dhcp 'guest'\n\tlist dhcp_option '6,9.9.9.9'\n"
	cases := []struct {
		name   string
		out    string
		want   []string
		scalar bool
	}{
		{"list", "package dhcp\n" + guest + "\nconfig dhcp 'lan'\n\toption start '100'\n\tlist dhcp_option '3,192.168.1.1'\n\tlist dhcp_option '6,1.1.1.1,8.8.8.8'\n" + guest,
			[]string{"3,192.168.1.1", "6,1.1.1.1,8.8.8.8"}, false},
		{"list with one value", "config dhcp 'lan'\n\tlist dhcp_option '6,1.1.1.1'\n", []string{"6,1.1.1.1"}, false},
		{"a list value keeps its spaces and quotes", "config dhcp 'lan'\n\tlist dhcp_option '15,nacho'\\''s lan'\n", []string{"15,nacho's lan"}, false},
		{"scalar with one value", "config dhcp 'lan'\n\toption dhcp_option '6,1.1.1.1'\n", []string{"6,1.1.1.1"}, true},
		{"scalar with two values", "config dhcp 'lan'\n\toption dhcp_option '3,192.168.1.1 6,1.1.1.1'\n" + guest,
			[]string{"3,192.168.1.1", "6,1.1.1.1"}, true},
		{"other options and sections do not count", "config dhcp 'lan'\n\tlist dhcp_option_force '6,1.1.1.1'\n" + guest, nil, false},
		{"empty output", "", nil, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, scalar := parseDHCPOptionExport(tc.out)
			if !slices.Equal(got, tc.want) || scalar != tc.scalar {
				t.Fatalf("got %q %v, want %q %v", got, scalar, tc.want, tc.scalar)
			}
		})
	}
}

func TestPlanForceDNSOpsReplacesEveryServer(t *testing.T) {
	list := []string{"6,8.8.8.8,9.9.9.9", "option:dns-server,1.1.1.1", "66,tftp.lan", "tag:iot,6,192.168.1.53"}
	got := applyDHCPOptionOps(t, list, planForceDNSOps(list, "192.168.1.1", true))
	if want := []string{"66,tftp.lan", "tag:iot,6,192.168.1.53", "6,192.168.1.1"}; !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestDHCPHasForceDNS(t *testing.T) {
	values := []string{"3,192.168.1.1", "6,192.168.1.1"}
	if !dhcpHasForceDNS(values, "192.168.1.1") {
		t.Error("must detect the 6,192.168.1.1 entry")
	}
	if dhcpHasForceDNS(values, "192.168.1.254") {
		t.Error("must not match a different router IP")
	}
	if dhcpHasForceDNS([]string{"3,192.168.1.1"}, "192.168.1.1") {
		t.Error("must be false when no 6, entry is present")
	}
	if dhcpHasForceDNS(nil, "192.168.1.1") {
		t.Error("must be false for an empty list")
	}
}

func TestPlanForceDNSOpsEnable(t *testing.T) {
	ops := planForceDNSOps([]string{"3,192.168.1.1", "6,8.8.8.8"}, "192.168.1.1", true)
	want := []executor.Op{
		{Kind: "uci_del_list", Args: []string{"dhcp.lan.dhcp_option", "6,8.8.8.8"}},
		{Kind: "uci_add_list", Args: []string{"dhcp.lan.dhcp_option", "6,192.168.1.1"}},
	}
	if len(ops) != len(want) {
		t.Fatalf("want %d ops, got %d: %v", len(want), len(ops), ops)
	}
	for i, op := range ops {
		if op.Kind != want[i].Kind || strings.Join(op.Args, "|") != strings.Join(want[i].Args, "|") {
			t.Errorf("op %d = %v %v, want %v %v", i, op.Kind, op.Args, want[i].Kind, want[i].Args)
		}
		if err := executor.Validate(op); err != nil {
			t.Errorf("op %d fails validation: %v", i, err)
		}
	}
}

func TestPlanForceDNSOpsDisable(t *testing.T) {
	ops := planForceDNSOps([]string{"3,192.168.1.1", "6,8.8.8.8", "6,192.168.1.1"}, "192.168.1.1", false)
	want := []executor.Op{
		{Kind: "uci_del_list", Args: []string{"dhcp.lan.dhcp_option", "6,192.168.1.1"}},
	}
	if len(ops) != len(want) {
		t.Fatalf("want %d ops, got %d: %v", len(want), len(ops), ops)
	}
	for i, op := range ops {
		if op.Kind != want[i].Kind || strings.Join(op.Args, "|") != strings.Join(want[i].Args, "|") {
			t.Errorf("op %d = %v %v, want %v %v", i, op.Kind, op.Args, want[i].Kind, want[i].Args)
		}
		if err := executor.Validate(op); err != nil {
			t.Errorf("op %d fails validation: %v", i, err)
		}
	}
}
