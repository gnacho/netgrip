package modules

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

const snmpIfNames = `SNMPv2-SMI::mib-2.2.2.1.2.3 = STRING: "lan1"
SNMPv2-SMI::mib-2.2.2.1.2.4 = STRING: "lan2"
SNMPv2-SMI::mib-2.2.2.1.2.5 = STRING: "lan3"
SNMPv2-SMI::mib-2.2.2.1.2.6 = STRING: "lan4"
SNMPv2-SMI::mib-2.2.2.1.2.7 = STRING: "lan5"
SNMPv2-SMI::mib-2.2.2.1.2.8 = STRING: "lan6"
SNMPv2-SMI::mib-2.2.2.1.2.9 = STRING: "lan7"
SNMPv2-SMI::mib-2.2.2.1.2.10 = STRING: "lan8"
SNMPv2-SMI::mib-2.2.2.1.2.11 = STRING: "lan9"`

const snmpBridgeToIf = `SNMPv2-SMI::mib-2.17.1.4.1.2.1 = INTEGER: 3
SNMPv2-SMI::mib-2.17.1.4.1.2.2 = INTEGER: 4
SNMPv2-SMI::mib-2.17.1.4.1.2.3 = INTEGER: 5
SNMPv2-SMI::mib-2.17.1.4.1.2.4 = INTEGER: 6
SNMPv2-SMI::mib-2.17.1.4.1.2.5 = INTEGER: 7
SNMPv2-SMI::mib-2.17.1.4.1.2.6 = INTEGER: 8
SNMPv2-SMI::mib-2.17.1.4.1.2.7 = INTEGER: 9
SNMPv2-SMI::mib-2.17.1.4.1.2.8 = INTEGER: 10
SNMPv2-SMI::mib-2.17.1.4.1.2.9 = INTEGER: 11`

const snmpNames = `SNMPv2-SMI::mib-2.17.7.1.4.3.1.1.10 = STRING: "Oficina"
SNMPv2-SMI::mib-2.17.7.1.4.3.1.1.20 = STRING: "Invitados"`

const snmpEgress = `SNMPv2-SMI::mib-2.17.7.1.4.3.1.2.10 = Hex-STRING: FF 80
SNMPv2-SMI::mib-2.17.7.1.4.3.1.2.20 = Hex-STRING: 00 80`

const snmpUntagged = `SNMPv2-SMI::mib-2.17.7.1.4.3.1.4.10 = Hex-STRING: F0 00
SNMPv2-SMI::mib-2.17.7.1.4.3.1.4.20 = Hex-STRING: 00 00`

// A PortList is decoded with bit 0 as the most significant bit of the first
// octet, and the bit position is a bridge port, not an ifIndex.
func TestParseSNMPVLANsDecodesMembership(t *testing.T) {
	vlans := parseSNMPVLANs(snmpNames, snmpEgress, snmpUntagged, snmpBridgeToIf, snmpIfNames)
	if len(vlans) != 2 {
		t.Fatalf("vlans = %+v", vlans)
	}
	oficina := vlans[0]
	if oficina.VID != 10 || oficina.Name != "Oficina" {
		t.Fatalf("first = %+v", oficina)
	}
	if strings.Join(oficina.Untagged, ",") != "lan1,lan2,lan3,lan4" {
		t.Fatalf("untagged = %v", oficina.Untagged)
	}
	if strings.Join(oficina.Tagged, ",") != "lan5,lan6,lan7,lan8,lan9" {
		t.Fatalf("tagged = %v", oficina.Tagged)
	}
	invitados := vlans[1]
	if strings.Join(invitados.Tagged, ",") != "lan9" || len(invitados.Untagged) != 0 {
		t.Fatalf("invitados = %+v", invitados)
	}
}

// Without a configured switch there is nothing to probe, and the panel has to
// say that instead of showing an empty list.
func TestProbeSNMPVLANsWithoutConfigExplainsItself(t *testing.T) {
	t.Cleanup(SetSNMPSwitchPathForTest(filepath.Join(t.TempDir(), "snmp.json")))
	probe := ProbeSNMPVLANs()
	if probe.Configured || probe.Reachable {
		t.Fatalf("probe = %+v", probe)
	}
	if !strings.Contains(probe.Reason, "no managed switch") {
		t.Fatalf("reason = %q", probe.Reason)
	}
}

