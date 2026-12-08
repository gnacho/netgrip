package modules

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// fakeSwitch is a Q-BRIDGE agent narrow enough to be honest: it answers the
// tables the code walks and applies the SETs it receives, so a read-back can
// succeed or fail on purpose.
type fakeSwitch struct {
	names    map[int]string
	egress   map[int]string
	untagged map[int]string
	pvids    map[int]int
	// ignoreSets makes the agent accept a SET and keep the old value, which
	// is the case the read-back exists for.
	ignoreSets bool
	writes     []string
}

const (
	oidNames    = "1.3.6.1.2.1.17.7.1.4.3.1.1"
	oidEgress   = "1.3.6.1.2.1.17.7.1.4.3.1.2"
	oidUntagged = "1.3.6.1.2.1.17.7.1.4.3.1.4"
	oidPvid     = "1.3.6.1.2.1.17.7.1.4.5.1.1"
)

func newFakeSwitch() *fakeSwitch {
	return &fakeSwitch{
		names:    map[int]string{1: "Default", 20: "Lab"},
		egress:   map[int]string{1: "FF 80", 20: "C0 00"},
		untagged: map[int]string{1: "FF 80", 20: "C0 00"},
		pvids:    map[int]int{1: 1, 2: 20, 3: 20},
	}
}

func (f *fakeSwitch) walk(args ...string) (string, error) {
	base := args[len(args)-1]
	var b strings.Builder
	emit := func(oid, kind, value string) {
		fmt.Fprintf(&b, "%s = %s: %s\n", oid, kind, value)
	}
	switch {
	case base == oidNames:
		for vid := range f.names {
			emit(oidNames+"."+strconv.Itoa(vid), "STRING", `"`+f.names[vid]+`"`)
		}
	case base == oidEgress:
		for vid, v := range f.egress {
			emit(oidEgress+"."+strconv.Itoa(vid), "Hex-STRING", v)
		}
	case base == oidUntagged:
		for vid, v := range f.untagged {
			emit(oidUntagged+"."+strconv.Itoa(vid), "Hex-STRING", v)
		}
	case base == oidPvid:
		for bp, vid := range f.pvids {
			emit(oidPvid+"."+strconv.Itoa(bp), "INTEGER", strconv.Itoa(vid))
		}
	case base == "1.3.6.1.2.1.17.1.4.1.2":
		for bp := 1; bp <= 9; bp++ {
			emit("1.3.6.1.2.1.17.1.4.1.2."+strconv.Itoa(bp), "INTEGER", strconv.Itoa(bp+2))
		}
	case base == "1.3.6.1.2.1.2.2.1.2":
		for i := 3; i <= 11; i++ {
			emit("1.3.6.1.2.1.2.2.1.2."+strconv.Itoa(i), "STRING", `"lan`+strconv.Itoa(i-2)+`"`)
		}
	case strings.HasPrefix(base, oidEgress+"."):
		vid, _ := strconv.Atoi(strings.TrimPrefix(base, oidEgress+"."))
		emit(base, "Hex-STRING", f.egress[vid])
	default:
		return "", fmt.Errorf("fake: no such table %s", base)
	}
	return b.String(), nil
}

func (f *fakeSwitch) set(args ...string) (string, error) {
	oid, value := args[len(args)-3], args[len(args)-1]
	f.writes = append(f.writes, oid+"="+value)
	if f.ignoreSets {
		return "", nil
	}
	switch {
	case strings.HasPrefix(oid, oidEgress+"."):
		vid, _ := strconv.Atoi(strings.TrimPrefix(oid, oidEgress+"."))
		f.egress[vid] = value
	case strings.HasPrefix(oid, oidUntagged+"."):
		vid, _ := strconv.Atoi(strings.TrimPrefix(oid, oidUntagged+"."))
		f.untagged[vid] = value
	case strings.HasPrefix(oid, oidPvid+"."):
		bp, _ := strconv.Atoi(strings.TrimPrefix(oid, oidPvid+"."))
		f.pvids[bp], _ = strconv.Atoi(value)
	default:
		return "", fmt.Errorf("fake: cannot set %s", oid)
	}
	return "ok", nil
}

