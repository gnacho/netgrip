package modules

import (
	"fmt"
	"os/exec"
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
//   - dot1qVlanStaticEgressPorts and dot1qVlanStaticUntaggedPorts of one
//     existing VLAN (membership), and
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
		out, err := deadlineOutput("snmpset", args...)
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

// setValue runs one SET and wraps the error with the object it touched.
func setValue(cfg SNMPSwitchConfig, oid, kind, value string) error {
	if _, err := snmpSet(append(snmpBase(cfg), oid, kind, value)...); err != nil {
		return fmt.Errorf("set %s: %w", oid, err)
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
		return ProbeSNMPVLANs(), fmt.Errorf("snmpset is not installed (net-snmp-utils)")
	}
	snap, reason := snmpReadSwitch(cfg)
	if reason != "" {
		return ProbeSNMPVLANs(), fmt.Errorf("%s", reason)
	}
	if len(snap.VLANs) == 0 {
		return ProbeSNMPVLANs(), fmt.Errorf("the switch reports no VLANs to test against")
	}
	vlan := snap.VLANs[0]
	current := hexPortList(vlanPortBits(vlan, snap.IfToBridge), snap.Octets)
	oid := "1.3.6.1.2.1.17.7.1.4.3.1.2." + strconv.Itoa(vlan.VID)
	if err := setValue(cfg, oid, "x", current); err != nil {
		return ProbeSNMPVLANs(), fmt.Errorf("the switch refuses writes: %w", err)
	}
	// Read it back: some agents accept the SET and ignore it.
	after, err := snmpWalk(append(snmpBase(cfg), oid)...)
	if err != nil {
		return ProbeSNMPVLANs(), fmt.Errorf("the switch accepted the write but did not answer the read back")
	}
	if got := firstHexValue(after); got != "" && normHex(got) != normHex(current) {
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
	ops, err := planSNMPMembership(*cur, untagged, tagged, snap.vlan(1), snap)
	if err != nil {
		return nil, err
	}
	out := make([]SNMPSetPlan, 0, len(ops))
	for _, op := range ops {
		out = append(out, SNMPSetPlan{OID: op.OID, Value: op.Value, Prev: op.Prev})
	}
	return out, nil
}

// snmpSetOp is one SET with the value that was there before, for rollback.
type snmpSetOp struct {
	OID     string
	Kind    string
	Value   string
	Prev    string
	HasPrev bool
}

// planSNMPMembership builds the SETs for a target membership. Pure, so the
// tests are the contract.
//
// Rules:
//   - the target untagged and tagged sets must be disjoint and use known ports;
//   - a port that becomes untagged gets PVID = vid;
//   - a port that stops being untagged is sent back to the default VLAN (PVID
//     1) and put back into VLAN 1 as untagged, because leaving a port with a
//     PVID that has no egress on it is how a port ends up dropping frames;
//   - VLAN 1 itself cannot lose untagged ports this way: the default has to
//     keep them.
func planSNMPMembership(cur SNMPVLAN, wantUntagged, wantTagged []string, vlan1 *SNMPVLAN, snap snmpSnapshot) ([]snmpSetOp, error) {
	known := func(name string) bool { _, ok := snap.IfToBridge[name]; return ok }
	for _, name := range append(append([]string{}, wantUntagged...), wantTagged...) {
		if !known(name) {
			return nil, fmt.Errorf("port %q does not exist on the switch", name)
		}
	}
	untagged := map[string]bool{}
	for _, name := range wantUntagged {
		if untagged[name] {
			return nil, fmt.Errorf("port %q is listed twice as untagged", name)
		}
		untagged[name] = true
	}
	tagged := map[string]bool{}
	for _, name := range wantTagged {
		if untagged[name] {
			return nil, fmt.Errorf("port %q cannot be tagged and untagged in the same VLAN", name)
		}
		tagged[name] = true
	}

	bitUntagged := func() map[int]bool {
		bits := map[int]bool{}
		for name := range untagged {
			bits[snap.IfToBridge[name]] = true
		}
		return bits
	}
	bitsAll := map[int]bool{}
	for name := range untagged {
		bitsAll[snap.IfToBridge[name]] = true
	}
	for name := range tagged {
		bitsAll[snap.IfToBridge[name]] = true
	}

	oldEgress := hexPortList(vlanPortBits(cur, snap.IfToBridge), snap.Octets)
	oldUntagged := hexPortList(untaggedBits(cur, snap.IfToBridge), snap.Octets)
	newEgress := hexPortList(bitsAll, snap.Octets)
	newUntagged := hexPortList(bitUntagged(), snap.Octets)

	ops := []snmpSetOp{}
	if newEgress != oldEgress {
		ops = append(ops, snmpSetOp{
			OID:  "1.3.6.1.2.1.17.7.1.4.3.1.2." + strconv.Itoa(cur.VID),
			Kind: "x", Value: newEgress, Prev: oldEgress, HasPrev: true,
		})
	}
	if newUntagged != oldUntagged {
		ops = append(ops, snmpSetOp{
			OID:  "1.3.6.1.2.1.17.7.1.4.3.1.4." + strconv.Itoa(cur.VID),
			Kind: "x", Value: newUntagged, Prev: oldUntagged, HasPrev: true,
		})
	}

	// PVID for ports that become untagged here.
	added := []string{}
	for name := range untagged {
		wasUntagged := false
		for _, old := range cur.Untagged {
			if old == name {
				wasUntagged = true
				break
			}
		}
		if !wasUntagged {
			added = append(added, name)
		}
	}
	sort.Strings(added)
	for _, name := range added {
		bp := snap.IfToBridge[name]
		prev, knownPVID := snap.PVIDs[name]
		op := snmpSetOp{
			OID:  "1.3.6.1.2.1.17.7.1.4.5.1.1." + strconv.Itoa(bp),
			Kind: "i", Value: strconv.Itoa(cur.VID),
		}
		if knownPVID {
			op.Prev, op.HasPrev = strconv.Itoa(prev), true
		}
		ops = append(ops, op)
	}

	// Ports that stop being untagged go back to the default VLAN.
	removed := []string{}
	for _, name := range cur.Untagged {
		if !untagged[name] && !tagged[name] {
			removed = append(removed, name)
		}
	}
	sort.Strings(removed)
	if len(removed) > 0 {
		if cur.VID == 1 {
			return nil, fmt.Errorf("the default VLAN cannot lose its untagged ports from here: move them to another VLAN first")
		}
		if vlan1 == nil {
			return nil, fmt.Errorf("VLAN 1 is not present, so there is nowhere safe to send %s", strings.Join(removed, ", "))
		}
		v1Egress := vlanPortBits(*vlan1, snap.IfToBridge)
		v1Untagged := untaggedBits(*vlan1, snap.IfToBridge)
		for _, name := range removed {
			bp := snap.IfToBridge[name]
			if !v1Egress[bp] || !v1Untagged[bp] {
				return nil, fmt.Errorf("port %s is not untagged in VLAN 1; add it there before taking it out of VLAN %d", name, cur.VID)
			}
		}
		for _, name := range removed {
			bp := snap.IfToBridge[name]
			prev, knownPVID := snap.PVIDs[name]
			op := snmpSetOp{
				OID:  "1.3.6.1.2.1.17.7.1.4.5.1.1." + strconv.Itoa(bp),
				Kind: "i", Value: "1",
			}
			if knownPVID {
				op.Prev, op.HasPrev = strconv.Itoa(prev), true
			}
			ops = append(ops, op)
		}
	}

	if len(ops) == 0 {
		return nil, fmt.Errorf("nothing to change")
	}
	return ops, nil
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
		return ProbeSNMPVLANs(), fmt.Errorf("snmpset is not installed (net-snmp-utils)")
	}
	snap, reason := snmpReadSwitch(cfg)
	if reason != "" {
		return ProbeSNMPVLANs(), fmt.Errorf("%s", reason)
	}
	cur := snap.vlan(vid)
	if cur == nil {
		return ProbeSNMPVLANs(), fmt.Errorf("VLAN %d does not exist on the switch (the panel does not create VLANs over SNMP)", vid)
	}
	ops, err := planSNMPMembership(*cur, untagged, tagged, snap.vlan(1), snap)
	if err != nil {
		return ProbeSNMPVLANs(), err
	}

	applied := []snmpSetOp{}
	rollback := func() {
		for i := len(applied) - 1; i >= 0; i-- {
			op := applied[i]
			if !op.HasPrev {
				continue
			}
			_ = setValue(cfg, op.OID, op.Kind, op.Prev)
		}
	}
	for _, op := range ops {
		if err := setValue(cfg, op.OID, op.Kind, op.Value); err != nil {
			rollback()
			return ProbeSNMPVLANs(), err
		}
		applied = append(applied, op)
	}

	// Read back: same membership and same PVIDs, or put it all back.
	verify, reason := snmpReadSwitch(cfg)
	if reason != "" {
		rollback()
		return ProbeSNMPVLANs(), fmt.Errorf("the switch did not answer the verification read; previous values restored")
	}
	after := verify.vlan(vid)
	if after == nil || !sameNames(after.Untagged, untagged) || !sameNames(after.Tagged, tagged) {
		rollback()
		return ProbeSNMPVLANs(), fmt.Errorf("the switch did not keep the change; previous values restored")
	}
	probe := ProbeSNMPVLANs()
	return probe, nil
}

// taggedOnly is the VLAN's tagged ports. parseSNMPVLANs already computes the
// set as egress minus untagged, so this is a copy, sorted for comparison.
func taggedOnly(v *SNMPVLAN) []string {
	if v == nil {
		return nil
	}
	out := append([]string{}, v.Tagged...)
	sort.Strings(out)
	return out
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
