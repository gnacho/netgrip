package modules

import (
	"slices"
	"testing"

	"github.com/gnacho/netgrip/internal/executor"
)

// The API carries the lease in minutes both ways. The values are the web
// presets, the stock 12h and the 720h that picking "12 h" used to store.
func TestDHCPLeaseRoundTripMinutes(t *testing.T) {
	for _, tc := range []struct {
		minutes int
		uci     string
	}{
		{60, "60m"},
		{720, "720m"},
		{1440, "24h"},
		{10080, "168h"},
		{43200, "720h"},
	} {
		got := dhcpLeaseString(tc.minutes)
		if got != tc.uci {
			t.Errorf("dhcpLeaseString(%d) = %q, want %q", tc.minutes, got, tc.uci)
		}
		SetUciExecForTest(t, func(...string) ([]byte, error) { return []byte(got + "\n"), nil })
		if back := dhcpLeaseMinutes(); back != tc.minutes {
			t.Errorf("leasetime %q reads back as %d minutes, want %d", got, back, tc.minutes)
		}
	}
	SetUciExecForTest(t, func(...string) ([]byte, error) { return []byte("12h\n"), nil })
	if got := dhcpLeaseMinutes(); got != 720 {
		t.Errorf("stock 12h reads as %d minutes, want 720", got)
	}
}

func TestDHCPLeaseReadsLikeDnsmasq(t *testing.T) {
	for uci, want := range map[string]int{
		"43200": 720, "90": 1, "30": 1, "3600s": 60, "45m": 45, "12H": 720, "2d": 2880, "1w": 10080,
		"infinite": 0, "": 720, "soon": 720, "0": 720,
	} {
		SetUciExecForTest(t, func(...string) ([]byte, error) { return []byte(uci + "\n"), nil })
		if got := dhcpLeaseMinutes(); got != want {
			t.Errorf("leasetime %q reads as %d minutes, want %d", uci, got, want)
		}
		// Saving what the form shows leaves the stored value alone.
		if ops, err := dhcpLeaseOps(want); err != nil || len(ops) != 0 {
			t.Errorf("leasetime %q unchanged: ops %v, err %v", uci, ops, err)
		}
		if ops, err := dhcpLeaseOps(want + 60); err != nil || len(ops) != 1 {
			t.Errorf("leasetime %q changed: ops %v, err %v", uci, ops, err)
		}
	}
	SetUciExecForTest(t, func(...string) ([]byte, error) { return []byte("12h\n"), nil })
	for _, minutes := range []int{0, -5} {
		if ops, err := dhcpLeaseOps(minutes); err == nil {
			t.Errorf("%d minutes must be rejected, got %v", minutes, ops)
		}
	}
}

// applyDHCPOptionOps replays the ops on a list the way uci does: add_list
// appends without looking, del_list drops every copy of the value.
func applyDHCPOptionOps(t *testing.T, list []string, ops []executor.Op) []string {
	t.Helper()
	list = slices.Clone(list)
	for _, op := range ops {
		if err := executor.Validate(op); err != nil {
			t.Fatalf("op %v fails validation: %v", op, err)
		}
		if op.Args[0] != "dhcp.lan.dhcp_option" {
			t.Fatalf("op %v touches another option", op)
		}
		switch op.Kind {
		case "uci_add_list":
			list = append(list, op.Args[1])
		case "uci_del_list":
			list = slices.DeleteFunc(list, func(v string) bool { return v == op.Args[1] })
		case "uci_delete":
			list = nil
		default:
			t.Fatalf("unexpected op %v", op)
		}
	}
	return list
}

