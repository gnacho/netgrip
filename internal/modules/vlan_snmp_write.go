package modules

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Writing another vendor's VLAN table over SNMP (#956), second slice.
//
// What is written, and nothing else:
//
//   - dot1qVlanStaticEgressPorts and dot1qVlanStaticUntaggedPorts of existing
//     VLANs (membership): the edited one, and the one a port moves from or to,
//     because a port is untagged in one VLAN only, and
//   - dot1qPvid per port, because an untagged port has to land somewhere.
//
// What is NOT written: creating or destroying a VLAN (dot1qVlanStaticRowStatus).
// Those leave a half-made VLAN when a SET fails in the middle, and the issue's
// acceptance is about membership. The card only offers editing existing VLANs.
//
// Every write is read back and, if the switch did not end where it was asked
// to, the previous port lists and PVIDs are restored. A wrong PVID cuts a
// port, so the safe direction is to put it back.

var (
	snmpSet = func(args ...string) (string, error) {
		out, err := deadlineOutput("snmpset", append([]string{"-m", ""}, args...)...)
		if err != nil {
			return "", err
		}
		return string(out), nil
	}
)

// snmpLookPath is exec.LookPath behind a var so tests can answer it.
var snmpLookPath = exec.LookPath

// snmpSetAvailable reports whether the snmpset binary is installed.
func snmpSetAvailable() bool {
	_, err := snmpLookPath("snmpset")
	return err == nil
}

// snmpWriteCheck remembers a confirmed write per host, for a while: the
// confirmation is a real SET, and repeating it on every poll would be a write
// per GET.
const snmpWriteCheckTTL = 10 * time.Minute

var (
	snmpWriteMu   sync.Mutex
	snmpWriteHost string
	snmpWriteAt   time.Time
)

func snmpWritesConfirmed(host string) bool {
	snmpWriteMu.Lock()
	defer snmpWriteMu.Unlock()
	return host != "" && host == snmpWriteHost && time.Since(snmpWriteAt) < snmpWriteCheckTTL
}

func snmpMarkConfirmed(host string) {
	snmpWriteMu.Lock()
	snmpWriteHost, snmpWriteAt = host, time.Now()
	snmpWriteMu.Unlock()
}

// snmpSetForTest clears the confirmation and swaps the snmpset seam.
func SetSNMPSetForTest(t testT, fn func(args ...string) (string, error)) {
	t.Helper()
	old := snmpSet
	snmpSet = fn
	t.Cleanup(func() {
		snmpSet = old
		snmpWriteMu.Lock()
		snmpWriteHost, snmpWriteAt = "", time.Time{}
		snmpWriteMu.Unlock()
	})
}

func snmpBase(cfg SNMPSwitchConfig) []string {
	return []string{"-v2c", "-c", cfg.Community, "-t", "3", "-r", "1", cfg.Host}
}

// setValues sends the values in one request, which the switch applies whole or
// not at all.
func setValues(cfg SNMPSwitchConfig, ops []snmpSetOp, prev bool) error {
	args := snmpBase(cfg)
	for _, op := range ops {
		value := op.Value
		if prev {
			value = op.Prev
		}
		args = append(args, op.OID, op.Kind, value)
	}
	if _, err := snmpSet(args...); err != nil {
		return fmt.Errorf("set %s: %w", ops[0].OID, err)
	}
	return nil
}

