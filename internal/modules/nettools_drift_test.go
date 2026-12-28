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

// withSection stamps every line with the section header it belongs to.
func withSection(section string, lines []DriftLine) []DriftLine {
	for i := range lines {
		lines[i].Section = section
	}
	return lines
}

type driftCase struct {
	name          string
	before, after string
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
			name:   "a rule opens while other rules use both targets",
			before: driftFirewall,
			after:  sshOpen,
			want:   withSection("config rule", append(added("\toption target 'ACCEPT'"), removed("\toption target 'DROP'")...)),
		},
		{
			name:   "the wan zone accepts input while lan accepts and the defaults reject",
			before: driftFirewall,
			after:  driftReplace(t, driftFirewall, "\toption name 'wan'\n\toption input 'REJECT'", "\toption name 'wan'\n\toption input 'ACCEPT'"),
			want:   withSection("config zone", append(added("\toption input 'ACCEPT'"), removed("\toption input 'REJECT'")...)),
		},
		{
			name:   "a section is added that duplicates another",
			before: driftFirewall,
			after:  driftExport(driftFirewall, driftTelnet),
			want:   withSection("config rule", added(telnetLines...)),
		},
		{
			name:   "a section is deleted while its twin stays",
			before: driftExport(driftFirewall, driftTelnet),
			after:  driftFirewall,
			want:   withSection("config rule", removed(telnetLines...)),
		},
		{
			name:   "a line gained twice is listed twice",
			before: driftFirewall,
			after:  driftExport(driftFirewall, "config rule\n\toption target 'DROP'\n", "config rule\n\toption target 'DROP'\n"),
			want:   withSection("config rule", added("\toption target 'DROP'", "\toption target 'DROP'", "config rule", "config rule")),
		},
		{
			name:   "a line lost twice is listed twice",
			before: driftExport(driftFirewall, "config rule\n\toption target 'DROP'\n", "config rule\n\toption target 'DROP'\n"),
			after:  driftFirewall,
			want:   withSection("config rule", removed("\toption target 'DROP'", "\toption target 'DROP'", "config rule", "config rule")),
		},
		{
			name:   "a line that exists once changes",
			before: driftFirewall,
			after:  driftReplace(t, driftFirewall, "\toption dest_port '22'", "\toption dest_port '2222'"),
			want:   withSection("config rule", append(added("\toption dest_port '2222'"), removed("\toption dest_port '22'")...)),
		},
		{
			name:   "added lines come first, each kind sorted by text",
			before: driftFirewall,
			after:  driftReplace(t, sshOpen, "\toption dest_port '22'", "\toption dest_port '2222'"),
			want: withSection("config rule", append(added("\toption dest_port '2222'", "\toption target 'ACCEPT'"),
				removed("\toption dest_port '22'", "\toption target 'DROP'")...)),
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
	}
}

// The bug in #1589: both sides went into a set, so a change was invisible
// whenever the old and the new line still existed somewhere else in the file.
func TestDiffLinesCountsRepeatedLines(t *testing.T) {
	for _, tc := range driftCases(t) {
		t.Run(tc.name, func(t *testing.T) {
			if got := diffLines(tc.before, tc.after); !slices.Equal(got, tc.want) {
				t.Fatalf("lines = %+v\nwant    %+v", got, tc.want)
			}
		})
	}
}

// Each line says which section it belongs to, so a changed option can be
// placed in a config with many sections, and a value that spans lines does
// not move the section of what follows (#1682).
func TestDiffLinesSayWhichSectionEachLineBelongsTo(t *testing.T) {
	const network = "package network\n\nconfig interface 'lan'\n\toption proto 'static'\n\nconfig interface 'wan'\n\toption proto 'dhcp'\n"
	got := diffLines(network, strings.Replace(network, "static", "none", 1))
	want := withSection("config interface 'lan'", append(
		added("\toption proto 'none'"), removed("\toption proto 'static'")...))
	if !slices.Equal(got, want) {
		t.Fatalf("lines = %+v\nwant    %+v", got, want)
	}

	const multiline = "config rule\n\toption name 'one\nconfig rule\ntwo'\n\toption target 'DROP'\n"
	got = diffLines(driftExport(driftDefaults, multiline), driftExport(driftDefaults, strings.Replace(multiline, "'DROP'", "'ACCEPT'", 1)))
	if len(got) != 2 {
		t.Fatalf("lines = %+v, want two", got)
	}
	for _, l := range got {
		if l.Section != "config rule" {
			t.Errorf("line %q attributed to %q, want config rule", l.Text, l.Section)
		}
	}
}

