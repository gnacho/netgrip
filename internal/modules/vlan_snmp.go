package modules

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// Third-party managed switch over SNMP (#956). The LGS310C and friends expose
// the standard Q-BRIDGE-MIB: VLANs and port membership can be read with
// net-snmp, and they can be written if the switch implements the read-write
// columns.
//
// This slice is deliberately read only. NetGrip already writes its own DSA
// switches through UCI; writing another vendor's VLAN table over SNMP is a
// different risk (a wrong PVID cuts a port) and gets its own change once a
// switch answers here. The panel says so instead of pretending.

var snmpSwitchPath = "/etc/netgrip/snmp-switch.json"

// snmpWalk is exec.Command("snmpwalk", ...).Output, replaceable in tests.
var snmpWalk = func(args ...string) (string, error) {
	out, err := exec.Command("snmpwalk", args...).Output()
	if err != nil {
		return "", err
	}
	return string(out), nil
}

type SNMPSwitchConfig struct {
	Host      string `json:"host"`
	Community string `json:"community"`
}

type SNMPVLAN struct {
	VID      int      `json:"vid"`
	Name     string   `json:"name"`
	Untagged []string `json:"untagged,omitempty"`
	Tagged   []string `json:"tagged,omitempty"`
}

type SNMPVLANProbe struct {
	Configured bool   `json:"configured"`
	Reachable  bool   `json:"reachable"`
	Writable   bool   `json:"writable"`
	Reason     string `json:"reason,omitempty"`
	Host       string `json:"host,omitempty"`
	// CommunitySet says whether a community is stored, never its value.
	CommunitySet bool       `json:"community_set"`
	VLANs        []SNMPVLAN `json:"vlans,omitempty"`
}

func LoadSNMPSwitchConfig() SNMPSwitchConfig {
	data, err := os.ReadFile(snmpSwitchPath)
	if err != nil {
		return SNMPSwitchConfig{}
	}
	var cfg SNMPSwitchConfig
	if json.Unmarshal(data, &cfg) != nil {
		return SNMPSwitchConfig{}
	}
	return cfg
}

func SaveSNMPSwitchConfig(cfg SNMPSwitchConfig) error {
	cfg.Host = strings.TrimSpace(cfg.Host)
	cfg.Community = strings.TrimSpace(cfg.Community)
	if cfg.Host != "" && cfg.Community == "" {
		return fmt.Errorf("a community is required to read the switch")
	}
	if err := os.MkdirAll(filepath.Dir(snmpSwitchPath), 0755); err != nil {
		return err
	}
	data, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	return os.WriteFile(snmpSwitchPath, data, 0600)
}

// ProbeSNMPVLANs reads the switch's VLANs, if one is configured and answers.
func ProbeSNMPVLANs() SNMPVLANProbe {
	cfg := LoadSNMPSwitchConfig()
	probe := SNMPVLANProbe{Host: cfg.Host, Writable: false, CommunitySet: cfg.Community != ""}
	if cfg.Host == "" {
		probe.Reason = "no managed switch configured"
		return probe
	}
	probe.Configured = true
	if _, err := exec.LookPath("snmpwalk"); err != nil {
		probe.Reason = "snmpwalk is not installed (net-snmp-utils)"
		return probe
	}
	base := []string{"-v2c", "-c", cfg.Community, "-t", "3", "-r", "1", cfg.Host}

	names, err := snmpWalk(append(base, "1.3.6.1.2.1.17.7.1.4.3.1.1")...)
	if err != nil {
		probe.Reason = "the switch does not answer Q-BRIDGE (dot1qVlanStaticTable)"
		return probe
	}
	egress, err := snmpWalk(append(base, "1.3.6.1.2.1.17.7.1.4.3.1.2")...)
	if err != nil {
		probe.Reason = "the switch answers names but not the port lists"
		return probe
	}
	untagged, _ := snmpWalk(append(base, "1.3.6.1.2.1.17.7.1.4.3.1.4")...)
	portIfIndex, _ := snmpWalk(append(base, "1.3.6.1.2.1.17.1.4.1.2")...)
	ifNames, _ := snmpWalk(append(base, "1.3.6.1.2.1.2.2.1.2")...)

	probe.Reachable = true
	probe.VLANs = parseSNMPVLANs(names, egress, untagged, portIfIndex, ifNames)
	if len(probe.VLANs) == 0 {
		probe.Reason = "the switch answers but reports no VLANs"
	} else {
		probe.Reason = "read only: writing another vendor's VLAN table over SNMP is a separate change"
	}
	return probe
}

