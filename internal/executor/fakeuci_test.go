package executor

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gnacho/netgrip/internal/execx"
)

// A uci that keeps state, for the tests that care about the end state rather
// than the calls. The argv log fakes answer "was revert called"; this one
// answers "is the config back to what it was", which is the question #1323
// was actually about and the one #1334 asked to cover.
//
// It is a helper process: the shim on PATH re-executes the test binary, so
// the behaviour lives in Go next to the tests instead of in a shell script.
// Two dirs stand in for the real ones - a config dir for the committed state
// and a savedir for the staged deltas - and both are temporary.

// fakeUCIEntryNotFound is what the real uci prints and exits 1 with, measured
// on OpenWrt 25.12.5 and on a router in use:
//
//	# uci delete network.wan.no_such_option; echo "exit=$?"
//	uci: Entry not found
//	exit=1
const fakeUCIEntryNotFound = "uci: Entry not found"

// statefulUCI installs it and returns the config dir, so a test can read the
// file the way the router would.
func statefulUCI(t *testing.T, packages map[string]string) string {
	t.Helper()
	configDir, savedir, bin := t.TempDir(), t.TempDir(), t.TempDir()
	for name, body := range packages {
		if err := os.WriteFile(filepath.Join(configDir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	script := "#!/bin/sh\n" +
		"UCI_FAKE_CONFIG=" + configDir + " UCI_FAKE_SAVEDIR=" + savedir + " " +
		"exec " + os.Args[0] + " -test.run=TestUCIHelperProcess -- \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "uci"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return configDir
}

// TestUCIHelperProcess is the fake itself. It does nothing unless the shim
// started it.
func TestUCIHelperProcess(t *testing.T) {
	configDir := os.Getenv("UCI_FAKE_CONFIG")
	if configDir == "" {
		t.Skip("not the helper process")
	}
	args := os.Args
	for i, a := range args {
		if a == "--" {
			args = args[i+1:]
			break
		}
	}
	os.Exit(runFakeUCI(configDir, os.Getenv("UCI_FAKE_SAVEDIR"), args, os.Stdin, os.Stdout, os.Stderr))
}

// runFakeUCI implements the subset of uci the executor uses: set, delete,
// commit, revert, export, import and changes. It is a function so it can be
// tested on its own - a fake nobody checks is a second implementation of the
// bug.
func runFakeUCI(configDir, savedir string, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "uci: no command")
		return 1
	}
	// -q only silences errors; it does not make a missing entry succeed.
	var argv []string
	for _, a := range args {
		if a == "-q" {
			continue
		}
		argv = append(argv, a)
	}
	deltaPath := func(config string) string { return filepath.Join(savedir, config) }
	readDeltas := func(config string) []string {
		b, err := os.ReadFile(deltaPath(config))
		if err != nil {
			return nil
		}
		var out []string
		for _, l := range strings.Split(string(b), "\n") {
			if strings.TrimSpace(l) != "" {
				out = append(out, l)
			}
		}
		return out
	}
	stage := func(config, line string) int {
		f, err := os.OpenFile(deltaPath(config), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			fmt.Fprintln(stderr, "uci: I/O error")
			return 1
		}
		defer f.Close()
		fmt.Fprintln(f, line)
		return 0
	}

	switch argv[0] {
	case "set", "delete":
		if len(argv) < 2 {
			fmt.Fprintln(stderr, "uci: invalid argument")
			return 1
		}
		key, value, hasValue := strings.Cut(argv[1], "=")
		parts := strings.SplitN(key, ".", 3)
		config := parts[0]
		lines, err := os.ReadFile(filepath.Join(configDir, config))
		if err != nil {
			fmt.Fprintln(stderr, fakeUCIEntryNotFound)
			return 1
		}
		merged := applyFakeDeltas(strings.Split(string(lines), "\n"), readDeltas(config))
		if argv[0] == "delete" {
			if !fakeUCIHas(merged, key) {
				fmt.Fprintln(stderr, fakeUCIEntryNotFound)
				return 1
			}
			return stage(config, "-"+key)
		}
		if !hasValue {
			fmt.Fprintln(stderr, "uci: invalid argument")
			return 1
		}
		// Setting an option of a section that does not exist is an error,
		// the same as on a router; declaring the section itself is not.
		if len(parts) == 3 && !fakeUCIHasSection(merged, parts[1]) {
			fmt.Fprintln(stderr, fakeUCIEntryNotFound)
			return 1
		}
		return stage(config, key+"='"+value+"'")
	case "commit":
		if len(argv) < 2 {
			fmt.Fprintln(stderr, "uci: invalid argument")
			return 1
		}
		config := argv[1]
		path := filepath.Join(configDir, config)
		b, err := os.ReadFile(path)
		if err != nil {
			return 0 // nothing to commit into
		}
		merged := applyFakeDeltas(strings.Split(string(b), "\n"), readDeltas(config))
		if err := os.WriteFile(path, []byte(strings.Join(merged, "\n")), 0o644); err != nil {
			fmt.Fprintln(stderr, "uci: I/O error")
			return 1
		}
		os.Remove(deltaPath(config))
		return 0
	case "revert":
		if len(argv) < 2 {
			fmt.Fprintln(stderr, "uci: invalid argument")
			return 1
		}
		os.Remove(deltaPath(argv[1]))
		return 0
	case "export":
		if len(argv) < 2 {
			fmt.Fprintln(stderr, "uci: invalid argument")
			return 1
		}
		b, err := os.ReadFile(filepath.Join(configDir, argv[1]))
		if err != nil {
			fmt.Fprintln(stderr, fakeUCIEntryNotFound)
			return 1
		}
		// Real uci exports the merged view: the file plus whatever is
		// staged.
		merged := applyFakeDeltas(strings.Split(string(b), "\n"), readDeltas(argv[1]))
		fmt.Fprint(stdout, strings.Join(merged, "\n"))
		return 0
	case "import":
		if len(argv) < 2 {
			fmt.Fprintln(stderr, "uci: invalid argument")
			return 1
		}
		body, err := io.ReadAll(stdin)
		if err != nil {
			fmt.Fprintln(stderr, "uci: I/O error")
			return 1
		}
		if err := os.WriteFile(filepath.Join(configDir, argv[1]), body, 0o644); err != nil {
			fmt.Fprintln(stderr, "uci: I/O error")
			return 1
		}
		return 0
	case "changes":
		configs := argv[1:]
		if len(configs) == 0 {
			entries, _ := os.ReadDir(savedir)
			for _, e := range entries {
				configs = append(configs, e.Name())
			}
		}
		for _, c := range configs {
			for _, l := range readDeltas(c) {
				fmt.Fprintln(stdout, l)
			}
		}
		return 0
	}
	fmt.Fprintf(stderr, "uci: unknown command %q\n", argv[0])
	return 1
}

// applyFakeDeltas replays staged delta lines onto the config text, editing
// lines in place so anything the fake does not understand - lists, comments,
// blank lines - survives a commit untouched. That is what makes "the file is
// byte-identical to the snapshot" worth asserting.
func applyFakeDeltas(lines, deltas []string) []string {
	for _, d := range deltas {
		if strings.HasPrefix(d, "-") {
			lines = fakeUCIDelete(lines, strings.TrimPrefix(d, "-"))
			continue
		}
		key, value, _ := strings.Cut(d, "=")
		lines = fakeUCISet(lines, key, strings.Trim(value, "'"))
	}
	return lines
}

// fakeUCISection finds the line index of a section block and the index just
// past its last attribute.
func fakeUCISection(lines []string, section string) (start, end int) {
	start, end = -1, -1
	for i, l := range lines {
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, "config ") {
			if start >= 0 {
				return start, end
			}
			if fields := strings.Fields(t); len(fields) >= 3 && strings.Trim(fields[2], "'\"") == section {
				start, end = i, i+1
			}
			continue
		}
		if start >= 0 && (strings.HasPrefix(t, "option ") || strings.HasPrefix(t, "list ")) {
			end = i + 1
		}
	}
	return start, end
}

