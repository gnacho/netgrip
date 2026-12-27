package modules

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Sections of a firewall export. Lines repeat across them the way they do on
// a router: both targets, the protocol and the source zone are all shared.
const (
	driftDefaults = "package firewall\n\nconfig defaults\n\toption input 'REJECT'\n\toption output 'ACCEPT'\n\toption forward 'REJECT'\n"
	driftZoneLan  = "config zone\n\toption name 'lan'\n\toption input 'ACCEPT'\n\toption output 'ACCEPT'\n\toption forward 'ACCEPT'\n"
	driftZoneWan  = "config zone\n\toption name 'wan'\n\toption input 'REJECT'\n\toption output 'ACCEPT'\n\toption forward 'REJECT'\n"
	driftPing     = "config rule\n\toption name 'Allow-Ping'\n\toption src 'wan'\n\toption proto 'icmp'\n\toption target 'ACCEPT'\n"
	driftSSH      = "config rule\n\toption name 'ssh-wan'\n\toption src 'wan'\n\toption proto 'tcp'\n\toption dest_port '22'\n\toption target 'DROP'\n"
	driftTelnet   = "config rule\n\toption name 'telnet-wan'\n\toption src 'wan'\n\toption proto 'tcp'\n\toption dest_port '23'\n\toption target 'DROP'\n"
)

// driftExport joins sections with the blank line `uci export` puts between
// them.
func driftExport(sections ...string) string {
	return strings.Join(sections, "\n")
}

var driftFirewall = driftExport(driftDefaults, driftZoneLan, driftZoneWan, driftPing, driftSSH, driftTelnet)

func driftReplace(t *testing.T, s, old, new string) string {
	t.Helper()
	if !strings.Contains(s, old) {
		t.Fatalf("fixture does not contain %q", old)
	}
	return strings.Replace(s, old, new, 1)
}

func added(texts ...string) []DriftLine {
	out := make([]DriftLine, 0, len(texts))
	for _, text := range texts {
		out = append(out, DriftLine{Kind: "added", Text: text})
	}
	return out
}

func removed(texts ...string) []DriftLine {
	out := make([]DriftLine, 0, len(texts))
	for _, text := range texts {
		out = append(out, DriftLine{Kind: "removed", Text: text})
	}
	return out
}

type driftCase struct {
	name          string
	before, after string
	differs       bool
	want          []DriftLine
}

func driftCases(t *testing.T) []driftCase {
	t.Helper()
	telnetLines := []string{
		"\toption dest_port '23'", "\toption name 'telnet-wan'", "\toption proto 'tcp'",
		"\toption src 'wan'", "\toption target 'DROP'", "config rule",
	}
	sshOpen := driftReplace(t, driftFirewall, "\toption dest_port '22'\n\toption target 'DROP'", "\toption dest_port '22'\n\toption target 'ACCEPT'")
	return []driftCase{
		{
			name:    "a rule opens while other rules use both targets",
			before:  driftFirewall,
			after:   sshOpen,
			differs: true,
			want:    append(added("\toption target 'ACCEPT'"), removed("\toption target 'DROP'")...),
		},
		{
			name:    "the wan zone accepts input while lan accepts and the defaults reject",
			before:  driftFirewall,
			after:   driftReplace(t, driftFirewall, "\toption name 'wan'\n\toption input 'REJECT'", "\toption name 'wan'\n\toption input 'ACCEPT'"),
			differs: true,
			want:    append(added("\toption input 'ACCEPT'"), removed("\toption input 'REJECT'")...),
		},
		{
			name:    "a section is added that duplicates another",
			before:  driftFirewall,
			after:   driftExport(driftFirewall, driftTelnet),
			differs: true,
			want:    added(telnetLines...),
		},
		{
			name:    "a section is deleted while its twin stays",
			before:  driftExport(driftFirewall, driftTelnet),
			after:   driftFirewall,
			differs: true,
			want:    removed(telnetLines...),
		},
		{
			name:    "a line gained twice is listed twice",
			before:  driftFirewall,
			after:   driftExport(driftFirewall, "config rule\n\toption target 'DROP'\n", "config rule\n\toption target 'DROP'\n"),
			differs: true,
			want:    added("\toption target 'DROP'", "\toption target 'DROP'", "config rule", "config rule"),
		},
		{
			name:    "a line that exists once changes",
			before:  driftFirewall,
			after:   driftReplace(t, driftFirewall, "\toption dest_port '22'", "\toption dest_port '2222'"),
			differs: true,
			want:    append(added("\toption dest_port '2222'"), removed("\toption dest_port '22'")...),
		},
		{
			name:    "added lines come first, each kind sorted by text",
			before:  driftFirewall,
			after:   driftReplace(t, sshOpen, "\toption dest_port '22'", "\toption dest_port '2222'"),
			differs: true,
			want: append(added("\toption dest_port '2222'", "\toption target 'ACCEPT'"),
				removed("\toption dest_port '22'", "\toption target 'DROP'")...),
		},
		{
			name:   "nothing changed",
			before: driftFirewall,
			after:  driftFirewall,
		},
		{
			name:   "only blank lines differ",
			before: driftFirewall,
			after:  strings.ReplaceAll(driftFirewall, "\n\n", "\n") + "\n\n",
		},
		{
			name:    "two rules swap places",
			before:  driftFirewall,
			after:   driftExport(driftDefaults, driftZoneLan, driftZoneWan, driftSSH, driftPing, driftTelnet),
			differs: true,
			want:    []DriftLine{},
		},
	}
}

