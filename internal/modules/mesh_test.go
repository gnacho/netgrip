package modules

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// The station dump is what the kernel prints: the parser is the only thing
// standing between that text and the node table, so it gets a fixture.
func TestParseStationDump(t *testing.T) {
	dump := `Station aa:bb:cc:00:11:22 (on phy1-mesh0)
	inactive time:	0 ms
	rx bytes:	123456
	rx packets:	789
	signal:  	-52 [-55, -60] dBm
	rx bitrate:	130.0 MBit/s
	tx bitrate:	144.4 MBit/s

Station aa:bb:cc:00:33:44 (on phy1-mesh0)
	inactive time:	12500 ms
	signal:  	-67 dBm
	rx bitrate:	86.6 MBit/s
	tx bitrate:	78.0 MBit/s
`
	links := parseStationDump(dump)
	if len(links) != 2 {
		t.Fatalf("want 2 links, got %d", len(links))
	}
	if links[0].MAC != "AA:BB:CC:00:11:22" {
		t.Errorf("mac: got %q", links[0].MAC)
	}
	if links[0].Signal != -52 {
		t.Errorf("signal: got %d", links[0].Signal)
	}
	if links[0].RxRate != 13000 || links[0].TxRate != 14440 {
		t.Errorf("rates: got %d/%d", links[0].RxRate, links[0].TxRate)
	}
	if links[1].Inactive != 12500 {
		t.Errorf("inactive: got %d", links[1].Inactive)
	}
}

func TestParseStationDumpEmpty(t *testing.T) {
	if links := parseStationDump(""); len(links) != 0 {
		t.Fatalf("want no links, got %d", len(links))
	}
}

func TestRadioDevices(t *testing.T) {
	out := `wireless.radio0=wifi-device
wireless.radio0.type='mac80211'
wireless.default_radio0=wifi-iface
wireless.radio1=wifi-device
wireless.radio11=wifi-device
`
	got := radioDevices(out)
	want := []string{"radio0", "radio1", "radio11"}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
}

func TestMeshOpsRejectsBadInput(t *testing.T) {
	cases := []MeshNodeConfig{
		{Enabled: true, Radio: "radio0", MeshID: ""},                // no id
		{Enabled: true, Radio: "", MeshID: "x"},                     // no radio
		{Enabled: true, Radio: "radio0", MeshID: "x", Key: "short"}, // short key
	}
	for _, c := range cases {
		if _, err := meshOps(c); err == nil {
			t.Errorf("want error for %+v", c)
		}
	}
}

// The name of the interface reaches iw as one argument, as iw printed it.
func TestProbeMeshPassesTheInterfaceNameAsIs(t *testing.T) {
	bin := t.TempDir()
	for name, script := range map[string]string{
		"uci": "#!/bin/sh\necho wireless.radio0=wifi-device\n",
		"iw": `#!/bin/sh
case "$1 $2" in
"phy phy0") echo ' * mesh point' ;;
"dev ") printf 'phy#0\n\tInterface mesh$HOME\n\t\ttype mesh point\n\t\tmesh id home\n' ;;
'dev mesh$HOME') [ "$3 $4 $#" = "station dump 4" ] && echo 'Station aa:bb:cc:00:11:22 (on mesh)' ;;
esac
`,
	} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	old := firewallEnabled
	firewallEnabled = func() bool { return true }
	t.Cleanup(func() { firewallEnabled = old })
	SetUciExecForTest(t, func(args ...string) ([]byte, error) {
		switch args[len(args)-1] {
		case "network.wan":
			return []byte("interface\n"), nil
		case "wireless.radio0.phy":
			return []byte("phy0\n"), nil
		}
		return nil, errors.New("Entry not found")
	})

	p := ProbeMesh()
	if !p.Applicable || len(p.Interfaces) != 1 {
		t.Fatalf("probe = %+v", p)
	}
	got := p.Interfaces[0]
	if got.Ifname != "mesh$HOME" || got.MeshID != "home" || len(got.Links) != 1 || p.Nodes != 1 {
		t.Errorf("interface = %+v, nodes = %d", got, p.Nodes)
	}
}