func fakeUCIHasSection(lines []string, section string) bool {
	start, _ := fakeUCISection(lines, section)
	return start >= 0
}

func fakeUCIHas(lines []string, key string) bool {
	parts := strings.SplitN(key, ".", 3)
	if len(parts) < 2 {
		return false
	}
	start, end := fakeUCISection(lines, parts[1])
	if start < 0 {
		return false
	}
	if len(parts) == 2 {
		return true
	}
	for i := start; i < end && i < len(lines); i++ {
		if fakeUCIOptionName(lines[i]) == parts[2] {
			return true
		}
	}
	return false
}

func fakeUCIOptionName(line string) string {
	t := strings.TrimSpace(line)
	rest, ok := strings.CutPrefix(t, "option ")
	if !ok {
		return ""
	}
	fields := strings.Fields(rest)
	if len(fields) == 0 {
		return ""
	}
	return fields[0]
}

func fakeUCISet(lines []string, key, value string) []string {
	parts := strings.SplitN(key, ".", 3)
	if len(parts) < 2 {
		return lines
	}
	start, end := fakeUCISection(lines, parts[1])
	if len(parts) == 2 {
		// Declaring a section: type change, or a new block at the end.
		if start >= 0 {
			lines[start] = "config " + value + " '" + parts[1] + "'"
			return lines
		}
		return append(lines, "", "config "+value+" '"+parts[1]+"'")
	}
	if start < 0 {
		return lines
	}
	for i := start; i < end && i < len(lines); i++ {
		if fakeUCIOptionName(lines[i]) == parts[2] {
			lines[i] = "\toption " + parts[2] + " '" + value + "'"
			return lines
		}
	}
	out := append([]string{}, lines[:end]...)
	out = append(out, "\toption "+parts[2]+" '"+value+"'")
	return append(out, lines[end:]...)
}

