package modules

import "testing"

// Real-shaped `uci show dhcp` on a router with a stock section, an anonymous
// one and two NetGrip reservations. Values come single-quoted, sections of
// other kind (lan, dnsmasq) share the package.
const reservationsShowFixture = `dhcp.lan=dhcp
dhcp.lan.interface='lan'
dhcp.lan.dhcpv4='server'
dhcp.lan.start='100'
dhcp.@host[0]=host
dhcp.@host[0].mac='AA:BB:CC:DD:EE:01'
dhcp.@host[0].ip='192.168.1.20'
dhcp.@host[0].name='tv'
dhcp.netgrip_host_0057=host
dhcp.netgrip_host_0057.mac='aa:bb:cc:dd:ee:02'
dhcp.netgrip_host_0057.ip='192.168.1.21'
dhcp.netgrip_host_0057.name='nevera'
dhcp.netgrip_host_0058=host
dhcp.netgrip_host_0058.mac='AA:BB:CC:DD:EE:03'
dhcp.netgrip_host_0058.ip='192.168.1.22'
`

func TestParseReservationsFromOneShow(t *testing.T) {
	got := parseReservations(reservationsShowFixture)
	if len(got) != 3 {
		t.Fatalf("reservations = %d, want 3: %+v", len(got), got)
	}
	want := []Reservation{
		{MAC: "aa:bb:cc:dd:ee:01", IP: "192.168.1.20", Name: "tv", Managed: false},
		{MAC: "aa:bb:cc:dd:ee:02", IP: "192.168.1.21", Name: "nevera", Managed: true},
		{MAC: "aa:bb:cc:dd:ee:03", IP: "192.168.1.22", Name: "", Managed: true},
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("reservation %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}

// A host without a static IP, or without a MAC, is not a reservation: it is
// a plain host entry someone declared. The old code skipped those too.
func TestParseReservationsSkipsIncompleteHosts(t *testing.T) {
	show := `dhcp.half1=host
dhcp.half1.mac='AA:BB:CC:DD:EE:04'
dhcp.half2=host
dhcp.half2.ip='192.168.1.30'
`
	if got := parseReservations(show); len(got) != 0 {
		t.Fatalf("reservations = %+v, want none", got)
	}
}

func TestUnquoteUCI(t *testing.T) {
	for in, want := range map[string]string{
		`'hola'`:   "hola",
		`"hola"`:   "hola",
		"hola":     "hola",
		`'`:        `'`,
		`'a'b'`:    `a'b`,
		"' esp ' ": " esp ",
	} {
		if got := unquoteUCI(in); got != want {
			t.Errorf("unquoteUCI(%q) = %q, want %q", in, got, want)
		}
	}
}
