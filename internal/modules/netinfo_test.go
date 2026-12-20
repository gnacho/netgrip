package modules

import "testing"

// In AP mode the live uplink resolves to the LAN bridge, so the WAN port has
// to be named from the board description or the mode probe asks whether
// br-lan is a slave of itself (measured on a lab router, #819).
func TestBoardWanPort(t *testing.T) {
	cases := []struct {
		name  string
		board string
		want  string
	}{
		{
			name:  "device",
			board: `{"network":{"lan":{"ports":["lan1"]},"wan":{"device":"wan","protocol":"dhcp"}}}`,
			want:  "wan",
		},
		{
			name:  "renamed device",
			board: `{"network":{"wan":{"device":"eth1","protocol":"dhcp"}}}`,
			want:  "eth1",
		},
		{
			name:  "ports only",
			board: `{"network":{"wan":{"ports":["wan","usb0"],"protocol":"dhcp"}}}`,
			want:  "wan",
		},
		{name: "no wan", board: `{"network":{"lan":{"ports":["lan1"]}}}`, want: ""},
		{name: "no network", board: `{"model":{"id":"x"}}`, want: ""},
		{name: "empty", board: "", want: ""},
		{name: "garbage", board: "not json", want: ""},
	}
	for _, c := range cases {
		if got := boardWanPort([]byte(c.board)); got != c.want {
			t.Errorf("%s: boardWanPort = %q, want %q", c.name, got, c.want)
		}
	}
}

// La marca de "puerto WAN de la placa" no depende del estado del enlace: con
// la WAN caída (wanActive = false) el puerto que declara /etc/board.json
// sigue saliendo como boardWan, para que el Overview lo nombre en vez de
// inventar un uplink desde un puerto LAN con clientes (#1319).
func TestWanPortFlags(t *testing.T) {
	cases := []struct {
		name                  string
		base, wanBase, board  string
		wanActive             bool
		wantWan, wantBoardWan bool
	}{
		{
			name:         "wan activa marca wan y board",
			base:         "wan",
			wanBase:      "wan",
			board:        "wan",
			wanActive:    true,
			wantWan:      true,
			wantBoardWan: true,
		},
		{
			name:         "wan caída deja wan a false pero board sigue",
			base:         "wan",
			wanBase:      "wan",
			board:        "wan",
			wanActive:    false,
			wantWan:      false,
			wantBoardWan: true,
		},
		{
			name:         "puerto WAN renombrado en la placa",
			base:         "eth1",
			wanBase:      "wan",
			board:        "eth1",
			wanActive:    false,
			wantWan:      false,
			wantBoardWan: true,
		},
		{
			name:         "sin declaración en board.json no hay board",
			base:         "wan",
			wanBase:      "wan",
			board:        "",
			wanActive:    false,
			wantWan:      false,
			wantBoardWan: false,
		},
		{
			name:         "un lan nunca es wan",
			base:         "lan1",
			wanBase:      "wan",
			board:        "wan",
			wanActive:    true,
			wantWan:      false,
			wantBoardWan: false,
		},
	}
	for _, c := range cases {
		wan, board := wanPortFlags(c.base, c.wanBase, c.board, c.wanActive)
		if wan != c.wantWan || board != c.wantBoardWan {
			t.Errorf("%s: wanPortFlags(%q, %q, %q, %v) = (wan %v, board %v), want (wan %v, board %v)",
				c.name, c.base, c.wanBase, c.board, c.wanActive, wan, board, c.wantWan, c.wantBoardWan)
		}
	}
}