func fakeUCIDelete(lines []string, key string) []string {
	parts := strings.SplitN(key, ".", 3)
	if len(parts) < 2 {
		return lines
	}
	start, end := fakeUCISection(lines, parts[1])
	if start < 0 {
		return lines
	}
	if len(parts) == 2 {
		return append(append([]string{}, lines[:start]...), lines[end:]...)
	}
	for i := start; i < end && i < len(lines); i++ {
		if fakeUCIOptionName(lines[i]) == parts[2] {
			return append(append([]string{}, lines[:i]...), lines[i+1:]...)
		}
	}
	return lines
}

// The network config the integration tests start from.
const fakeNetworkConfig = `package 'network'

config interface 'lan'
	option device 'br-lan'
	option proto 'static'
	option ipaddr '192.168.1.1'
	option netmask '255.255.255.0'

config interface 'wan'
	option device 'wan'
	option proto 'dhcp'
	option metric '10'
`

const fakeFirewallConfig = `package 'firewall'

config zone 'wan_zone'
	option name 'wan'
	option masq '1'
`

// A fake nobody checks is a second implementation of the bug, so its two
// behaviours the tests lean on are measured against the real uci's: deleting
// what is not there fails, and a commit writes the staged deltas and leaves
// everything else alone.
func TestTheFakeUCIBehavesLikeTheRealOne(t *testing.T) {
	configDir := statefulUCI(t, map[string]string{"network": fakeNetworkConfig})

	if err := Run(Op{Kind: "uci_delete", Args: []string{"network.wan.no_such_option"}}); err != nil {
		t.Fatalf("the executor swallows Entry not found, so this must be a no-op: %v", err)
	}
	if err := Run(Op{Kind: "uci_set", Args: []string{"network.no_such_section.proto", "dhcp"}}); err == nil {
		t.Fatal("setting an option on a section that does not exist must fail")
	}

	if err := Apply([]Op{
		{Kind: "uci_set", Args: []string{"network.wan.proto", "pppoe"}},
		{Kind: "uci_set", Args: []string{"network.wan.username", "someone"}},
		{Kind: "uci_delete", Args: []string{"network.wan.metric"}},
		{Kind: "uci_commit", Args: []string{"network"}},
	}, nil); err != nil {
		t.Fatalf("apply: %v", err)
	}

	got := readFakeConfig(t, configDir, "network")
	for _, want := range []string{"option proto 'pppoe'", "option username 'someone'"} {
		if !strings.Contains(got, want) {
			t.Fatalf("the commit did not write %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "metric") {
		t.Fatalf("the delete did not reach the file:\n%s", got)
	}
	if !strings.Contains(got, "option ipaddr '192.168.1.1'") {
		t.Fatalf("an untouched section was damaged:\n%s", got)
	}
	if changes := fakeUCIChangesNow(t); changes != "" {
		t.Fatalf("a committed batch left deltas staged: %q", changes)
	}
}

func readFakeConfig(t *testing.T, dir, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func fakeUCIChangesNow(t *testing.T) string {
	t.Helper()
	out, err := execx.Output(execx.Probe, "uci", "changes")
	if err != nil {
		t.Fatalf("uci changes: %v", err)
	}
	return strings.TrimSpace(string(out))
}

// TestAFailedBatchLeavesTheConfigExactlyAsItWas is #1323's actual claim,
// asserted on the end state instead of on the calls: a batch that fails
// halfway, with a snapshot restore as the rollback, must leave the config
// byte-identical and nothing staged.
func TestAFailedBatchLeavesTheConfigExactlyAsItWas(t *testing.T) {
	configDir := statefulUCI(t, map[string]string{
		"network":  fakeNetworkConfig,
		"firewall": fakeFirewallConfig,
	})
	before := readFakeConfig(t, configDir, "network")
	beforeFirewall := readFakeConfig(t, configDir, "firewall")

	snap, err := Snapshot("network")
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}

	// The batch writes to two configs and then fails: the op that fails is a
	// delete of something absent in a config that does exist... which the
	// executor swallows. So it fails the way a real one does instead - on a
	// section that is not there.
	err = Apply([]Op{
		{Kind: "uci_set", Args: []string{"network.wan.proto", "static"}},
		{Kind: "uci_set", Args: []string{"network.wan.ipaddr", "10.0.0.2"}},
		{Kind: "uci_set", Args: []string{"firewall.wan_zone.masq", "0"}},
		{Kind: "uci_set", Args: []string{"network.nonexistent.proto", "dhcp"}},
		{Kind: "uci_commit", Args: []string{"network"}},
	}, nil)
	if err == nil {
		t.Fatal("the batch must report the failing op")
	}

	// What #1323 fixed: the earlier sets are no longer waiting in the
	// savedir for the next commit of those configs.
	if changes := fakeUCIChangesNow(t); changes != "" {
		t.Fatalf("a failed batch left deltas staged:\n%s", changes)
	}

	// And the rollback path on top of it: restoring the snapshot must not
	// pick anything up on the way.
	if err := Restore("network", snap); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if after := readFakeConfig(t, configDir, "network"); after != before {
		t.Fatalf("the config is not what it was.\n--- before:\n%s\n--- after:\n%s", before, after)
	}
	if after := readFakeConfig(t, configDir, "firewall"); after != beforeFirewall {
		t.Fatalf("the other config the batch touched changed:\n%s", after)
	}
	if changes := fakeUCIChangesNow(t); changes != "" {
		t.Fatalf("the restore left deltas staged:\n%s", changes)
	}
}

// The same flow without the failure, so the test above is not passing because
// nothing ever reaches the file.
func TestASuccessfulBatchDoesReachTheFile(t *testing.T) {
	configDir := statefulUCI(t, map[string]string{"network": fakeNetworkConfig})
	before := readFakeConfig(t, configDir, "network")

	if err := Apply([]Op{
		{Kind: "uci_set", Args: []string{"network.wan.proto", "static"}},
		{Kind: "uci_set", Args: []string{"network.wan.ipaddr", "10.0.0.2"}},
		{Kind: "uci_commit", Args: []string{"network"}},
	}, nil); err != nil {
		t.Fatalf("apply: %v", err)
	}

	after := readFakeConfig(t, configDir, "network")
	if after == before {
		t.Fatal("a successful batch changed nothing")
	}
	if !strings.Contains(after, "option ipaddr '10.0.0.2'") {
		t.Fatalf("the new address is not in the file:\n%s", after)
	}
	if changes := fakeUCIChangesNow(t); changes != "" {
		t.Fatalf("deltas left staged after a commit: %q", changes)
	}
}
