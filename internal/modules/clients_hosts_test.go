package modules

import "testing"

// Las reservas son datos de dnsmasq, no nuestros: la tarjeta salia vacia en
// un router configurado desde otro panel porque solo se listaban las netgrip_host_*
// (#621).
func TestParseHostSections(t *testing.T) {
	const uciShow = `dhcp.lan=dhcp
dhcp.@host[0]=host
dhcp.rt2=host
dhcp.rt2.name='rt2'
dhcp.rt2.mac='8C:DE:F9:33:71:58'
dhcp.netgrip_host_aabbccddeeff=host
dhcp.wan=dnsmasq
dhcp.ipset=ipset`

	got := parseHostSections(uciShow)
	want := []string{"@host[0]", "rt2", "netgrip_host_aabbccddeeff"}
	if len(got) != len(want) {
		t.Fatalf("sections = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("sections = %v, want %v", got, want)
		}
	}
}

// Two hosts sharing a MAC or IP stop dnsmasq from starting (#1170); the
// panel must detect the clash before adding a new host.
func TestReservationConflictIn(t *testing.T) {
	const uciShow = `dhcp.switch_ms108gs=host
dhcp.switch_ms108gs.mac='06:00:11:dd:24:2a'
dhcp.switch_ms108gs.ip='192.168.1.5'
dhcp.other=host
dhcp.other.mac='aa:bb:cc:dd:ee:ff'
dhcp.other.ip='192.168.1.20'`

	// Our own section is ignored: no clash with itself.
	if ms, is := reservationConflictIn(uciShow, "06:00:11:dd:24:2a", "192.168.1.5", "switch_ms108gs"); ms != "" || is != "" {
		t.Fatalf("self: mac=%q ip=%q, want none", ms, is)
	}
	// A different MAC asking for the same IP clashes.
	if ms, is := reservationConflictIn(uciShow, "11:22:33:44:55:66", "192.168.1.5", "netgrip_host_112233445566"); ms != "" || is != "switch_ms108gs" {
		t.Fatalf("ip clash: mac=%q ip=%q, want ip=switch_ms108gs", ms, is)
	}
	// The same MAC in a hand-made section clashes.
	if ms, _ := reservationConflictIn(uciShow, "06:00:11:dd:24:2a", "192.168.1.9", "netgrip_host_060011dd242a"); ms != "switch_ms108gs" {
		t.Fatalf("mac clash: mac=%q, want switch_ms108gs", ms)
	}
	// Free MAC and IP: no clash.
	if ms, is := reservationConflictIn(uciShow, "11:22:33:44:55:66", "192.168.1.99", "netgrip_host_112233445566"); ms != "" || is != "" {
		t.Fatalf("clean: mac=%q ip=%q, want none", ms, is)
	}
}

func TestMacInList(t *testing.T) {
	if !macInList("8C:DE:F9:33:71:58", "8c:de:f9:33:71:58") {
		t.Error("una MAC debe encontrarse ignorando mayusculas")
	}
	if !macInList("8c:de:f9:33:71:58 aa:bb:cc:dd:ee:ff", "aa:bb:cc:dd:ee:ff") {
		t.Error("una lista de varias MAC debe encontrar la segunda")
	}
	if macInList("8c:de:f9:33:71:58", "aa:bb:cc:dd:ee:ff") {
		t.Error("una MAC distinta no debe coincidir")
	}
}