// ConfirmSNMPWrites proves the switch accepts writes without changing
// anything: it sets a PortList to the value it already has, then reads it
// back. A read-only community fails here instead of halfway through a
// membership change.
func ConfirmSNMPWrites() (SNMPVLANProbe, error) {
	cfg := LoadSNMPSwitchConfig()
	if cfg.Host == "" {
		return ProbeSNMPVLANs(), fmt.Errorf("no managed switch configured")
	}
	if !snmpSetAvailable() {
		return ProbeSNMPVLANs(), fmt.Errorf("snmpset is not installed (snmp-utils)")
	}
	snap, reason := snmpReadSwitch(cfg)
	if reason != "" {
		return ProbeSNMPVLANs(), fmt.Errorf("%s", reason)
	}
	if len(snap.VLANs) == 0 {
		return ProbeSNMPVLANs(), fmt.Errorf("the switch reports no VLANs to test against")
	}
	vlan := snap.VLANs[0]
	oid := oidVLANEgress + "." + strconv.Itoa(vlan.VID)
	current := snap.Values[oid]
	if err := setValues(cfg, []snmpSetOp{{OID: oid, Kind: "x", Value: current}}, false); err != nil {
		return ProbeSNMPVLANs(), fmt.Errorf("the switch refuses writes: %w", err)
	}
	// Read it back: some agents accept the SET and ignore it.
	after, err := snmpWalk(append(append([]string{"-Ox"}, snmpBase(cfg)...), oid)...)
	if err != nil {
		return ProbeSNMPVLANs(), fmt.Errorf("the switch accepted the write but did not answer the read back")
	}
	if got := firstHexValue(joinSNMPLines(after)); got != "" && normHex(got) != normHex(current) {
		return ProbeSNMPVLANs(), fmt.Errorf("the switch accepted the write but kept another value: writes are not honoured")
	}
	snmpMarkConfirmed(cfg.Host)
	probe := ProbeSNMPVLANs()
	return probe, nil
}

// normHex compares two Hex-STRING renderings ignoring case and spacing.
func normHex(v string) string {
	return strings.ToUpper(strings.Join(strings.Fields(v), ""))
}

// firstHexValue returns the first Hex-STRING value of a single-OID walk.
func firstHexValue(raw string) string {
	for _, line := range strings.Split(raw, "\n") {
		if _, value, ok := snmpValue(line); ok {
			return value
		}
	}
	return ""
}

// hexPortList encodes a set of bridge ports as a Q-BRIDGE PortList of the
// device's width. Bit 0 is the most significant bit of the first octet.
func hexPortList(ports map[int]bool, octets int) string {
	if octets < 1 {
		octets = 1
	}
	buf := make([]byte, octets)
	for port := range ports {
		if port < 1 {
			continue
		}
		idx := port - 1
		if idx/8 >= len(buf) {
			continue
		}
		buf[idx/8] |= 0x80 >> uint(idx%8)
	}
	parts := make([]string, len(buf))
	for i, b := range buf {
		parts[i] = fmt.Sprintf("%02X", b)
	}
	return strings.Join(parts, " ")
}

// vlanPortBits turns a VLAN's membership names into bridge ports.
func vlanPortBits(v SNMPVLAN, ifToBridge map[string]int) map[int]bool {
	bits := map[int]bool{}
	for _, name := range append(append([]string{}, v.Untagged...), v.Tagged...) {
		if bp, ok := ifToBridge[name]; ok {
			bits[bp] = true
		}
	}
	return bits
}

// untaggedBits is the untagged half of that.
func untaggedBits(v SNMPVLAN, ifToBridge map[string]int) map[int]bool {
	bits := map[int]bool{}
	for _, name := range v.Untagged {
		if bp, ok := ifToBridge[name]; ok {
			bits[bp] = true
		}
	}
	return bits
}

// SNMPSetPlan is one SET the panel would apply, with the value that is there
// now. The card shows it before writing: on a path with no hardware to test
// against, seeing the exact OIDs and octets is the cheapest safety net there
// is.
type SNMPSetPlan struct {
	OID   string `json:"oid"`
	Value string `json:"value"`
	Prev  string `json:"prev,omitempty"`
}