// diffLines only counts how many times each line appears, so the same lines in
// another order give no lines. The order of the firewall is reported apart,
// see TestProbeDriftReportsTheOrderOfTheFirewall.
func TestDiffLinesDoesNotReportTheSameLinesInAnotherOrder(t *testing.T) {
	swapped := driftExport(driftDefaults, driftZoneLan, driftZoneWan, driftSSH, driftPing, driftTelnet)
	if got := diffLines(driftFirewall, swapped); len(got) != 0 {
		t.Fatalf("lines = %+v, want none for two rules that swapped places", got)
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

// unorderedLines is the diff as kind+text pairs, ignoring the section and
// the section order, which the set comparison does not know about.
func unorderedLines(lines []DriftLine) []string {
	out := make([]string, 0, len(lines))
	for _, l := range lines {
		out = append(out, l.Kind+" "+l.Text)
	}
	slices.Sort(out)
	return out
}

// Counting must only add to what the set comparison reported: every line it
// showed is still shown, and an export where no line repeats gets the very
// same set of lines.
func TestDiffLinesKeepsWhatTheSetComparisonShowed(t *testing.T) {
	for _, tc := range driftCases(t) {
		got := diffLines(tc.before, tc.after)
		for _, line := range setDiffLines(tc.before, tc.after) {
			if !slices.Contains(unorderedLines(got), line.Kind+" "+line.Text) {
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
		got := diffLines(tc.before, tc.after)
		if want := setDiffLines(tc.before, tc.after); !slices.Equal(unorderedLines(got), unorderedLines(want)) {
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
	want := []DriftLine{
		{Kind: "added", Text: "\toption target 'ACCEPT'", Section: "config rule"},
		{Kind: "removed", Text: "\toption target 'DROP'", Section: "config rule"},
	}

	probe := ProbeDrift()
	if !probe.HasBaseline || probe.Changes != 2 || len(probe.Configs) != 1 || probe.Configs[0].Config != "firewall" {
		t.Fatalf("probe = %+v, want one changed config with two lines: firewall", probe)
	}
	if !slices.Equal(probe.Configs[0].Lines, want) {
		t.Fatalf("lines = %+v, want %+v", probe.Configs[0].Lines, want)
	}

	node := localFleetDriftNode("gw", "Gateway")
	if node.Changes != 2 || len(node.Configs) != 1 || !slices.Equal(node.Configs[0].Lines, want) {
		t.Fatalf("fleet node = %+v, want the same firewall change", node)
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

// driftJSON probes with one config in the baseline and on the router, and
// returns the reply of /api/drift, already redacted.
func driftJSON(t *testing.T, config, before, after string) (DriftProbe, string) {
	t.Helper()
	writeDriftBaseline(t, map[string]string{config: before})
	fakeUCIExport(t, map[string]string{config: after})
	probe := ProbeDrift().Redacted()
	raw, err := json.Marshal(probe.Configs)
	if err != nil {
		t.Fatal(err)
	}
	return probe, string(raw)
}

// The first matching rule wins, so the same sections in another order are a
// change in the firewall even though no line was added or removed (#1775).
func TestProbeDriftReportsTheOrderOfTheFirewall(t *testing.T) {
	const (
		redirectA = "config redirect\n\toption name 'web'\n\toption src_dport '80'\n\toption dest_ip '192.0.2.10'\n"
		redirectB = "config redirect\n\toption name 'all'\n\toption src_dport '1-1024'\n\toption dest_ip '192.0.2.20'\n"
		natA      = "config nat\n\toption name 'one'\n\toption src 'wan'\n\toption target 'MASQUERADE'\n"
		natB      = "config nat\n\toption name 'two'\n\toption src 'wan'\n\toption target 'ACCEPT'\n"
		named     = "config rule 'ng_block'\n\toption src 'lan'\n\toption target 'REJECT'\n"
		// The value holds a line that looks like the start of a section.
		multiline = "config rule\n\toption name 'one\nconfig rule\ntwo'\n\toption target 'DROP'\n"
	)
	const reordered = `[{"config":"firewall","lines":[],"order_changed":true}]`
	base := driftExport(driftDefaults, driftZoneLan, driftZoneWan)
	telnetShuffled := "config rule\n\toption target 'DROP'\n\toption dest_port '23'\n\toption name 'telnet-wan'\n\toption src 'wan'\n\toption proto 'tcp'\n"

	for _, tc := range []struct{ name, before, after, want string }{
		{"two rules swap places", driftFirewall,
			driftExport(base, driftSSH, driftPing, driftTelnet), reordered},
		{"a named rule moves", driftExport(base, driftPing, named),
			driftExport(base, named, driftPing), reordered},
		{"two redirects swap places", driftExport(base, redirectA, redirectB),
			driftExport(base, redirectB, redirectA), reordered},
		{"two nat rules swap places", driftExport(base, natA, natB),
			driftExport(base, natB, natA), reordered},
		{"two rules trade their targets", driftFirewall,
			driftExport(base, strings.Replace(driftPing, "'ACCEPT'", "'DROP'", 1), strings.Replace(driftSSH, "'DROP'", "'ACCEPT'", 1), driftTelnet), reordered},
		{"two zones trade their input", driftFirewall,
			driftExport(driftDefaults, strings.Replace(driftZoneLan, "input 'ACCEPT'", "input 'REJECT'", 1), strings.Replace(driftZoneWan, "input 'REJECT'", "input 'ACCEPT'", 1), driftPing, driftSSH, driftTelnet), reordered},

		{"nothing changed", driftFirewall, driftFirewall, `[]`},
		{"only blank lines differ", driftFirewall,
			strings.ReplaceAll(driftFirewall, "\n\n", "\n") + "\n\n", `[]`},
		{"the options of a rule are in another order", driftFirewall,
			driftExport(base, driftPing, driftSSH, telnetShuffled), `[]`},
		{"two zones swap places", driftFirewall,
			driftExport(driftDefaults, driftZoneWan, driftZoneLan, driftPing, driftSSH, driftTelnet), `[]`},
		{"the rules move above the zones", driftFirewall,
			driftExport(driftDefaults, driftPing, driftSSH, driftTelnet, driftZoneLan, driftZoneWan), `[]`},
		{"a rule moves past a redirect", driftExport(base, driftPing, redirectA),
			driftExport(base, redirectA, driftPing), `[]`},
		{"a value spans several lines", driftExport(base, multiline, driftPing),
			driftExport(driftDefaults, driftZoneWan, driftZoneLan, multiline, driftPing), `[]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			probe, got := driftJSON(t, "firewall", tc.before, tc.after)
			if got != tc.want || probe.Changes != driftChangeCount(probe.Configs) {
				t.Fatalf("changes = %d, configs = %s\nwant %s", probe.Changes, got, tc.want)
			}
		})
	}
}

// uci numbers the anonymous sections by position, so deleting, adding or
// naming one renumbers the rest. Those already show as lines and must not be
// reported as a change of order too.
func TestProbeDriftDoesNotCallARenumberedSectionReordered(t *testing.T) {
	base := driftExport(driftDefaults, driftZoneLan, driftZoneWan)
	for _, tc := range []struct{ name, after string }{
		{"a rule is deleted above the others", driftExport(base, driftSSH, driftTelnet)},
		{"a rule is added above the others", driftExport(base, "config rule\n\toption name 'new'\n", driftPing, driftSSH, driftTelnet)},
		{"an anonymous rule gets a name", driftExport(base, strings.Replace(driftPing, "config rule", "config rule 'ping'", 1), driftSSH, driftTelnet)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			probe, got := driftJSON(t, "firewall", driftFirewall, tc.after)
			if len(probe.Configs) != 1 || len(probe.Configs[0].Lines) == 0 || strings.Contains(got, "order_changed") {
				t.Fatalf("configs = %s, want lines and no order_changed", got)
			}
		})
	}
}

// The order is only reported where it decides the result.
func TestProbeDriftIgnoresTheOrderOfOtherConfigs(t *testing.T) {
	const (
		lan = "config interface 'lan'\n\toption proto 'static'\n"
		wan = "config interface 'wan'\n\toption proto 'dhcp'\n"
	)
	if _, got := driftJSON(t, "network", driftExport("package network\n", lan, wan), driftExport("package network\n", wan, lan)); got != `[]` {
		t.Fatalf("network = %s, want no drift", got)
	}
	// The rules of another package are not the firewall's.
	if _, got := driftJSON(t, "dhcp", driftFirewall, driftExport(driftDefaults, driftZoneLan, driftZoneWan, driftSSH, driftPing, driftTelnet)); got != `[]` {
		t.Fatalf("dhcp = %s, want no drift", got)
	}
}

// The fleet report shows it for this node and for a member that sends it. A
// member on an earlier version has no such field, which reads as no change.
func TestFleetDriftReportsTheOrderOfTheFirewall(t *testing.T) {
	const reordered = `[{"config":"firewall","lines":[],"order_changed":true}]`
	configsOf := func(n FleetDriftNode) string {
		raw, err := json.Marshal(n.Configs)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	driftJSON(t, "firewall", driftFirewall, driftExport(driftDefaults, driftZoneLan, driftZoneWan, driftSSH, driftPing, driftTelnet))
	if n := localFleetDriftNode("gw", "Gateway"); n.Changes != 1 || configsOf(n) != reordered {
		t.Fatalf("local node: changes = %d, configs = %s", n.Changes, configsOf(n))
	}

	for reply, want := range map[string]string{
		reordered: reordered,
		`[{"config":"firewall","lines":[{"kind":"added","text":"config rule"}]}]`: `[{"config":"firewall","lines":[{"kind":"added","text":"config rule"}]}]`,
	} {
		var probe DriftProbe
		if err := json.Unmarshal([]byte(`{"has_baseline":true,"changes":1,"configs":`+reply+`}`), &probe); err != nil {
			t.Fatal(err)
		}
		n := FleetDriftNode{ID: "ap1", Reachable: true}
		n.applyProbe(&probe)
		if got := configsOf(n); got != want || n.Changes != 1 {
			t.Errorf("member: changes = %d, configs = %s\nwant %s", n.Changes, got, want)
		}
	}
}