func TestProbeSNMPVLANsReadsTheSwitchAndStaysReadOnly(t *testing.T) {
	dir := t.TempDir()
	t.Cleanup(SetSNMPSwitchPathForTest(filepath.Join(dir, "snmp.json")))
	if err := SaveSNMPSwitchConfig(SNMPSwitchConfig{Host: "192.0.2.9", Community: "public"}); err != nil {
		t.Fatal(err)
	}

	oldWalk := snmpWalk
	t.Cleanup(func() { snmpWalk = oldWalk })
	snmpWalk = func(args ...string) (string, error) {
		oid := args[len(args)-1]
		switch {
		case strings.HasSuffix(oid, "17.7.1.4.3.1.1"):
			return snmpNames, nil
		case strings.HasSuffix(oid, "17.7.1.4.3.1.2"):
			return snmpEgress, nil
		case strings.HasSuffix(oid, "17.7.1.4.3.1.4"):
			return snmpUntagged, nil
		case strings.HasSuffix(oid, "17.1.4.1.2"):
			return snmpBridgeToIf, nil
		case strings.HasSuffix(oid, "2.2.1.2"):
			return snmpIfNames, nil
		}
		return "", errors.New("unexpected oid " + oid)
	}

	probe := ProbeSNMPVLANs()
	if !probe.Configured || !probe.Reachable || len(probe.VLANs) != 2 {
		t.Fatalf("probe = %+v", probe)
	}
	if probe.Writable {
		t.Fatal("SNMP writes are not implemented; the probe must say read only")
	}
	if !strings.Contains(probe.Reason, "read only") {
		t.Fatalf("reason = %q", probe.Reason)
	}
}

func TestProbeSNMPVLANsSaysWhenTheSwitchHasNoQBRIDGE(t *testing.T) {
	dir := t.TempDir()
	t.Cleanup(SetSNMPSwitchPathForTest(filepath.Join(dir, "snmp.json")))
	if err := SaveSNMPSwitchConfig(SNMPSwitchConfig{Host: "192.0.2.10", Community: "public"}); err != nil {
		t.Fatal(err)
	}
	oldWalk := snmpWalk
	t.Cleanup(func() { snmpWalk = oldWalk })
	snmpWalk = func(args ...string) (string, error) { return "", errors.New("timeout") }

	probe := ProbeSNMPVLANs()
	if probe.Reachable || !strings.Contains(probe.Reason, "does not answer") {
		t.Fatalf("probe = %+v", probe)
	}
	// snmpwalk exits 0 on a table the switch does not have.
	snmpWalk = func(args ...string) (string, error) {
		return "SNMPv2-SMI::mib-2.17.7.1.4.3.1.1 = No Such Object available on this agent at this OID\n", nil
	}
	if probe := ProbeSNMPVLANs(); probe.Reachable || !strings.Contains(probe.Reason, "Q-BRIDGE") {
		t.Fatalf("probe = %+v", probe)
	}
}

// Taken from snmpwalk against a switch with 40-byte lists.
func TestJoinSNMPLines(t *testing.T) {
	got := joinSNMPLines("a.1 = Hex-STRING: FF C0 \n00 01 \na.2 = Hex-STRING: 40 40 \n")
	_, raw, _ := snmpValue(strings.Split(got, "\n")[0])
	if len(hexBytes(raw)) != 4 {
		t.Fatalf("got %q", got)
	}
}

func TestEmptyCommunityKeepsTheStoredOne(t *testing.T) {
	t.Cleanup(SetSNMPSwitchPathForTest(filepath.Join(t.TempDir(), "snmp.json")))
	if err := SaveSNMPSwitchConfig(SNMPSwitchConfig{Host: "192.0.2.9", Community: "secret"}); err != nil {
		t.Fatal(err)
	}
	if err := SaveSNMPSwitchConfig(SNMPSwitchConfig{Host: "192.0.2.9"}); err != nil || LoadSNMPSwitchConfig().Community != "secret" {
		t.Fatalf("err = %v, config = %+v", err, LoadSNMPSwitchConfig())
	}
	if err := SaveSNMPSwitchConfig(SNMPSwitchConfig{Host: "192.0.2.10"}); err == nil {
		t.Fatal("the community of one switch must not be sent to another")
	}
}
