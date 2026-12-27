package modules

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestProbeCableTest(t *testing.T) {
	origTool, origPorts, origRun := cableToolInstalled, cableBridgePorts, runCableTest
	t.Cleanup(func() { cableToolInstalled, cableBridgePorts, runCableTest = origTool, origPorts, origRun })

	good := "Cable test completed for device lan1.\nPair A code OK\n"
	for _, tc := range []struct {
		name       string
		tool       bool
		ports      []string
		out        string
		err        error
		tested     []string
		applicable bool
		missing    string
	}{
		{name: "no ethtool", ports: []string{"lan1"}, missing: "ethtool-full"},
		{name: "no ports", tool: true},
		{name: "only WiFi", tool: true, ports: []string{"phy0-ap0", "wlan0"}},
		{name: "each wired port once, in order", tool: true, ports: []string{"lan2", "phy1-ap0", "lan1"},
			out: good, tested: []string{"lan1", "lan2"}, applicable: true},
		{name: "tiny ethtool stops at the first port", tool: true, ports: []string{"lan1", "lan2"},
			out: "ethtool: bad command line argument(s): built without netlink support", err: errors.New("exit status 1"),
			tested: []string{"lan1"}, missing: "ethtool-full"},
		{name: "driver without cable test", tool: true, ports: []string{"lan1"},
			out: "netlink error: Operation not supported", err: errors.New("exit status 95"),
			tested: []string{"lan1"}, applicable: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var tested []string
			cableToolInstalled = func() bool { return tc.tool }
			cableBridgePorts = func() map[string]bool {
				ports := map[string]bool{}
				for _, p := range tc.ports {
					ports[p] = true
				}
				return ports
			}
			runCableTest = func(port string) (string, error) {
				tested = append(tested, port)
				return tc.out, tc.err
			}
			probe := ProbeCableTest()
			if !slices.Equal(tested, tc.tested) {
				t.Errorf("tested %v, want %v", tested, tc.tested)
			}
			if probe.Applicable != tc.applicable || probe.MissingTool != tc.missing {
				t.Errorf("applicable=%v missing=%q, want %v %q", probe.Applicable, probe.MissingTool, tc.applicable, tc.missing)
			}
			// The card reads ports.length: null shows the error screen (#1772).
			raw, err := json.Marshal(probe)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(raw), `"ports":null`) {
				t.Errorf("ports is null in %s", raw)
			}
			for _, p := range probe.Ports {
				if p.Supported != (tc.err == nil) {
					t.Errorf("%s supported=%v with error %v", p.Port, p.Supported, tc.err)
				}
			}
		})
	}
}
