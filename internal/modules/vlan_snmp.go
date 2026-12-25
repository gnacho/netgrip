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
// The write side is in vlan_snmp_write.go.

var snmpSwitchPath = "/etc/netgrip/snmp-switch.json"

// snmpWalk runs snmpwalk under the probe deadline, replaceable in tests.
var snmpWalk = func(args ...string) (string, error) {
	// No MIBs: with snmp-mibs installed the names would come out translated.
	out, err := deadlineOutput("snmpwalk", append([]string{"-m", ""}, args...)...)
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
	Configured bool `json:"configured"`
	Reachable  bool `json:"reachable"`
	// Writable is true only after a successful no-op write check; see
	// ConfirmSNMPWrites. "snmpset exists" is not the same as "the switch
	// accepts writes".
	Writable        bool   `json:"writable"`
	WriteAvailable  bool   `json:"write_available"`
	WritesConfirmed bool   `json:"writes_confirmed"`
	Reason          string `json:"reason,omitempty"`
	Host            string `json:"host,omitempty"`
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
	// The stored community is never sent to the browser, so an empty one means
	// "the same", as long as it is the same switch.
	if old := LoadSNMPSwitchConfig(); cfg.Community == "" && cfg.Host == old.Host {
		cfg.Community = old.Community
	}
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

// snmpPortMaps joins dot1dBasePortIfIndex with ifDescr, in both directions. A
// port with no name, or with one that is taken, is called portN: every port
// needs its own name, or it would drop out of a list when it is written back.
func snmpPortMaps(portIfIndex, ifNames string) (bridgeToIf map[int]string, ifToBridge map[string]int) {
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
	bridgeToIf = map[int]string{}
	ifToBridge = map[string]int{}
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
		// The panel takes ports as a comma-separated list.
		name := strings.TrimSpace(strings.ReplaceAll(ifToName[ifIndex], ",", " "))
		if _, taken := ifToBridge[name]; name == "" || taken {
			name = fmt.Sprintf("port%d", bridgePort)
		}
		bridgeToIf[bridgePort] = name
		ifToBridge[name] = bridgePort
	}
	return bridgeToIf, ifToBridge
}

// snmpSnapshot is one read of the switch: VLANs, port maps, PVIDs and the
// PortList width. The writer needs the maps and the PVIDs, which the probe
// throws away.
type snmpSnapshot struct {
	VLANs      []SNMPVLAN
	BridgeToIf map[int]string
	IfToBridge map[string]int
	PVIDs      map[string]int // interface name -> PVID
	Octets     int
	// Values is what the switch answered for each port list and PVID, by OID.
	Values map[string]string
}

func (snap snmpSnapshot) vlan(vid int) *SNMPVLAN {
	for i := range snap.VLANs {
		if snap.VLANs[i].VID == vid {
			return &snap.VLANs[i]
		}
	}
	return nil
}

const (
	oidVLANEgress   = "1.3.6.1.2.1.17.7.1.4.3.1.2"
	oidVLANUntagged = "1.3.6.1.2.1.17.7.1.4.3.1.4"
	oidPortPVID     = "1.3.6.1.2.1.17.7.1.4.5.1.1"
)