// PlanSNMPMembership returns the SETs a membership change would make,
// without writing anything.
func PlanSNMPMembership(vid int, untagged, tagged []string) ([]SNMPSetPlan, error) {
	cfg := LoadSNMPSwitchConfig()
	if cfg.Host == "" {
		return nil, fmt.Errorf("no managed switch configured")
	}
	snap, reason := snmpReadSwitch(cfg)
	if reason != "" {
		return nil, fmt.Errorf("%s", reason)
	}
	cur := snap.vlan(vid)
	if cur == nil {
		return nil, fmt.Errorf("VLAN %d does not exist on the switch (the panel does not create VLANs over SNMP)", vid)
	}
	ops, err := planSNMPMembership(*cur, untagged, tagged, snap)
	if err == nil {
		err = guardRouterPort(cfg, snap, ops)
	}
	if err != nil {
		return nil, err
	}
	out := make([]SNMPSetPlan, 0, len(ops))
	for _, op := range ops {
		out = append(out, SNMPSetPlan{OID: op.OID, Value: op.Value, Prev: op.Prev})
	}
	return out, nil
}

// snmpSetOp is one value with the one that was there before, for rollback.
type snmpSetOp struct {
	OID   string
	Kind  string
	Value string
	Prev  string
	// VID is the VLAN of a port list, 0 for a PVID. The two lists of a VLAN go
	// in the same request: apart, a switch can refuse the state in between.
	VID int
}

// planSNMPMembership builds the SETs for a target membership. Pure, so the
// tests are the contract.
//
// Rules:
//   - the target untagged and tagged sets must be disjoint and use known ports;
//   - a port that becomes untagged gets PVID = vid and leaves the VLAN it was
//     untagged in: staying in both, it would keep receiving the old network's
//     broadcasts;
//   - a port that stops being untagged goes back to the default VLAN, untagged
//     and with PVID 1, because a port with no untagged VLAN drops frames;
//   - VLAN 1 itself cannot lose untagged ports this way: the default has to
//     keep them.
func planSNMPMembership(cur SNMPVLAN, wantUntagged, wantTagged []string, snap snmpSnapshot) ([]snmpSetOp, error) {
	for _, name := range append(append([]string{}, wantUntagged...), wantTagged...) {
		if _, ok := snap.IfToBridge[name]; !ok {
			return nil, fmt.Errorf("port %q does not exist on the switch", name)
		}
	}
	untagged, tagged, before := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, name := range wantUntagged {
		if untagged[name] {
			return nil, fmt.Errorf("port %q is listed twice as untagged", name)
		}
		untagged[name] = true
	}
	for _, name := range wantTagged {
		if untagged[name] {
			return nil, fmt.Errorf("port %q cannot be tagged and untagged in the same VLAN", name)
		}
		tagged[name] = true
	}
	var added, removed []string
	for _, name := range cur.Untagged {
		before[name] = true
		if !untagged[name] {
			removed = append(removed, name)
		}
	}
	for name := range untagged {
		if !before[name] {
			added = append(added, name)
		}
	}
	sort.Strings(added)
	sort.Strings(removed)

	// lists is the change of one VLAN's two port lists, if there is any.
	lists := func(v SNMPVLAN, untagged, tagged []string) []snmpSetOp {
		target := SNMPVLAN{VID: v.VID, Untagged: untagged, Tagged: tagged}
		var ops []snmpSetOp
		for _, l := range []struct {
			base string
			bits map[int]bool
		}{
			{oidVLANEgress, vlanPortBits(target, snap.IfToBridge)},
			{oidVLANUntagged, untaggedBits(target, snap.IfToBridge)},
		} {
			oid := l.base + "." + strconv.Itoa(v.VID)
			prev, value := snap.Values[oid], hexPortList(l.bits, snap.Octets)
			if normHex(prev) != normHex(value) {
				ops = append(ops, snmpSetOp{OID: oid, Kind: "x", Value: value, Prev: prev, VID: v.VID})
			}
		}
		return ops
	}
	pvid := func(names []string, vid int) (ops []snmpSetOp) {
		for _, name := range names {
			oid := oidPortPVID + "." + strconv.Itoa(snap.IfToBridge[name])
			if prev := snap.Values[oid]; prev != strconv.Itoa(vid) {
				// The PVID is an Unsigned32: some switches refuse an INTEGER.
				ops = append(ops, snmpSetOp{OID: oid, Kind: "u", Value: strconv.Itoa(vid), Prev: prev})
			}
		}
		return ops
	}
	without := func(list []string, drop []string) []string {
		return slices.DeleteFunc(slices.Clone(list), func(n string) bool { return slices.Contains(drop, n) })
	}

	// A port is never left out of both VLANs: it joins one before it leaves the
	// other.
	ops := []snmpSetOp{}
	if len(removed) > 0 {
		if cur.VID == 1 {
			return nil, fmt.Errorf("the default VLAN cannot lose its untagged ports from here: move them to another VLAN first")
		}
		vlan1 := snap.vlan(1)
		if vlan1 == nil {
			return nil, fmt.Errorf("VLAN 1 is not present, so there is nowhere safe to send %s", strings.Join(removed, ", "))
		}
		back := append(without(vlan1.Untagged, removed), removed...)
		ops = append(ops, lists(*vlan1, back, without(vlan1.Tagged, removed))...)
	}
	ops = append(ops, lists(cur, wantUntagged, wantTagged)...)
	ops = append(ops, pvid(added, cur.VID)...)
	ops = append(ops, pvid(removed, 1)...)
	for _, v := range snap.VLANs {
		if v.VID == cur.VID || !slices.ContainsFunc(v.Untagged, func(n string) bool { return slices.Contains(added, n) }) {
			continue
		}
		moved := lists(v, without(v.Untagged, added), v.Tagged)
		// Joining VLAN 1 for one port and leaving it for another is one change
		// of the same lists.
		if v.VID == 1 && len(removed) > 0 {
			back := append(without(v.Untagged, append(slices.Clone(added), removed...)), removed...)
			moved = lists(v, back, without(v.Tagged, removed))
			for i := range moved {
				if k := slices.IndexFunc(ops, func(op snmpSetOp) bool { return op.OID == moved[i].OID }); k >= 0 {
					moved[i].Prev = ops[k].Value
				}
			}
		}
		ops = append(ops, moved...)
	}
	if len(ops) == 0 {
		return nil, fmt.Errorf("nothing to change")
	}
	return ops, nil
}