func TestDHCPServerOptions(t *testing.T) {
	const (
		gw   = "192.168.1.1"
		ntp  = "42,192.168.1.10"
		dom  = "119,casa.lan"
		tag  = "tag:iot,6,192.168.1.53"
		name = "option:dns-server,192.168.1.54"
		many = "6,192.168.1.2,192.168.1.3"
	)
	for _, tc := range []struct {
		name          string
		list          []string
		gw, dns1, dns string
		want          []string
	}{
		{"empty list, nothing asked", nil, "", "", "", nil},
		{"empty list, all three set", nil, gw, "1.1.1.1", "9.9.9.9",
			[]string{"3," + gw, "6,1.1.1.1,9.9.9.9"}},
		{"only foreign options, nothing asked", []string{ntp, dom}, "", "", "", []string{ntp, dom}},
		{"only foreign options, dns set", []string{ntp, dom}, "", "1.1.1.1", "",
			[]string{ntp, dom, "6,1.1.1.1"}},
		{"unchanged values leave the list alone", []string{"3," + gw, ntp, "6,1.1.1.1,9.9.9.9", dom}, gw, "1.1.1.1", "9.9.9.9",
			[]string{"3," + gw, ntp, "6,1.1.1.1,9.9.9.9", dom}},
		{"servers stored one per entry go together", []string{"3," + gw, ntp, "6,1.1.1.1", dom, "6,9.9.9.9"}, gw, "1.1.1.1", "9.9.9.9",
			[]string{"3," + gw, ntp, dom, "6,1.1.1.1,9.9.9.9"}},
		{"a third server set by hand survives an unrelated save", []string{"6,1.1.1.1", "6,8.8.8.8", "6,9.9.9.9"}, "", "1.1.1.1", "8.8.8.8",
			[]string{"6,1.1.1.1,8.8.8.8,9.9.9.9"}},
		{"a third server stays behind the ones that change", []string{"6,1.1.1.1,8.8.8.8,9.9.9.9", ntp}, "", "1.0.0.1", "8.8.8.8",
			[]string{ntp, "6,1.0.0.1,8.8.8.8,9.9.9.9"}},
		{"repeated entries collapse when dns changes", []string{"3," + gw, "6,1.1.1.1", "6,9.9.9.9", ntp, "3," + gw, "6,1.1.1.1", "6,9.9.9.9"}, gw, "8.8.8.8", "9.9.9.9",
			[]string{ntp, "3," + gw, "6,8.8.8.8,9.9.9.9"}},
		{"identical entries collapse when nothing changes", []string{"3," + gw, "6,1.1.1.1", ntp, "3," + gw, dom, ntp}, gw, "1.1.1.1", "",
			[]string{"6,1.1.1.1", "3," + gw, dom, ntp}},
		{"identical foreign entries collapse too", []string{dom, tag, dom, tag}, "", "", "", []string{dom, tag}},
		// dnsmasq hands out the last one, .10 here: it has to stay last.
		{"the last copy is the one that stays", []string{ntp, "42,192.168.1.11", ntp}, "", "", "",
			[]string{"42,192.168.1.11", ntp}},
		{"the first server stays first", []string{"6,1.1.1.1", "6,8.8.8.8", "6,1.1.1.1", ntp}, "", "1.1.1.1", "8.8.8.8",
			[]string{ntp, "6,1.1.1.1,8.8.8.8"}},
		{"different values for one option stay", []string{ntp, "42,192.168.1.11", "6,1.1.1.1"}, "", "1.1.1.1", "",
			[]string{ntp, "42,192.168.1.11", "6,1.1.1.1"}},
		{"a repeated value that cannot be written back is left alone", []string{"43,a;b", "43,a;b", ntp}, "", "", "",
			[]string{"43,a;b", "43,a;b", ntp}},
		{"repeated server collapses to one when the second is cleared", []string{"6,1.1.1.1", ntp, "6,1.1.1.1", "6,1.1.1.1"}, "", "1.1.1.1", "",
			[]string{ntp, "6,1.1.1.1"}},
		{"repeated gateway collapses when it changes", []string{"3," + gw, ntp, "3," + gw, "6,1.1.1.1"}, "192.168.1.254", "1.1.1.1", "",
			[]string{ntp, "6,1.1.1.1", "3,192.168.1.254"}},
		{"second dns removed", []string{ntp, "6,1.1.1.1", "6,9.9.9.9"}, "", "1.1.1.1", "",
			[]string{ntp, "6,1.1.1.1"}},
		{"servers swapped", []string{"6,1.1.1.1", "6,9.9.9.9"}, "", "9.9.9.9", "1.1.1.1",
			[]string{"6,9.9.9.9,1.1.1.1"}},
		{"same server twice is written once", nil, "", "1.1.1.1", "1.1.1.1", []string{"6,1.1.1.1"}},
		{"all three cleared keep the foreign ones", []string{"3," + gw, ntp, "6,1.1.1.1", dom}, "", "", "",
			[]string{ntp, dom}},
		{"multi-server and named entries are the DNS servers too", []string{many, tag, "6,1.1.1.1"}, "", "8.8.8.8", "",
			[]string{tag, "6,8.8.8.8"}},
		{"a named entry goes with the numbered one", []string{name, "6,1.1.1.1", tag}, "", "192.168.1.54", "1.1.1.1",
			[]string{tag, "6,192.168.1.54,1.1.1.1"}},
		{"a multi-server entry alone is left as it is", []string{many, tag}, "", "192.168.1.2", "192.168.1.3",
			[]string{many, tag}},
		{"clearing both servers leaves none, tagged ones stay", []string{many, name, tag}, "", "", "",
			[]string{tag}},
		{"an empty DNS option set by hand survives an unrelated save", []string{"6", ntp}, "", "", "",
			[]string{"6", ntp}},
		{"an empty DNS option goes when a server is set", []string{"6", ntp}, "", "1.1.1.1", "",
			[]string{ntp, "6,1.1.1.1"}},
		{"odd values stored one per entry do not block an unrelated save", []string{"6,dns.lan", "6,1.1.1.1"}, "", "dns.lan", "1.1.1.1",
			[]string{"6,dns.lan", "6,1.1.1.1"}},
		{"an odd value already there does not block an unrelated save", []string{"6,dns.lan"}, "", "dns.lan", "",
			[]string{"6,dns.lan"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := DHCPConfig{Gateway: tc.gw, DNS1: tc.dns1, DNS2: tc.dns}
			got := tc.list
			for _, save := range []string{"first", "second"} {
				ops, err := dhcpServerOptions(got, cfg)
				if err != nil {
					t.Fatal(err)
				}
				got = applyDHCPOptionOps(t, got, ops)
				if !slices.Equal(got, tc.want) {
					t.Fatalf("%s save:\n got %q\nwant %q", save, got, tc.want)
				}
			}
		})
	}
}