// joinSNMPLines puts back together a value snmpwalk wrapped: it breaks a hex
// string every 16 bytes, and the lists of many switches are longer than that.
func joinSNMPLines(raw string) string {
	var out []string
	for _, line := range strings.Split(raw, "\n") {
		if len(out) > 0 && !strings.Contains(line, " = ") {
			out[len(out)-1] += " " + strings.TrimSpace(line)
			continue
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

// snmpReadSwitch walks the tables. ok=false when the switch does not answer.
func snmpReadSwitch(cfg SNMPSwitchConfig) (snmpSnapshot, string) {
	snap := snmpSnapshot{PVIDs: map[string]int{}, Values: map[string]string{}, Octets: 1}
	base := snmpBase(cfg)
	// Without -Ox a port list whose bytes are printable comes out as text: the
	// ports 2 and 10 read as "@@" and the VLAN looked empty.
	hexBase := append([]string{"-Ox"}, base...)
	names, err := snmpWalk(append(base, "1.3.6.1.2.1.17.7.1.4.3.1.1")...)
	if err != nil {
		return snap, "the switch does not answer over SNMP: check the address, the community and that SNMP is on"
	}
	if !strings.Contains(names, "STRING") && !strings.Contains(names, " = \"") {
		return snap, "the switch answers but does not publish its VLANs in the standard table (Q-BRIDGE-MIB), so they cannot be shown or edited here"
	}
	egress, err := snmpWalk(append(hexBase, oidVLANEgress)...)
	if err != nil {
		return snap, "the switch answers names but not the port lists"
	}
	untagged, _ := snmpWalk(append(hexBase, oidVLANUntagged)...)
	portIfIndex, _ := snmpWalk(append(base, "1.3.6.1.2.1.17.1.4.1.2")...)
	ifNames, _ := snmpWalk(append(base, "1.3.6.1.2.1.2.2.1.2")...)
	pvidRaw, _ := snmpWalk(append(base, oidPortPVID)...)

	snap.BridgeToIf, snap.IfToBridge = snmpPortMaps(portIfIndex, ifNames)
	egress, untagged = joinSNMPLines(egress), joinSNMPLines(untagged)
	// A list can carry a port that is in no other table: a link aggregation, for
	// one. It gets a name too, so that an edit keeps it.
	for base, table := range map[string]string{oidVLANEgress: egress, oidVLANUntagged: untagged} {
		for _, line := range strings.Split(table, "\n") {
			oid, raw, ok := snmpValue(line)
			if !ok {
				continue
			}
			vid, ok := oidSuffix(oid)
			if !ok {
				continue
			}
			snap.Values[base+"."+strconv.Itoa(vid)] = raw
			// The switch sets the width of the lists; some reject any other.
			snap.Octets = max(snap.Octets, len(hexBytes(raw)))
			for _, name := range portList(raw, snap.BridgeToIf) {
				if _, known := snap.IfToBridge[name]; !known {
					bp, _ := strconv.Atoi(strings.TrimPrefix(name, "port"))
					snap.BridgeToIf[bp], snap.IfToBridge[name] = name, bp
				}
			}
		}
	}
	snap.VLANs = parseSNMPVLANs(names, egress, untagged, portIfIndex, ifNames)
	maxPort := 0
	for bp := range snap.BridgeToIf {
		if bp > maxPort {
			maxPort = bp
		}
	}
	if maxPort > 0 {
		snap.Octets = max(snap.Octets, (maxPort+7)/8)
	}
	for _, line := range strings.Split(pvidRaw, "\n") {
		oid, raw, ok := snmpValue(line)
		if !ok {
			continue
		}
		bp, ok := oidSuffix(oid)
		if !ok {
			continue
		}
		vid, err := strconv.Atoi(strings.TrimSpace(raw))
		if err != nil {
			continue
		}
		snap.Values[oidPortPVID+"."+strconv.Itoa(bp)] = strconv.Itoa(vid)
		if name := snap.BridgeToIf[bp]; name != "" {
			snap.PVIDs[name] = vid
		}
	}
	return snap, ""
}

// ProbeSNMPVLANs reads the switch's VLANs, if one is configured and answers.
func ProbeSNMPVLANs() SNMPVLANProbe {
	cfg := LoadSNMPSwitchConfig()
	probe := SNMPVLANProbe{
		Host:            cfg.Host,
		CommunitySet:    cfg.Community != "",
		WriteAvailable:  snmpSetAvailable(),
		WritesConfirmed: snmpWritesConfirmed(cfg.Host),
	}
	if cfg.Host == "" {
		probe.Reason = "no managed switch configured"
		return probe
	}
	probe.Configured = true
	if _, err := exec.LookPath("snmpwalk"); err != nil {
		probe.Reason = "snmpwalk is not installed (snmp-utils)"
		return probe
	}
	snap, reason := snmpReadSwitch(cfg)
	if reason != "" {
		probe.Reason = reason
		return probe
	}
	probe.Reachable = true
	probe.VLANs = snap.VLANs
	probe.Writable = probe.WritesConfirmed
	if len(probe.VLANs) == 0 {
		probe.Reason = "the switch answers but reports no VLANs"
		return probe
	}
	if probe.Writable {
		probe.Reason = ""
	} else if !probe.WriteAvailable {
		probe.Reason = "read only: snmpset is not installed (snmp-utils)"
	} else {
		probe.Reason = "read only until a write is confirmed: check it on this card first"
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
	bridgeToIf, _ := snmpPortMaps(portIfIndex, ifNames)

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