// snmpRouterMAC is the address this router talks to the switch with,
// replaceable in tests.
var snmpRouterMAC = func(host string) string {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	out, err := deadlineOutput("ip", "route", "get", host)
	if err != nil {
		return ""
	}
	fields := strings.Fields(string(out))
	i := slices.Index(fields, "dev")
	if i < 0 || i+1 >= len(fields) {
		return ""
	}
	mac, _ := os.ReadFile("/sys/class/net/" + fields[i+1] + "/address")
	return strings.TrimSpace(string(mac))
}

// snmpRouterPort is the switch port this router is behind, from the switch's
// own address table. Empty when it does not say.
func snmpRouterPort(cfg SNMPSwitchConfig, snap snmpSnapshot) string {
	hw, err := net.ParseMAC(snmpRouterMAC(cfg.Host))
	if err != nil {
		return ""
	}
	index := ""
	for _, b := range hw {
		index += "." + strconv.Itoa(int(b))
	}
	// dot1dTpFdbPort, and dot1qTpFdbPort for the switches that only fill the
	// table split by VLAN.
	oids := []string{"1.3.6.1.2.1.17.4.3.1.2" + index}
	for _, v := range snap.VLANs[:min(len(snap.VLANs), 16)] {
		oids = append(oids, "1.3.6.1.2.1.17.7.1.2.2.1.2."+strconv.Itoa(v.VID)+index)
	}
	for _, oid := range oids {
		out, err := snmpWalk(append(snmpBase(cfg), oid)...)
		if err != nil {
			continue
		}
		if bp, err := strconv.Atoi(firstHexValue(out)); err == nil && snap.BridgeToIf[bp] != "" {
			return snap.BridgeToIf[bp]
		}
	}
	return ""
}

