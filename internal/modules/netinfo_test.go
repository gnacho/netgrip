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
