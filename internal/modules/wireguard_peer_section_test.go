package modules

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
)

// A router that keeps state, for the tests that add and remove WireGuard
// peers and then look at what is left in the config. Peer management reads
// through uciExec, through `sh -c "uci show ..."` and through wg, and writes
// through the executor, so the stand-in has to be a real uci and a real wg on
// PATH. Both shims re-execute this test binary (the idea of the executor's
// fakeuci_test.go), and the state is one file per config in `uci show` form,
// which is also what the assertions parse.

const wgFakeStateEnv = "NETGRIP_WG_FAKE_STATE"

// fakeWGRouter installs the stand-ins and returns a reader of the network
// config as `uci show network` would print it.
func fakeWGRouter(t *testing.T, network string) func() string {
	t.Helper()
	state, bin := t.TempDir(), t.TempDir()
	networkPath := filepath.Join(state, "network")
	if err := os.WriteFile(networkPath, []byte(network), 0o644); err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// The helper gets a PATH with nothing on it. This package resolves the
	// managed interface with `uci show network` while it initialises, and with
	// the shim still reachable the helper would start itself again forever.
	// Under -race a Go program sleeps a second on its way out, and one
	// operation starts the helper some 25 times: the helper runs one command
	// on one goroutine and has nothing to wait for.
	for _, tool := range []string{"uci", "wg"} {
		script := "#!/bin/sh\nPATH=/nonexistent\nGORACE=\"$GORACE atexit_sleep_ms=0\"\nexport PATH GORACE\n" +
			"exec " + shellQuote(self) + " -test.run='^TestWGFakeRouterHelperProcess$' -- " + tool + " \"$@\"\n"
		if err := os.WriteFile(filepath.Join(bin, tool), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, tool := range []string{"ifup", "ifdown"} {
		if err := os.WriteFile(filepath.Join(bin, tool), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// PATH holds the stand-ins and the three tools the module's own pipelines
	// use, and nothing else: the machine running the tests may have a wg.
	for _, tool := range []string{"sh", "grep", "cut"} {
		real, err := exec.LookPath(tool)
		if err != nil {
			t.Skipf("%s is not available: %v", tool, err)
		}
		if err := os.Symlink(real, filepath.Join(bin, tool)); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)
	t.Setenv(wgFakeStateEnv, state)
	// The reads that already have a seam skip the fork and reach the same
	// state through the same function.
	SetUciExecForTest(t, func(args ...string) ([]byte, error) {
		var out bytes.Buffer
		if code := runWGFakeUCI(state, args, nil, &out, io.Discard); code != 0 {
			return out.Bytes(), fmt.Errorf("exit status %d", code)
		}
		return out.Bytes(), nil
	})

	oldIface, oldEndpoint, oldClients := wgIface, wgEndpointFile, wgClientsPath
	wgIface = "wg0"
	// A stored endpoint keeps the probe from asking DDNS for a suggestion.
	wgEndpointFile = filepath.Join(state, "wg_endpoint")
	if err := os.WriteFile(wgEndpointFile, []byte("vpn.example.org\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	wgClientsPath = filepath.Join(state, "wg-clients.json")
	t.Cleanup(func() { wgIface, wgEndpointFile, wgClientsPath = oldIface, oldEndpoint, oldClients })

	return func() string {
		t.Helper()
		b, err := os.ReadFile(networkPath)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
}

// TestWGFakeRouterHelperProcess is not a test: it is the uci and the wg the
// shims start.
func TestWGFakeRouterHelperProcess(t *testing.T) {
	state := os.Getenv(wgFakeStateEnv)
	if state == "" {
		t.Skip("not the helper process")
	}
	args := os.Args
	for i, a := range args {
		if a == "--" {
			args = args[i+1:]
			break
		}
	}
	if len(args) == 0 {
		os.Exit(2)
	}
	switch args[0] {
	case "uci":
		os.Exit(runWGFakeUCI(state, args[1:], os.Stdin, os.Stdout, os.Stderr))
	case "wg":
		os.Exit(runWGFakeWG(state, args[1:], os.Stdout))
	}
	os.Exit(2)
}

// runWGFakeUCI implements the subset of uci that peer management uses. Like
// the real one, `set` on a section that already exists succeeds and rewrites
// it, and `add_list` appends to the list that is there: that is exactly what
// made a reused section name destructive (#1600). Nothing is staged, so
// commit and revert have nothing to do. Deleting an anonymous section does
// not renumber the ones after it; no test here deletes one.
func runWGFakeUCI(state string, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	var argv []string
	for _, a := range args {
		if a != "-q" {
			argv = append(argv, a)
		}
	}
	if len(argv) < 2 {
		fmt.Fprintln(stderr, "uci: invalid argument")
		return 1
	}
	key, value, hasValue := strings.Cut(argv[1], "=")
	config, _, _ := strings.Cut(key, ".")
	path := filepath.Join(state, config)
	if argv[0] == "import" {
		body, err := io.ReadAll(stdin)
		if err != nil || os.WriteFile(path, body, 0o644) != nil {
			fmt.Fprintln(stderr, "uci: I/O error")
			return 1
		}
		return 0
	}
	data, err := os.ReadFile(path)
	if err != nil {
		fmt.Fprintln(stderr, "uci: Entry not found")
		return 1
	}
	var lines []string
	for _, l := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(l) != "" {
			lines = append(lines, l)
		}
	}
	find := func(k string) int {
		for i, l := range lines {
			if strings.HasPrefix(l, k+"=") {
				return i
			}
		}
		return -1
	}

	switch argv[0] {
	case "show", "export":
		fmt.Fprint(stdout, string(data))
		return 0
	case "commit", "revert":
		return 0
	case "get":
		i := find(key)
		if i < 0 {
			fmt.Fprintln(stderr, "uci: Entry not found")
			return 1
		}
		_, v, _ := strings.Cut(lines[i], "=")
		fmt.Fprintln(stdout, strings.Join(parseUCIValues(v), " "))
		return 0
	case "set", "add_list":
		if !hasValue {
			fmt.Fprintln(stderr, "uci: invalid argument")
			return 1
		}
		at := find(key)
		if strings.Count(key, ".") == 1 {
			// Declaring a section: a new one, or the type of an existing one.
			if at >= 0 {
				lines[at] = key + "=" + value
			} else {
				lines = append(lines, key+"="+value)
			}
			break
		}
		section := key[:strings.LastIndex(key, ".")]
		last := find(section)
		if last < 0 {
			fmt.Fprintln(stderr, "uci: Entry not found")
			return 1
		}
		switch {
		case at >= 0 && argv[0] == "add_list":
			lines[at] += " '" + value + "'"
		case at >= 0:
			lines[at] = key + "='" + value + "'"
		default:
			for i, l := range lines {
				if strings.HasPrefix(l, section+".") {
					last = i
				}
			}
			rest := append([]string{key + "='" + value + "'"}, lines[last+1:]...)
			lines = append(lines[:last+1], rest...)
		}
	case "delete":
		if find(key) < 0 {
			fmt.Fprintln(stderr, "uci: Entry not found")
			return 1
		}
		var kept []string
		for _, l := range lines {
			if !strings.HasPrefix(l, key+"=") && !strings.HasPrefix(l, key+".") {
				kept = append(kept, l)
			}
		}
		lines = kept
	default:
		fmt.Fprintf(stderr, "uci: unknown command %q\n", argv[0])
		return 1
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		fmt.Fprintln(stderr, "uci: I/O error")
		return 1
	}
	return 0
}

// runWGFakeWG is the kernel side: the interface is up while its section
// exists, and its peers are the public keys the config holds for it, which is
// what an ifup loads.
func runWGFakeWG(state string, args []string, stdout io.Writer) int {
	if len(args) == 1 && args[0] == "genpsk" {
		fmt.Fprintln(stdout, wgFakeKey('P'))
		return 0
	}
	if len(args) < 2 || args[0] != "show" {
		return 1
	}
	data, err := os.ReadFile(filepath.Join(state, "network"))
	if err != nil {
		return 1
	}
	sections := parseUCIShow(string(data), "network")
	iface := args[1]
	if sections[iface].Option("proto") != "wireguard" {
		return 1
	}
	if len(args) == 2 {
		fmt.Fprintf(stdout, "interface: %s\n", iface)
		return 0
	}
	if args[2] != "peers" {
		return 1
	}
	for _, s := range sections {
		if s.Type == "wireguard_"+iface {
			fmt.Fprintln(stdout, s.Option("public_key"))
		}
	}
	return 0
}

// wgFakeKey is an obviously made-up key that still has the shape the module
// validates: 43 base64 characters and the padding.
func wgFakeKey(c byte) string {
	return strings.Repeat(string(c), 43) + "="
}

const wgFakeServer = `network.wg0=interface
network.wg0.proto='wireguard'
network.wg0.listen_port='51820'
network.wg0.addresses='10.66.0.1/24'
`

// wgFakePeer is one peer section as `uci show network` prints it.
func wgFakePeer(section, iface string, key byte, address string) string {
	base := "network." + section
	return base + "=wireguard_" + iface + "\n" +
		base + ".public_key='" + wgFakeKey(key) + "'\n" +
		base + ".description='peer " + string(key) + "'\n" +
		base + ".allowed_ips='" + address + "'\n"
}

// The configs a new peer has to fit into. want is the first free wgpeerN.
var wgPeerSectionCases = []struct {
	name    string
	network string
	want    string
}{
	{
		name:    "no peers",
		network: wgFakeServer,
		want:    "wgpeer0",
	},
	{
		name: "the middle one of three was removed",
		network: wgFakeServer +
			wgFakePeer("wgpeer0", "wg0", 'B', "10.66.0.2/32") +
			wgFakePeer("wgpeer2", "wg0", 'D', "10.66.0.4/32"),
		want: "wgpeer1",
	},
	{
		name: "the first one of three was removed",
		network: wgFakeServer +
			wgFakePeer("wgpeer1", "wg0", 'C', "10.66.0.3/32") +
			wgFakePeer("wgpeer2", "wg0", 'D', "10.66.0.4/32"),
		want: "wgpeer0",
	},
	{
		name: "several gaps",
		network: wgFakeServer +
			wgFakePeer("wgpeer0", "wg0", 'B', "10.66.0.2/32") +
			wgFakePeer("wgpeer3", "wg0", 'E', "10.66.0.5/32") +
			wgFakePeer("wgpeer5", "wg0", 'G', "10.66.0.7/32"),
		want: "wgpeer1",
	},
	{
		name: "the name belongs to a peer of another interface",
		network: wgFakeServer +
			wgFakePeer("wgpeer0", "wg0", 'B', "10.66.0.2/32") +
			wgFakePeer("wgpeer1", "wg0", 'C', "10.66.0.3/32") +
			"network.wg1=interface\nnetwork.wg1.proto='wireguard'\nnetwork.wg1.addresses='10.77.0.1/24'\n" +
			wgFakePeer("wgpeer2", "wg1", 'X', "10.77.0.2/32"),
		want: "wgpeer3",
	},
	{
		name: "the name belongs to a section of another type",
		network: wgFakeServer +
			"network.wgpeer0=route\nnetwork.wgpeer0.interface='lan'\nnetwork.wgpeer0.target='192.0.2.0/24'\n",
		want: "wgpeer1",
	},
	{
		name: "an anonymous peer from LuCI next to a named one",
		network: wgFakeServer +
			wgFakePeer("@wireguard_wg0[0]", "wg0", 'L', "10.66.0.2/32") +
			wgFakePeer("wgpeer2", "wg0", 'D', "10.66.0.4/32"),
		want: "wgpeer0",
	},
	{
		name: "only anonymous peers from LuCI",
		network: wgFakeServer +
			wgFakePeer("@wireguard_wg0[0]", "wg0", 'L', "10.66.0.2/32") +
			wgFakePeer("@wireguard_wg0[1]", "wg0", 'M', "10.66.0.3/32"),
		want: "wgpeer0",
	},
}

// wgPeerSectionOf returns the section the probe reports for a public key.
func wgPeerSectionOf(probe *WGProbe, pubkey string) string {
	for _, p := range probe.Peers {
		if p.PublicKey == pubkey {
			return p.Section
		}
	}
	return ""
}

// wgRewrittenSections lists the sections of before that are missing from
// after or no longer identical.
func wgRewrittenSections(before, after map[string]uciSection) []string {
	var out []string
	for name, was := range before {
		if is, ok := after[name]; !ok || !reflect.DeepEqual(was, is) {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

func TestNextWGPeerSectionIsTheFirstFreeName(t *testing.T) {
	for _, c := range wgPeerSectionCases {
		sections := parseUCIShow(c.network, "network")
		got := nextWGPeerSection(sections, nil)
		if got != c.want {
			t.Errorf("%s: nextWGPeerSection = %q, want %q", c.name, got, c.want)
		}
		if _, exists := sections[got]; exists {
			t.Errorf("%s: %q is a section that already exists", c.name, got)
		}
	}
	// A peer the probe listed holds its name even when the section list does
	// not have it: the two come from separate reads.
	peers := []WGPeer{{Section: "wgpeer0"}, {Section: "wgpeer1"}}
	if got := nextWGPeerSection(parseUCIShow(wgFakeServer, "network"), peers); got != "wgpeer2" {
		t.Errorf("nextWGPeerSection with peers from the probe = %q, want wgpeer2", got)
	}
}

// Adding a peer must never write to a section that is already there: the old
// name was "wgpeer" plus the number of peers, which after a removal is the
// name of a peer that still exists (#1600).
func TestAddWGPeerNeverWritesOverAnExistingSection(t *testing.T) {
	newKey := wgFakeKey('N')
	for _, c := range wgPeerSectionCases {
		t.Run(c.name, func(t *testing.T) {
			read := fakeWGRouter(t, c.network)
			before := parseUCIShow(read(), "network")

			probe, rolledBack, err := AddWGPeer("new phone", newKey, nil, false)
			if err != nil || rolledBack {
				t.Fatalf("AddWGPeer: err=%v rolledBack=%v", err, rolledBack)
			}

			after := parseUCIShow(read(), "network")
			for _, name := range wgRewrittenSections(before, after) {
				t.Errorf("section %q was there before the new peer and is no longer the same:\n was %+v\n is  %+v",
					name, before[name], after[name])
			}
			var added []string
			for name := range after {
				if _, ok := before[name]; !ok {
					added = append(added, name)
				}
			}
			if len(added) != 1 {
				t.Fatalf("the new peer must be one new section, got %v", added)
			}
			if s := after[added[0]]; s.Type != "wireguard_wg0" || s.Option("public_key") != newKey {
				t.Errorf("new section %q = %+v, want a wg0 peer with the new key", added[0], s)
			}
			if got := wgPeerSectionOf(probe, newKey); got != added[0] {
				t.Errorf("the probe reports the new peer in %q, the config has it in %q", got, added[0])
			}
			if len(probe.Peers) != strings.Count(c.network, "=wireguard_wg0\n")+1 {
				t.Errorf("peers after the add = %+v, an existing one is gone", probe.Peers)
			}
		})
	}
}

// The peer that fills a gap keeps its own identity: removing it by its key
// removes that section and leaves the neighbours as they were.
func TestWGPeerAddedIntoAGapIsTheOneRemoved(t *testing.T) {
	read := fakeWGRouter(t, wgFakeServer)
	keyA, keyB, keyC, keyD := wgFakeKey('A'), wgFakeKey('B'), wgFakeKey('C'), wgFakeKey('D')

	for _, key := range []string{keyA, keyB, keyC} {
		if _, rolledBack, err := AddWGPeer("peer", key, nil, false); err != nil || rolledBack {
			t.Fatalf("AddWGPeer: err=%v rolledBack=%v", err, rolledBack)
		}
	}
	probe, rolledBack, err := RemoveWGPeer(keyB)
	if err != nil || rolledBack {
		t.Fatalf("RemoveWGPeer: err=%v rolledBack=%v", err, rolledBack)
	}
	if a, c := wgPeerSectionOf(probe, keyA), wgPeerSectionOf(probe, keyC); a != "wgpeer0" || c != "wgpeer2" {
		t.Fatalf("after removing the middle peer: A in %q, C in %q, want wgpeer0 and wgpeer2", a, c)
	}
	neighbours := parseUCIShow(read(), "network")

	probe, rolledBack, err = AddWGPeer("peer", keyD, nil, false)
	if err != nil || rolledBack {
		t.Fatalf("AddWGPeer into the gap: err=%v rolledBack=%v", err, rolledBack)
	}
	if got := wgPeerSectionOf(probe, keyD); got != "wgpeer1" {
		t.Errorf("the new peer went to %q, want the gap wgpeer1", got)
	}
	if rewritten := wgRewrittenSections(neighbours, parseUCIShow(read(), "network")); len(rewritten) != 0 {
		t.Fatalf("adding into the gap rewrote %v", rewritten)
	}

	probe, rolledBack, err = RemoveWGPeer(keyD)
	if err != nil || rolledBack {
		t.Fatalf("RemoveWGPeer of the new peer: err=%v rolledBack=%v", err, rolledBack)
	}
	if after := parseUCIShow(read(), "network"); !reflect.DeepEqual(after, neighbours) {
		t.Fatalf("removing the new peer did not leave the config as it was before it:\n was %+v\n is  %+v", neighbours, after)
	}
	if len(probe.Peers) != 2 || wgPeerSectionOf(probe, keyA) != "wgpeer0" || wgPeerSectionOf(probe, keyC) != "wgpeer2" {
		t.Fatalf("peers after removing the new one = %+v, want A in wgpeer0 and C in wgpeer2", probe.Peers)
	}
}