// guardRouterPort refuses a plan that changes the port this router is behind.
// The switch would stop answering, and the rollback goes over the same port.
func guardRouterPort(cfg SNMPSwitchConfig, snap snmpSnapshot, ops []snmpSetOp) error {
	port := snmpRouterPort(cfg, snap)
	if port == "" {
		return nil
	}
	bp := snap.IfToBridge[port]
	has := func(list string) bool { return slices.Contains(portList(list, snap.BridgeToIf), port) }
	for _, op := range ops {
		cut := op.OID == oidPortPVID+"."+strconv.Itoa(bp)
		if strings.HasPrefix(op.OID, oidVLANUntagged+".") {
			cut = has(op.Prev) && !has(op.Value)
		}
		if cut {
			return fmt.Errorf("%s is the port this router reaches the switch through: changing it would cut the connection, and the change could not be undone from here", port)
		}
	}
	return nil
}

// SetSNMPVLANMembership applies a membership change to one existing VLAN,
// verifies it and rolls back on mismatch.
func SetSNMPVLANMembership(vid int, untagged, tagged []string) (SNMPVLANProbe, error) {
	cfg := LoadSNMPSwitchConfig()
	if cfg.Host == "" {
		return ProbeSNMPVLANs(), fmt.Errorf("no managed switch configured")
	}
	if !snmpWritesConfirmed(cfg.Host) {
		return ProbeSNMPVLANs(), fmt.Errorf("writes are not confirmed for this switch yet")
	}
	if !snmpSetAvailable() {
		return ProbeSNMPVLANs(), fmt.Errorf("snmpset is not installed (snmp-utils)")
	}
	snap, reason := snmpReadSwitch(cfg)
	if reason != "" {
		return ProbeSNMPVLANs(), fmt.Errorf("%s", reason)
	}
	cur := snap.vlan(vid)
	if cur == nil {
		return ProbeSNMPVLANs(), fmt.Errorf("VLAN %d does not exist on the switch (the panel does not create VLANs over SNMP)", vid)
	}
	ops, err := planSNMPMembership(*cur, untagged, tagged, snap)
	if err == nil {
		err = guardRouterPort(cfg, snap, ops)
	}
	if err != nil {
		return ProbeSNMPVLANs(), err
	}

	applied := [][]snmpSetOp{}
	// undo puts the previous values back, last change first, and says how it
	// went.
	undo := func() string {
		failed := false
		for i := len(applied) - 1; i >= 0; i-- {
			failed = setValues(cfg, applied[i], true) != nil || failed
		}
		if failed {
			return "and it did not take the previous values back: check it by hand"
		}
		return "previous values restored"
	}
	// undone reads the switch after the undo, not before it.
	undone := func(err error) (SNMPVLANProbe, error) { return ProbeSNMPVLANs(), err }
	for len(ops) > 0 {
		n := 1
		for n < len(ops) && ops[n].VID != 0 && ops[n].VID == ops[0].VID {
			n++
		}
		if err := setValues(cfg, ops[:n], false); err != nil {
			return undone(fmt.Errorf("the switch refused the change, %s: %w", undo(), err))
		}
		applied = append(applied, ops[:n])
		ops = ops[n:]
	}

	// Read back: every value is there, or put it all back.
	verify, reason := snmpReadSwitch(cfg)
	if reason != "" {
		return undone(fmt.Errorf("the switch did not answer the verification read, %s", undo()))
	}
	want := map[string]string{}
	for _, group := range applied {
		for _, op := range group {
			want[op.OID] = op.Value
		}
	}
	for oid, value := range want {
		if normHex(verify.Values[oid]) != normHex(value) {
			return undone(fmt.Errorf("the switch did not keep the change, %s", undo()))
		}
	}
	return ProbeSNMPVLANs(), nil
}

func sameNames(got, want []string) bool {
	g := append([]string{}, got...)
	w := append([]string{}, want...)
	sort.Strings(g)
	sort.Strings(w)
	if len(g) != len(w) {
		return false
	}
	for i := range g {
		if g[i] != w[i] {
			return false
		}
	}
	return true
}