// The bug in #1589: both sides went into a set, so a change was invisible
// whenever the old and the new line still existed somewhere else in the file.
func TestDiffLinesCountsRepeatedLines(t *testing.T) {
	for _, tc := range driftCases(t) {
		t.Run(tc.name, func(t *testing.T) {
			got, differs := diffLines(tc.before, tc.after)
			if differs != tc.differs {
				t.Fatalf("differs = %v, want %v (lines = %+v)", differs, tc.differs, got)
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("lines = %+v\nwant    %+v", got, tc.want)
			}
			if tc.differs && got == nil {
				t.Fatal("lines is nil for a config that differs: it would reach the card as null")
			}
		})
	}
}

// setDiffLines is the comparison diffLines used before #1589, kept as the
// reference for what the card already showed.
func setDiffLines(before, after string) []DriftLine {
	beforeSet, afterSet := map[string]bool{}, map[string]bool{}
	for _, l := range strings.Split(strings.TrimSpace(before), "\n") {
		if l != "" {
			beforeSet[l] = true
		}
	}
	for _, l := range strings.Split(strings.TrimSpace(after), "\n") {
		if l != "" {
			afterSet[l] = true
		}
	}
	var lines []DriftLine
	for l := range afterSet {
		if !beforeSet[l] {
			lines = append(lines, DriftLine{Kind: "added", Text: l})
		}
	}
	for l := range beforeSet {
		if !afterSet[l] {
			lines = append(lines, DriftLine{Kind: "removed", Text: l})
		}
	}
	slices.SortFunc(lines, func(a, b DriftLine) int {
		if a.Kind != b.Kind {
			return strings.Compare(a.Kind, b.Kind)
		}
		return strings.Compare(a.Text, b.Text)
	})
	return lines
}

// Counting must only add to what the set comparison reported: every line it
// showed is still shown, and an export where no line repeats gets the very
// same answer, in the same order.
func TestDiffLinesKeepsWhatTheSetComparisonShowed(t *testing.T) {
	for _, tc := range driftCases(t) {
		got, _ := diffLines(tc.before, tc.after)
		for _, line := range setDiffLines(tc.before, tc.after) {
			if !slices.Contains(got, line) {
				t.Errorf("%s: lost %+v, which the set comparison reported", tc.name, line)
			}
		}
	}

	const network = "package network\n\nconfig interface 'lan'\n\toption device 'br-lan'\n\toption proto 'static'\n\toption ipaddr '192.168.1.1'\n\nconfig interface 'wan'\n\toption device 'eth0'\n\toption proto 'dhcp'\n"
	unique := []struct{ name, before, after string }{
		{"unchanged", network, network},
		{"one value changed", network, strings.Replace(network, "192.168.1.1", "192.168.2.1", 1)},
		{"option added", network, network + "\toption peerdns '0'\n"},
		{"section removed", network, strings.Split(network, "\nconfig interface 'wan'")[0]},
		{"several lines changed", network, strings.NewReplacer("'br-lan'", "'br-home'", "'eth0'", "'eth1'", "'dhcp'", "'pppoe'").Replace(network)},
	}
	for _, tc := range unique {
		got, _ := diffLines(tc.before, tc.after)
		if want := setDiffLines(tc.before, tc.after); !slices.Equal(got, want) {
			t.Errorf("%s: lines = %+v, the set comparison gave %+v", tc.name, got, want)
		}
	}
}