func TestDHCPServerOptionsRejectsBadValues(t *testing.T) {
	for _, cfg := range []DHCPConfig{
		{Gateway: "router.lan"},
		{DNS1: "1.1.1.1,8.8.8.8"},
		{DNS1: "1.1.1.1", DNS2: "2001:db8::53"},
		{DNS1: "1.1.1.300"},
		{DNS1: " 1.1.1.1"},
	} {
		if ops, err := dhcpServerOptions(nil, cfg); err == nil {
			t.Errorf("%+v must be rejected, got ops %v", cfg, ops)
		}
	}
}

// Whatever the list, saving the values the form shows leaves one copy of each
// foreign entry, every DNS server in one entry and in order, and the form
// reads the same after it.
func TestDHCPServerOptionsKeepWhatTheFormShows(t *testing.T) {
	values := []string{"6,1.1.1.1", "6,8.8.8.8", "6,9.9.9.9,1.1.1.1", "42,192.168.1.10"}
	var check func(list []string)
	check = func(list []string) {
		if len(list) < 6 {
			for _, v := range values {
				check(append(slices.Clone(list), v))
			}
		}
		dns1, dns2, gw := parseDHCPOptionServers(list)
		ops, err := dhcpServerOptions(list, DHCPConfig{Gateway: gw, DNS1: dns1, DNS2: dns2})
		if err != nil {
			t.Fatal(err)
		}
		got := applyDHCPOptionOps(t, list, ops)
		before, _ := dhcpDNSServers(list)
		after, entries := dhcpDNSServers(got)
		if !slices.Equal(before, after) || len(entries) > 1 {
			t.Fatalf("%q became %q: servers %q, now %q", list, got, before, after)
		}
		ntp := 0
		for _, g := range got {
			if g == values[3] {
				ntp++
			}
		}
		if was := slices.Contains(list, values[3]); (was && ntp != 1) || (!was && ntp != 0) {
			t.Fatalf("%q became %q: %q is there %d times", list, got, values[3], ntp)
		}
	}
	check(nil)
}

