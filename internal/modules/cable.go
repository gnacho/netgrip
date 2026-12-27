package modules

import (
	"maps"
	"os/exec"
	"slices"
	"strings"
)

type CableTestResult struct {
	Port       string `json:"port"`
	Supported  bool   `json:"supported"`
	PairStatus string `json:"pair_status,omitempty"`
	Length     string `json:"length,omitempty"`
	Error      string `json:"error,omitempty"`
}

type CableTestProbe struct {
	Applicable  bool              `json:"applicable"`
	MissingTool string            `json:"missing_tool,omitempty"`
	Ports       []CableTestResult `json:"ports"`
}

// Seams for tests.
var (
	cableToolInstalled = func() bool { _, err := exec.LookPath("ethtool"); return err == nil }
	cableBridgePorts   = bridgePorts
	runCableTest       = func(port string) (string, error) {
		out, err := deadlineCombined(deadlineAction, "ethtool", "--cable-test", port)
		return string(out), err
	}
)

// ProbeCableTest tests every wired port of the LAN bridge, once each: the
// test drops the link while it runs. Ports is never nil, because the panel
// reads its length (#1772).
func ProbeCableTest() CableTestProbe {
	probe := CableTestProbe{Ports: []CableTestResult{}}
	if !cableToolInstalled() {
		probe.MissingTool = "ethtool-full"
		return probe
	}
	for _, port := range slices.Sorted(maps.Keys(cableBridgePorts())) {
		if strings.HasPrefix(port, "phy") || strings.HasPrefix(port, "wlan") || isWirelessNetdev(port) {
			continue
		}
		out, err := runCableTest(port)
		// The cable test needs the full ethtool build with netlink support;
		// the tiny variant prints a netlink error even though the binary
		// exists.
		if strings.Contains(strings.ToLower(out), "netlink support") {
			return CableTestProbe{MissingTool: "ethtool-full", Ports: []CableTestResult{}}
		}
		probe.Ports = append(probe.Ports, cableResult(port, out, err))
	}
	probe.Applicable = len(probe.Ports) > 0
	return probe
}

func cableResult(port, output string, err error) CableTestResult {
	result := CableTestResult{Port: port}
	if err != nil {
		if strings.Contains(strings.ToLower(output), "not supported") {
			result.Error = "not supported"
			return result
		}
		result.Error = strings.TrimSpace(output)
		if result.Error == "" {
			result.Error = err.Error()
		}
		return result
	}

	result.Supported = true
	result.PairStatus = parseCableStatus(output)
	result.Length = parseCableLength(output)
	return result
}

func parseCableStatus(output string) string {
	lines := strings.Split(output, "\n")
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if strings.Contains(line, "Pair") || strings.Contains(line, "pair") {
			if strings.Contains(line, "OK") || strings.Contains(line, "ok") {
				return "ok"
			}
			if strings.Contains(line, "Open") || strings.Contains(line, "open") {
				return "open"
			}
			if strings.Contains(line, "Short") || strings.Contains(line, "short") {
				return "short"
			}
			return line
		}
	}
	return "unknown"
}

func parseCableLength(output string) string {
	lines := strings.Split(output, "\n")
	for _, line := range lines {
		if strings.Contains(line, "Length") || strings.Contains(line, "length") ||
			strings.Contains(line, "Distance") || strings.Contains(line, "distance") {
			parts := strings.SplitN(line, ":", 2)
			if len(parts) == 2 {
				val := strings.TrimSpace(parts[1])
				if i := strings.Index(val, ","); i >= 0 {
					val = strings.TrimSpace(val[:i])
				}
				return val
			}
		}
	}
	return ""
}
