package modules

import "testing"

func TestPickWGIfacePrefersMorePeers(t *testing.T) {
	show := `network.wg0=interface
network.wg0.proto='wireguard'
network.wgserver=interface
network.wgserver.proto='wireguard'
network.peer_1=wireguard_wgserver
network.peer_2=wireguard_wgserver
network.peer_3=wireguard_wgserver
network.peerx=wireguard_wg0
`
	if got := pickWGIface(show); got != "wgserver" {
		t.Fatalf("pickWGIface = %q, want wgserver", got)
	}
}

func TestPickWGIfaceDefaultsToWg0(t *testing.T) {
	if got := pickWGIface(""); got != "wg0" {
		t.Fatalf("pickWGIface = %q, want wg0", got)
	}
	show := `network.wg0=interface
network.wg0.proto='wireguard'
`
	if got := pickWGIface(show); got != "wg0" {
		t.Fatalf("pickWGIface = %q, want wg0", got)
	}
}

func TestUnmanagedFromSections(t *testing.T) {
	show := `network.wgserver=interface
network.wgserver.proto='wireguard'
network.wgserver.addresses='10.1.0.1/24'
network.wgserver.listen_port='59999'
network.wg0=interface
network.wg0.proto='wireguard'
network.wg0.addresses='10.66.0.1/24'
network.wg0.listen_port='51820'
network.lan=interface
network.lan.proto='static'
`
	got := unmanagedFromSections(parseUCIShow(show, "network"), "wg0")
	if len(got) != 1 {
		t.Fatalf("unmanaged = %+v, want one interface", got)
	}
	if got[0].Iface != "wgserver" || got[0].Address != "10.1.0.1/24" || got[0].Port != "59999" {
		t.Fatalf("unmanaged = %+v", got[0])
	}
}

func TestUnmanagedFromSectionsEmpty(t *testing.T) {
	show := `network.wg0=interface
network.wg0.proto='wireguard'
network.lan=interface
network.lan.proto='static'
`
	if got := unmanagedFromSections(parseUCIShow(show, "network"), "wg0"); len(got) != 0 {
		t.Fatalf("unmanaged = %+v, want none", got)
	}
}

func TestWGEffectivePortFallsBackToDefault(t *testing.T) {
	SetUciExecForTest(t, func(args ...string) ([]byte, error) { return []byte(""), nil })
	if got := wgEffectivePort(); got != wgDefaultPort {
		t.Fatalf("wgEffectivePort = %q, want %q", got, wgDefaultPort)
	}
}

func TestWGEffectivePortReadsConfiguredPort(t *testing.T) {
	SetUciExecForTest(t, func(args ...string) ([]byte, error) { return []byte("59999\n"), nil })
	if got := wgEffectivePort(); got != "59999" {
		t.Fatalf("wgEffectivePort = %q, want 59999", got)
	}
}
