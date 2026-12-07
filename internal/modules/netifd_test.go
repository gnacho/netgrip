package modules

import "testing"

func TestConfiguredProtosSkipsDisabledAndEmpty(t *testing.T) {
	show := `network.loopback=interface
network.loopback.proto='static'
network.wgserver=interface
network.wgserver.proto='wireguard'
network.wg0=interface
network.wg0.proto='wireguard'
network.wg0.auto='0'
network.lan=interface
network.lan.proto='static'
network.lan.auto='0'
network.empty=interface
network.empty.proto='none'
`
	got := configuredProtos(show)
	if len(got) != 2 {
		t.Fatalf("configured protos = %+v, want 2 entries", got)
	}
	byName := map[string]string{}
	for _, p := range got {
		byName[p.Iface] = p.Proto
	}
	if byName["loopback"] != "static" || byName["wgserver"] != "wireguard" {
		t.Fatalf("configured protos = %+v", byName)
	}
}

func TestStaleProtoHandlers(t *testing.T) {
	protos := []configuredProto{
		{Iface: "lan", Proto: "static"}, // no handler on disk: skip
		{Iface: "wgserver", Proto: "wireguard"},
		{Iface: "wg0", Proto: "wireguard"},
	}
	handlers := map[string]bool{"wireguard": true}
	status := map[string]string{
		"lan":      "none",
		"wgserver": "none",
		"wg0":      "wireguard",
	}
	got := staleProtoHandlers(protos, handlers, func(iface string) string { return status[iface] })
	if len(got) != 1 || got[0] != "wgserver" {
		t.Fatalf("stale = %v, want [wgserver]", got)
	}
}

func TestStaleProtoHandlersEmptyWhenUnknown(t *testing.T) {
	protos := []configuredProto{{Iface: "wgserver", Proto: "wireguard"}}
	handlers := map[string]bool{"wireguard": true}
	got := staleProtoHandlers(protos, handlers, func(string) string { return "" })
	if len(got) != 0 {
		t.Fatalf("stale = %v, want none when status is unknown", got)
	}
}
