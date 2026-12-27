package modules

import "testing"

func TestWGPeerSectionAndAddress(t *testing.T) {
	t.Run("section reuses the first free name after a removal", func(t *testing.T) {
		// wgpeer0 was removed; wgpeer1 and wgpeer2 are still live. Counting
		// the peers would hand out wgpeer2 and overwrite that peer.
		got := nextWGPeerSection([]string{"wgpeer1", "wgpeer2"})
		if got != "wgpeer0" {
			t.Fatalf("nextWGPeerSection = %q, want wgpeer0", got)
		}
	})

	t.Run("section with no peers is wgpeer0", func(t *testing.T) {
		if got := nextWGPeerSection(nil); got != "wgpeer0" {
			t.Fatalf("nextWGPeerSection = %q, want wgpeer0", got)
		}
	})

	t.Run("section skips every live name", func(t *testing.T) {
		got := nextWGPeerSection([]string{"wgpeer0", "wgpeer1", "wgpeer3"})
		if got != "wgpeer2" {
			t.Fatalf("nextWGPeerSection = %q, want wgpeer2", got)
		}
	})

	t.Run("address skips the interface address", func(t *testing.T) {
		// Server sits at .2; the first peer must not be handed .2.
		probe := &WGProbe{Address: "10.66.0.2/24", Peers: []WGPeer{}}
		if got := nextWGAddress(probe); got != "10.66.0.3/32" {
			t.Fatalf("nextWGAddress = %q, want 10.66.0.3/32", got)
		}
	})

	t.Run("address counts an unmasked allowed_ips as used", func(t *testing.T) {
		// netifd accepts allowed_ips without a mask; .2 is taken.
		probe := &WGProbe{
			Address: "10.66.0.1/24",
			Peers:   []WGPeer{{Section: "wgpeer0", AllowedIPs: []string{"10.66.0.2"}}},
		}
		if got := nextWGAddress(probe); got != "10.66.0.3/32" {
			t.Fatalf("nextWGAddress = %q, want 10.66.0.3/32", got)
		}
	})

	t.Run("address skips a masked allowed_ips in use", func(t *testing.T) {
		probe := &WGProbe{
			Address: "10.66.0.1/24",
			Peers: []WGPeer{
				{Section: "wgpeer0", AllowedIPs: []string{"10.66.0.2/32"}},
				{Section: "wgpeer1", AllowedIPs: []string{"10.66.0.3/32"}},
			},
		}
		if got := nextWGAddress(probe); got != "10.66.0.4/32" {
			t.Fatalf("nextWGAddress = %q, want 10.66.0.4/32", got)
		}
	})
}