// fakeUCIExport puts a uci on PATH that answers `uci export <config>` with
// the given text and fails for every other config, the way uci does for a
// package the router does not have.
func fakeUCIExport(t *testing.T, exports map[string]string) {
	t.Helper()
	dir := t.TempDir()
	for cfg, text := range exports {
		if err := os.WriteFile(filepath.Join(dir, cfg+".export"), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	script := "#!/bin/sh\n[ \"$1\" = export ] && [ -f " + dir + "/\"$2\".export ] && exec cat " + dir + "/\"$2\".export\nexit 1\n"
	if err := os.WriteFile(filepath.Join(dir, "uci"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// writeDriftBaseline creates the snapshot the probe compares against.
func writeDriftBaseline(t *testing.T, configs map[string]string) {
	t.Helper()
	dir := filepath.Join(useTempSnapshotDir(t), "20261221-130000")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for cfg, text := range configs {
		if err := os.WriteFile(filepath.Join(dir, cfg+".uci"), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// End to end, as the Overview card and the fleet drift (#1408) read it: ssh
// from the WAN goes from DROP to ACCEPT while other rules already use both.
func TestProbeDriftSeesARuleOpenedWhileOtherRulesUseBothTargets(t *testing.T) {
	const network = "package network\n\nconfig interface 'lan'\n\toption proto 'static'\n"
	writeDriftBaseline(t, map[string]string{"network": network, "firewall": driftFirewall})
	fakeUCIExport(t, map[string]string{
		"network":  network,
		"firewall": driftReplace(t, driftFirewall, "\toption dest_port '22'\n\toption target 'DROP'", "\toption dest_port '22'\n\toption target 'ACCEPT'"),
	})
	want := []DriftLine{{Kind: "added", Text: "\toption target 'ACCEPT'"}, {Kind: "removed", Text: "\toption target 'DROP'"}}

	probe := ProbeDrift()
	if !probe.HasBaseline || probe.Changes != 1 || len(probe.Configs) != 1 || probe.Configs[0].Config != "firewall" {
		t.Fatalf("probe = %+v, want one changed config: firewall", probe)
	}
	if !slices.Equal(probe.Configs[0].Lines, want) {
		t.Fatalf("lines = %+v, want %+v", probe.Configs[0].Lines, want)
	}

	node := localFleetDriftNode("gw", "Gateway")
	if node.Changes != 1 || len(node.Configs) != 1 || !slices.Equal(node.Configs[0].Lines, want) {
		t.Fatalf("fleet node = %+v, want the same firewall change", node)
	}
}

// Rule order decides what a firewall does. Two rules swapped is a config that
// differs with no line added or removed: it counts as a change and its lines
// stay an array, because both cards call .map on them.
func TestProbeDriftReportsReorderedRulesWithAnEmptyLineList(t *testing.T) {
	writeDriftBaseline(t, map[string]string{"firewall": driftFirewall})
	fakeUCIExport(t, map[string]string{
		"firewall": driftExport(driftDefaults, driftZoneLan, driftZoneWan, driftSSH, driftPing, driftTelnet),
	})

	probe := ProbeDrift()
	if probe.Changes != 1 || len(probe.Configs) != 1 || probe.Configs[0].Config != "firewall" {
		t.Fatalf("probe = %+v, want firewall reported as changed", probe)
	}
	raw, err := json.Marshal(probe)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"lines":[]`) {
		t.Fatalf("payload = %s, want \"lines\":[]", raw)
	}
}

// A config that matches its snapshot is not listed, whatever else changed.
func TestProbeDriftIsCleanWhenTheExportMatchesTheSnapshot(t *testing.T) {
	writeDriftBaseline(t, map[string]string{"firewall": driftFirewall})
	fakeUCIExport(t, map[string]string{"firewall": driftFirewall})

	probe := ProbeDrift()
	if !probe.HasBaseline || probe.Changes != 0 || probe.Configs == nil || len(probe.Configs) != 0 {
		t.Fatalf("probe = %+v, want a baseline and no changes", probe)
	}
}
