package modules

import (
	"reflect"
	"slices"
	"testing"

	"github.com/gnacho/netgrip/internal/executor"
)

// applyDHCPOptionOps replays the ops against a copy of list the way uci
// would: del_list removes one matching value (and must find one), add_list
// appends. Any other op, or a write to another option, fails the test.
func applyDHCPOptionOps(t *testing.T, list []string, ops []executor.Op) []string {
	t.Helper()
	out := append([]string(nil), list...)
	for _, op := range ops {
		if len(op.Args) != 2 || op.Args[0] != "dhcp.lan.dhcp_option" {
			t.Fatalf("unexpected op %+v: only dhcp.lan.dhcp_option list edits are allowed", op)
		}
		switch op.Kind {
		case "uci_del_list":
			i := slices.Index(out, op.Args[1])
			if i < 0 {
				t.Fatalf("del_list %q: value is not in the list %v", op.Args[1], out)
			}
			out = slices.Delete(out, i, i+1)
		case "uci_add_list":
			out = append(out, op.Args[1])
		default:
			t.Fatalf("op kind %q: the list may only be changed with uci_del_list and uci_add_list", op.Kind)
		}
	}
	return out
}

func TestDHCPOptionOps(t *testing.T) {
	cases := []struct {
		name    string
		current []string
		cfg     DHCPConfig
		want    []string
	}{
		{
			name:    "range-only save leaves the list untouched",
			current: []string{"3,192.168.1.1", "6,192.168.1.1", "6,8.8.8.8", "42,10.0.0.5", "119,example.lan"},
			cfg:     DHCPConfig{Gateway: "192.168.1.1", DNS1: "192.168.1.1", DNS2: "8.8.8.8"},
			want:    []string{"3,192.168.1.1", "6,192.168.1.1", "6,8.8.8.8", "42,10.0.0.5", "119,example.lan"},
		},
		{
			name:    "nothing set and nothing requested adds nothing",
			current: nil,
			cfg:     DHCPConfig{},
			want:    nil,
		},
		{
			name:    "changing the second DNS replaces the 6, entries only",
			current: []string{"3,192.168.1.1", "6,192.168.1.1", "6,8.8.8.8", "42,10.0.0.5"},
			cfg:     DHCPConfig{Gateway: "192.168.1.1", DNS1: "192.168.1.1", DNS2: "1.1.1.1"},
			want:    []string{"3,192.168.1.1", "42,10.0.0.5", "6,192.168.1.1", "6,1.1.1.1"},
		},
		{
			name:    "clearing the second DNS removes it",
			current: []string{"3,192.168.1.1", "6,192.168.1.1", "6,8.8.8.8"},
			cfg:     DHCPConfig{Gateway: "192.168.1.1", DNS1: "192.168.1.1"},
			want:    []string{"3,192.168.1.1", "6,192.168.1.1"},
		},
		{
			name:    "changing the gateway leaves DNS entries alone",
			current: []string{"3,192.168.1.1", "6,8.8.8.8", "6,1.1.1.1"},
			cfg:     DHCPConfig{Gateway: "192.168.1.254", DNS1: "8.8.8.8", DNS2: "1.1.1.1"},
			want:    []string{"6,8.8.8.8", "6,1.1.1.1", "3,192.168.1.254"},
		},
		{
			name:    "a DNS change drops the force-DNS router entry",
			current: []string{"3,192.168.1.1", "6,192.168.1.1"},
			cfg:     DHCPConfig{Gateway: "192.168.1.1", DNS1: "9.9.9.9"},
			want:    []string{"3,192.168.1.1", "6,9.9.9.9"},
		},
		{
			name:    "adding a DNS where there was none",
			current: []string{"3,192.168.1.1"},
			cfg:     DHCPConfig{Gateway: "192.168.1.1", DNS1: "8.8.8.8"},
			want:    []string{"3,192.168.1.1", "6,8.8.8.8"},
		},
		{
			name:    "empty fields keep options the form never shows",
			current: []string{"3,192.168.1.1", "6,8.8.8.8", "42,10.0.0.5", "119,example.lan"},
			cfg:     DHCPConfig{},
			want:    []string{"42,10.0.0.5", "119,example.lan"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ops := dhcpServerOptions(tc.cfg, tc.current)
			got := applyDHCPOptionOps(t, tc.current, ops)
			if len(got) == 0 && len(tc.want) == 0 {
				return
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("list after save = %v, want %v (ops %+v)", got, tc.want, ops)
			}
		})
	}
}

// Saving the same gateway and DNS again must emit no ops at all, however many
// times it is repeated: this is what stopped the list growing on every save.
func TestDHCPOptionOpsUnchangedEmitsNothing(t *testing.T) {
	current := []string{"3,192.168.1.1", "6,8.8.8.8", "6,1.1.1.1", "42,10.0.0.5"}
	cfg := DHCPConfig{Gateway: "192.168.1.1", DNS1: "8.8.8.8", DNS2: "1.1.1.1"}
	if ops := dhcpServerOptions(cfg, current); len(ops) != 0 {
		t.Fatalf("unchanged save emitted %+v, want none", ops)
	}
}