// uci del_list does nothing on a scalar, and add_list keeps its value as the
// first entry, so the ops have to turn it into a list before anything else.
func TestDHCPOptionListOpsScalar(t *testing.T) {
	current, scalar := parseDHCPOptionExport("config dhcp 'lan'\n\toption dhcp_option '3,192.168.1.1 6,1.1.1.1'\n")
	if !scalar {
		t.Fatal("must read as a scalar")
	}
	ops, err := dhcpServerOptions(current, DHCPConfig{Gateway: "192.168.1.1", DNS1: "8.8.8.8"})
	if err != nil {
		t.Fatal(err)
	}
	ops = dhcpOptionListOps(current, scalar, ops)
	if len(ops) == 0 || ops[0].Kind != "uci_delete" {
		t.Fatalf("the scalar must be deleted first: %v", ops)
	}
	want := []string{"3,192.168.1.1", "6,8.8.8.8"}
	if got := applyDHCPOptionOps(t, []string{"3,192.168.1.1 6,1.1.1.1"}, ops); !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
	if got := dhcpOptionListOps(current, true, nil); len(got) != 0 {
		t.Fatalf("nothing to change must leave the scalar alone: %v", got)
	}
	if got := dhcpOptionListOps(current, false, ops[:1]); len(got) != 1 {
		t.Fatalf("a list needs no conversion: %v", got)
	}
}

func TestDHCPOptionsFollowTheRouterAddress(t *testing.T) {
	const from, to = "192.168.1.1", "192.168.5.1"
	stored := []string{"3," + from, "42,192.168.1.10", "tag:iot,6," + from, "6," + from + ",1.1.1.1", "119,casa.lan"}
	moved := []string{"3," + to, "42,192.168.1.10", "tag:iot,6," + to, "6," + to + ",1.1.1.1", "119,casa.lan"}
	for _, tc := range []struct {
		name string
		list []string
		form *DHCPConfig
		want []string
	}{
		{"every option that held it, in place", stored, nil, moved},
		{"none held it", []string{"3,192.168.1.10", "6,192.168.1.11"}, nil, []string{"3,192.168.1.10", "6,192.168.1.11"}},
		{"empty list", nil, nil, nil},
		{"repeated entries", []string{"3," + from, "6,1.1.1.1", "3," + from}, nil, []string{"3," + to, "6,1.1.1.1", "3," + to}},
		{"next to one that cannot be written back", []string{"3," + from, "43,a;b"}, nil, []string{"43,a;b", "3," + to}},
		{"form saved with the values it showed", stored, &DHCPConfig{Gateway: from, DNS1: from, DNS2: "1.1.1.1"}, moved},
		{"form changes another server", []string{"3," + from, "6,1.1.1.1"}, &DHCPConfig{Gateway: from, DNS1: "9.9.9.9"},
			[]string{"3," + to, "6,9.9.9.9"}},
		{"old address typed as the gateway", []string{"6," + from}, &DHCPConfig{Gateway: from, DNS1: from},
			[]string{"6," + to, "3," + from}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			move := lanMove{from, to}
			list, ops := moveDHCPOptions(tc.list, move)
			got := applyDHCPOptionOps(t, tc.list, ops)
			if !slices.Equal(got, list) {
				t.Errorf("the ops leave %q, the plan says %q", got, list)
			}
			if tc.form != nil {
				ops, err := dhcpServerOptions(list, moveDHCPForm(*tc.form, tc.list, move))
				if err != nil {
					t.Fatal(err)
				}
				got = applyDHCPOptionOps(t, got, ops)
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("\n got %q\nwant %q", got, tc.want)
			}
		})
	}
}