// useFakeSwitch wires the fake into the seams and points the config at a host.
func useFakeSwitch(t *testing.T, f *fakeSwitch) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "snmp-switch.json")
	if err := os.WriteFile(path, []byte(`{"host":"192.0.2.10","community":"public"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(SetSNMPSwitchPathForTest(path))

	oldWalk := snmpWalk
	snmpWalk = f.walk
	t.Cleanup(func() { snmpWalk = oldWalk })
	SetSNMPSetForTest(t, f.set)

	oldLook := snmpLookPath
	snmpLookPath = func(string) (string, error) { return "/usr/bin/snmpset", nil }
	t.Cleanup(func() { snmpLookPath = oldLook })
}

func TestHexPortListRoundTrip(t *testing.T) {
	bits := map[int]bool{1: true, 3: true, 9: true}
	got := hexPortList(bits, 2)
	if got != "A0 80" {
		t.Fatalf("hex = %q", got)
	}
	decoded := portList(got, map[int]string{1: "lan1", 3: "lan3", 9: "lan9"})
	if !sameNames(decoded, []string{"lan1", "lan3", "lan9"}) {
		t.Fatalf("decoded = %v", decoded)
	}
	// A port beyond the device width is dropped instead of corrupting the
	// octets.
	if got := hexPortList(map[int]bool{99: true}, 1); got != "00" {
		t.Fatalf("out of range = %q", got)
	}
}

func TestPlanMembershipAddTaggedDoesNotTouchPVID(t *testing.T) {
	f := newFakeSwitch()
	useFakeSwitch(t, f)
	snap, _ := snmpReadSwitch(LoadSNMPSwitchConfig())
	cur := snap.vlan(20)
	ops, err := planSNMPMembership(*cur, []string{"lan1", "lan2"}, []string{"lan3"}, snap.vlan(1), snap)
	if err != nil {
		t.Fatal(err)
	}
	for _, op := range ops {
		if strings.HasPrefix(op.OID, oidPvid) {
			t.Fatalf("tagged membership changed a PVID: %+v", ops)
		}
	}
	if len(ops) != 1 || ops[0].OID != oidEgress+".20" {
		t.Fatalf("ops = %+v", ops)
	}
}

func TestPlanMembershipNewUntaggedSetsPVID(t *testing.T) {
	f := newFakeSwitch()
	useFakeSwitch(t, f)
	snap, _ := snmpReadSwitch(LoadSNMPSwitchConfig())
	cur := snap.vlan(20)
	// lan1 and lan2 are untagged today (C0 00); moving lan3 to untagged must
	// set its PVID to 20.
	ops, err := planSNMPMembership(*cur, []string{"lan1", "lan2", "lan3"}, nil, snap.vlan(1), snap)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, op := range ops {
		if op.OID == oidPvid+".3" && op.Value == "20" {
			found = true
			if !op.HasPrev || op.Prev != "20" {
				t.Fatalf("the previous PVID must be kept for rollback: %+v", op)
			}
		}
	}
	if !found {
		t.Fatalf("no PVID set for lan3: %+v", ops)
	}
}

func TestPlanMembershipRemovalBackToVLAN1(t *testing.T) {
	f := newFakeSwitch()
	useFakeSwitch(t, f)
	snap, _ := snmpReadSwitch(LoadSNMPSwitchConfig())
	cur := snap.vlan(20)
	ops, err := planSNMPMembership(*cur, nil, nil, snap.vlan(1), snap)
	if err != nil {
		t.Fatal(err)
	}
	pvidBack := false
	for _, op := range ops {
		if strings.HasPrefix(op.OID, oidPvid) {
			if op.Value != "1" {
				t.Fatalf("a removed port must go back to PVID 1, got %+v", op)
			}
			pvidBack = true
		}
	}
	if !pvidBack {
		t.Fatalf("no PVID reset: %+v", ops)
	}

	// Without VLAN 1 there is nowhere safe to send them.
	if _, err := planSNMPMembership(*cur, nil, nil, nil, snap); err == nil {
		t.Fatal("removing untagged ports without VLAN 1 must fail")
	}
	// And the default VLAN cannot lose its ports this way.
	v1 := snap.vlan(1)
	if _, err := planSNMPMembership(*v1, nil, nil, v1, snap); err == nil {
		t.Fatal("emptying VLAN 1 must fail")
	}
}

func TestPlanMembershipValidation(t *testing.T) {
	f := newFakeSwitch()
	useFakeSwitch(t, f)
	snap, _ := snmpReadSwitch(LoadSNMPSwitchConfig())
	cur := snap.vlan(20)
	bad := []struct {
		untagged, tagged []string
	}{
		{[]string{"lanX"}, nil},
		{[]string{"lan1", "lan1"}, nil},
		{[]string{"lan1"}, []string{"lan1"}},
	}
	for _, c := range bad {
		if _, err := planSNMPMembership(*cur, c.untagged, c.tagged, snap.vlan(1), snap); err == nil {
			t.Errorf("accepted: %+v", c)
		}
	}
	// No change at all is not a silent success.
	if _, err := planSNMPMembership(*cur, cur.Untagged, nil, snap.vlan(1), snap); err == nil {
		t.Fatal("an empty change must be refused")
	}
}

func TestConfirmWrites(t *testing.T) {
	f := newFakeSwitch()
	useFakeSwitch(t, f)
	probe, err := ConfirmSNMPWrites()
	if err != nil {
		t.Fatalf("confirm: %v", err)
	}
	if !probe.Writable || !probe.WritesConfirmed {
		t.Fatalf("probe = %+v", probe)
	}
	if len(f.writes) != 1 || !strings.HasPrefix(f.writes[0], oidEgress+".1=") {
		t.Fatalf("the confirmation must be a no-op SET on the first VLAN: %v", f.writes)
	}
}

func TestConfirmWritesRejected(t *testing.T) {
	f := newFakeSwitch()
	useFakeSwitch(t, f)
	snmpSet = func(args ...string) (string, error) { return "", fmt.Errorf("noAccess") }
	if _, err := ConfirmSNMPWrites(); err == nil {
		t.Fatal("a read-only switch must not confirm writes")
	}
	if snmpWritesConfirmed("192.0.2.10") {
		t.Fatal("a failed confirmation must not enable writes")
	}
}

func TestSetMembershipSucceeds(t *testing.T) {
	f := newFakeSwitch()
	useFakeSwitch(t, f)
	if _, err := ConfirmSNMPWrites(); err != nil {
		t.Fatal(err)
	}
	probe, err := SetSNMPVLANMembership(20, []string{"lan1", "lan2", "lan3"}, nil)
	if err != nil {
		t.Fatalf("set: %v", err)
	}
	if !probe.Writable {
		t.Fatalf("probe = %+v", probe)
	}
	var v20 *SNMPVLAN
	for i := range probe.VLANs {
		if probe.VLANs[i].VID == 20 {
			v20 = &probe.VLANs[i]
		}
	}
	if v20 == nil || !sameNames(v20.Untagged, []string{"lan1", "lan2", "lan3"}) {
		t.Fatalf("vlan 20 = %+v", v20)
	}
}

func TestSetMembershipRollsBackOnMismatch(t *testing.T) {
	f := newFakeSwitch()
	useFakeSwitch(t, f)
	if _, err := ConfirmSNMPWrites(); err != nil {
		t.Fatal(err)
	}
	before := f.untagged[20]
	// The agent accepts SETs and keeps the old value: the read-back must
	// restore what was there and report the failure.
	f.ignoreSets = true
	if _, err := SetSNMPVLANMembership(20, []string{"lan1", "lan2", "lan3"}, nil); err == nil {
		t.Fatal("a switch that ignores the write must fail the change")
	}
	if f.untagged[20] != before {
		t.Fatalf("state changed despite the mismatch: %q", f.untagged[20])
	}
	// The rollback is not just "the state was never touched": the code must
	// have written the previous value back.
	rolledBack := false
	for _, w := range f.writes {
		if w == oidUntagged+".20="+before {
			rolledBack = true
		}
	}
	if !rolledBack {
		t.Fatalf("no rollback write of %q: %v", before, f.writes)
	}
}

func TestSetMembershipRequiresConfirmation(t *testing.T) {
	f := newFakeSwitch()
	useFakeSwitch(t, f)
	if _, err := SetSNMPVLANMembership(20, []string{"lan1"}, nil); err == nil {
		t.Fatal("writing without a confirmed write must fail")
	}
}

func TestSetMembershipUnknownVLAN(t *testing.T) {
	f := newFakeSwitch()
	useFakeSwitch(t, f)
	if _, err := ConfirmSNMPWrites(); err != nil {
		t.Fatal(err)
	}
	if _, err := SetSNMPVLANMembership(99, nil, []string{"lan1"}); err == nil {
		t.Fatal("creating a VLAN over SNMP is not offered and must fail")
	}
}

func TestPlanEndpointShape(t *testing.T) {
	f := newFakeSwitch()
	useFakeSwitch(t, f)
	plan, err := PlanSNMPMembership(20, []string{"lan1", "lan2", "lan3"}, nil)
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	// The plan writes nothing.
	if len(f.writes) != 0 {
		t.Fatalf("planning wrote to the switch: %v", f.writes)
	}
	if len(plan) != 3 {
		t.Fatalf("plan = %+v, want egress + untagged + one PVID", plan)
	}
	if plan[0].OID != oidEgress+".20" || plan[0].Prev == "" || plan[0].Value == plan[0].Prev {
		t.Fatalf("egress op = %+v", plan[0])
	}
	if plan[2].OID != oidPvid+".3" || plan[2].Value != "20" {
		t.Fatalf("pvid op = %+v", plan[2])
	}
	if _, err := PlanSNMPMembership(99, nil, []string{"lan1"}); err == nil {
		t.Fatal("planning on an unknown VLAN must fail")
	}
}