// snmpValue splits one snmpwalk line into its OID and the value that follows
// " = ". Missing markers return ok=false.
func snmpValue(line string) (oid string, raw string, ok bool) {
	line = strings.TrimSpace(line)
	idx := strings.Index(line, " = ")
	if idx <= 0 {
		return "", "", false
	}
	oid = strings.TrimPrefix(line[:idx], "SNMPv2-SMI::")
	raw = strings.TrimSpace(line[idx+3:])
	for _, prefix := range []string{"STRING: ", "Hex-STRING: ", "INTEGER: ", "Gauge32: ", "OID: "} {
		raw = strings.TrimPrefix(raw, prefix)
	}
	return oid, raw, true
}

// oidSuffix returns the last number of an OID, which is the table index
// (VLAN id or bridge port) for the tables this file reads.
func oidSuffix(oid string) (int, bool) {
	parts := strings.Split(oid, ".")
	if len(parts) == 0 {
		return 0, false
	}
	n, err := strconv.Atoi(parts[len(parts)-1])
	return n, err == nil
}

func hexBytes(raw string) []byte {
	fields := strings.Fields(raw)
	out := make([]byte, 0, len(fields))
	for _, f := range fields {
		v, err := strconv.ParseUint(f, 16, 8)
		if err != nil {
			return nil
		}
		out = append(out, byte(v))
	}
	return out
}

// portList decodes a Q-BRIDGE PortList: bit 0 is the most significant bit of
// the first octet and stands for bridge port 1. bridgeToIf maps a bridge port
// number to an interface name.
func portList(raw string, bridgeToIf map[int]string) []string {
	bits := hexBytes(raw)
	if len(bits) == 0 {
		return nil
	}
	var ports []string
	for i := 0; i < len(bits)*8; i++ {
		if bits[i/8]&(0x80>>uint(i%8)) == 0 {
			continue
		}
		bridgePort := i + 1
		name := bridgeToIf[bridgePort]
		if name == "" {
			name = fmt.Sprintf("port%d", bridgePort)
		}
		ports = append(ports, name)
	}
	return ports
}

// parseSNMPVLANs joins the four walks. It is pure so the fixtures in the tests
// are the contract.
func parseSNMPVLANs(names, egress, untagged, portIfIndex, ifNames string) []SNMPVLAN {
	ifToName := map[int]string{}
	for _, line := range strings.Split(ifNames, "\n") {
		oid, raw, ok := snmpValue(line)
		if !ok {
			continue
		}
		idx, ok := oidSuffix(oid)
		if !ok {
			continue
		}
		ifToName[idx] = strings.Trim(raw, "\"")
	}
	bridgeToIf := map[int]string{}
	for _, line := range strings.Split(portIfIndex, "\n") {
		oid, raw, ok := snmpValue(line)
		if !ok {
			continue
		}
		bridgePort, ok := oidSuffix(oid)
		if !ok {
			continue
		}
		ifIndex, err := strconv.Atoi(strings.TrimSpace(raw))
		if err != nil {
			continue
		}
		if name := ifToName[ifIndex]; name != "" {
			bridgeToIf[bridgePort] = name
		}
	}

	found := map[int]*SNMPVLAN{}
	get := func(vid int) *SNMPVLAN {
		if v, ok := found[vid]; ok {
			return v
		}
		v := &SNMPVLAN{VID: vid}
		found[vid] = v
		return v
	}
	for _, line := range strings.Split(names, "\n") {
		oid, raw, ok := snmpValue(line)
		if !ok {
			continue
		}
		vid, ok := oidSuffix(oid)
		if !ok {
			continue
		}
		get(vid).Name = strings.Trim(raw, "\"")
	}
	untaggedByVID := map[int][]string{}
	for _, line := range strings.Split(untagged, "\n") {
		oid, raw, ok := snmpValue(line)
		if !ok {
			continue
		}
		vid, ok := oidSuffix(oid)
		if !ok {
			continue
		}
		untaggedByVID[vid] = portList(raw, bridgeToIf)
	}
	for _, line := range strings.Split(egress, "\n") {
		oid, raw, ok := snmpValue(line)
		if !ok {
			continue
		}
		vid, ok := oidSuffix(oid)
		if !ok {
			continue
		}
		v := get(vid)
		untaggedHere := map[string]bool{}
		for _, p := range untaggedByVID[vid] {
			untaggedHere[p] = true
		}
		for _, p := range portList(raw, bridgeToIf) {
			if untaggedHere[p] {
				v.Untagged = append(v.Untagged, p)
			} else {
				v.Tagged = append(v.Tagged, p)
			}
		}
	}
	out := make([]SNMPVLAN, 0, len(found))
	for _, v := range found {
		if v.VID <= 0 {
			continue
		}
		sort.Strings(v.Untagged)
		sort.Strings(v.Tagged)
		out = append(out, *v)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].VID < out[j].VID })
	return out
}

// SetSNMPSwitchPathForTest points the config at a temp file.
func SetSNMPSwitchPathForTest(path string) func() {
	old := snmpSwitchPath
	snmpSwitchPath = path
	return func() { snmpSwitchPath = old }
}
