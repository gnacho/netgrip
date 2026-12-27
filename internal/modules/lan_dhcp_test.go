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
			[]string{"3," + gw, "6,1.1.1.1", "6,9.9.9.9"}},
		{"only foreign options, nothing asked", []string{ntp, dom}, "", "", "", []string{ntp, dom}},
		{"only foreign options, dns set", []string{ntp, dom}, "", "1.1.1.1", "",
			[]string{ntp, dom, "6,1.1.1.1"}},
		{"unchanged values leave the list alone", []string{"3," + gw, ntp, "6,1.1.1.1", dom, "6,9.9.9.9"}, gw, "1.1.1.1", "9.9.9.9",
			[]string{"3," + gw, ntp, "6,1.1.1.1", dom, "6,9.9.9.9"}},
		{"a third server set by hand survives an unrelated save", []string{"6,1.1.1.1", "6,8.8.8.8", "6,9.9.9.9"}, "", "1.1.1.1", "9.9.9.9",
			[]string{"6,1.1.1.1", "6,8.8.8.8", "6,9.9.9.9"}},
		{"repeated entries collapse when dns changes", []string{"3," + gw, "6,1.1.1.1", "6,9.9.9.9", ntp, "3," + gw, "6,1.1.1.1", "6,9.9.9.9"}, gw, "8.8.8.8", "9.9.9.9",
			[]string{ntp, "3," + gw, "6,8.8.8.8", "6,9.9.9.9"}},
		{"identical entries collapse when nothing changes", []string{"3," + gw, "6,1.1.1.1", ntp, "3," + gw, dom, ntp}, gw, "1.1.1.1", "",
			[]string{"6,1.1.1.1", "3," + gw, dom, ntp}},
		{"identical foreign entries collapse too", []string{many, tag, many, tag}, "", "", "", []string{many, tag}},
		// dnsmasq hands out the last one, .10 here: it has to stay last.
		{"the last copy is the one that stays", []string{ntp, "42,192.168.1.11", ntp}, "", "", "",
			[]string{"42,192.168.1.11", ntp}},
		{"the first server stays first", []string{"6,1.1.1.1", "6,8.8.8.8", "6,1.1.1.1", ntp, "6,9.9.9.9"}, "", "1.1.1.1", "9.9.9.9",
			[]string{"6,1.1.1.1", "6,8.8.8.8", ntp, "6,9.9.9.9"}},
		{"entries after the last copy keep their place", []string{"6,1.1.1.1", "6,1.1.1.1", "6,9.9.9.9"}, "", "1.1.1.1", "9.9.9.9",
			[]string{"6,1.1.1.1", "6,9.9.9.9"}},
		{"different values for one option stay", []string{ntp, "42,192.168.1.11", "6,1.1.1.1", "6,9.9.9.9"}, "", "1.1.1.1", "9.9.9.9",
			[]string{ntp, "42,192.168.1.11", "6,1.1.1.1", "6,9.9.9.9"}},
		{"a repeated value that cannot be written back is left alone", []string{"43,a;b", "43,a;b", ntp}, "", "", "",
			[]string{"43,a;b", "43,a;b", ntp}},
		{"repeated server collapses to one when the second is cleared", []string{"6,1.1.1.1", ntp, "6,1.1.1.1", "6,1.1.1.1"}, "", "1.1.1.1", "",
			[]string{ntp, "6,1.1.1.1"}},
		{"repeated gateway collapses when it changes", []string{"3," + gw, ntp, "3," + gw, "6,1.1.1.1"}, "192.168.1.254", "1.1.1.1", "",
			[]string{ntp, "6,1.1.1.1", "3,192.168.1.254"}},
		{"second dns removed", []string{ntp, "6,1.1.1.1", "6,9.9.9.9"}, "", "1.1.1.1", "",
			[]string{ntp, "6,1.1.1.1"}},
		{"servers swapped", []string{"6,1.1.1.1", "6,9.9.9.9"}, "", "9.9.9.9", "1.1.1.1",
			[]string{"6,9.9.9.9", "6,1.1.1.1"}},
		{"same server twice is written once", nil, "", "1.1.1.1", "1.1.1.1", []string{"6,1.1.1.1"}},
		{"all three cleared keep the foreign ones", []string{"3," + gw, ntp, "6,1.1.1.1", dom}, "", "", "",
			[]string{ntp, dom}},
		{"multi-server, named and tagged entries are not ours", []string{many, name, tag, "6,1.1.1.1"}, "", "8.8.8.8", "",
			[]string{many, name, tag, "6,8.8.8.8"}},
		{"multi-server, named and tagged entries survive a clear", []string{many, name, tag}, "", "", "",
			[]string{many, name, tag}},
		{"a scalar option with two entries reads as unchanged", []string{"3," + gw + " 6,1.1.1.1"}, gw, "1.1.1.1", "",
			[]string{"3," + gw + " 6,1.1.1.1"}},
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
		{DNS1: "1.1.1.1", DNS2: "2606:4700::1111"},
		{DNS1: "1.1.1.300"},
		{DNS1: " 1.1.1.1"},
	} {
		if ops, err := dhcpServerOptions(nil, cfg); err == nil {
			t.Errorf("%+v must be rejected, got ops %v", cfg, ops)
		}
	}
}

// Whatever the list, saving the values the form shows leaves one copy of each
// entry and the same server at the end, the one dnsmasq hands out. The form
// reads the same after it, except when one server was both first and last.
func TestDHCPServerOptionsKeepWhatIsHandedOut(t *testing.T) {
	values := []string{"6,1.1.1.1", "6,8.8.8.8", "6,9.9.9.9", "42,192.168.1.10"}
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
		for _, v := range values {
			was, is := slices.Contains(list, v), 0
			for _, g := range got {
				if g == v {
					is++
				}
			}
			if (was && is != 1) || (!was && is != 0) {
				t.Fatalf("%q became %q: %q is there %d times", list, got, v, is)
			}
		}
		last := func(l []string) string {
			for _, v := range slices.Backward(l) {
				if isDHCPServerEntry(v) {
					return v
				}
			}
			return ""
		}
		if last(got) != last(list) {
			t.Fatalf("%q became %q: another server is handed out", list, got)
		}
		if after1, after2, _ := parseDHCPOptionServers(got); dns1 != dns2 && (after1 != dns1 || after2 != dns2) {
			t.Fatalf("%q became %q: the form showed %q %q and now %q %q", list, got, dns1, dns2, after1, after2)
		}
	}
	check(nil)
}
