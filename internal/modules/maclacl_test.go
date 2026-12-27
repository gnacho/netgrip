package modules

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

const (
	aclMAC1 = "aa:bb:cc:dd:ee:01"
	aclMAC2 = "aa:bb:cc:dd:ee:02"
)

// aclEnv is a bridge with lan1 to lan4, of which lan4 is configured but has no
// device, and nothing saved. It returns what every apply was given.
func aclEnv(t *testing.T) *[][]macACLEntry {
	t.Helper()
	dir := t.TempDir()
	setForTest(t, &macAclPath, filepath.Join(dir, "mac-acl.json"))
	setForTest(t, &suspendMarkerPath, filepath.Join(dir, "suspended"))
	setForTest(t, &suspendLockPath, filepath.Join(dir, "lock"))
	setForTest(t, &macACLPortsFn, func() map[string]bool {
		return map[string]bool{"lan1": true, "lan2": true, "lan3": true, "lan4": true}
	})
	setForTest(t, &netdevExistsFn, func(name string) bool { return name != "lan4" })
	applied := &[][]macACLEntry{}
	setForTest(t, &applyMACACLRulesFn, func(acls []macACLEntry) error {
		*applied = append(*applied, acls)
		return nil
	})
	return applied
}

func writeACLFile(t *testing.T, body string) {
	t.Helper()
	if err := os.WriteFile(macAclPath, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func readACLFile(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile(macAclPath)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// A failed rule application must take the saved file back with it: a stored
// ACL whose rules never applied reads as enforced while nothing is.
func TestSetMACACLRevertsTheFileWhenTheRulesFail(t *testing.T) {
	aclEnv(t)
	previous := []macACLEntry{{Port: "lan2", Mode: "deny", MACs: []string{aclMAC1}, Confirmed: true}}
	if err := saveMACACLs(previous); err != nil {
		t.Fatal(err)
	}
	before := readACLFile(t)
	var applied [][]macACLEntry
	applyMACACLRulesFn = func(acls []macACLEntry) error {
		applied = append(applied, acls)
		if len(applied) == 1 {
			return errors.New("nft: table busy")
		}
		return nil
	}

	err := SetMACACL(MACACLSetRequest{Port: "lan2", Mode: "allow", MACs: []string{aclMAC2}})
	if err == nil || !strings.Contains(err.Error(), "table busy") {
		t.Fatalf("err = %v, want the one from nft", err)
	}
	if got := readACLFile(t); got != before {
		t.Errorf("the previous list was not restored:\n%s", got)
	}
	if len(applied) != 2 || !reflect.DeepEqual(applied[1], previous) {
		t.Errorf("applied %+v, want the previous rules last", applied)
	}
}

func TestMACACLRules(t *testing.T) {
	ports := map[string]bool{"lan1": true, "lan1.1": true, "lan2": true, "lan4": true}
	exists := func(name string) bool { return name != "lan4" }
	rules, skipped := macACLRules([]macACLEntry{
		{Port: "lan1", Mode: "deny", MACs: []string{"AA:BB:CC:DD:EE:01", aclMAC2, aclMAC1}},
		{Port: "lan4", Mode: "deny", MACs: []string{aclMAC1}},
		{Port: "lan1.1", Mode: "allow", MACs: []string{aclMAC1}, Confirmed: true},
		{Port: "lan2", Mode: "allow", MACs: []string{aclMAC1}},
		{Port: "wan", Mode: "deny", MACs: []string{aclMAC1}},
	}, ports, exists)
	want := `add table netdev netgrip_acl
delete table netdev netgrip_acl
table netdev netgrip_acl {
	chain acl_lan1 {
		type filter hook ingress device "lan1" priority -10; policy accept;
		ether saddr == { aa:bb:cc:dd:ee:01, aa:bb:cc:dd:ee:02 } drop
	}
	chain acl_lan1_2e1 {
		type filter hook ingress device "lan1.1" priority -10; policy accept;
		ether saddr != { aa:bb:cc:dd:ee:01 } drop
	}
}
`
	if rules != want {
		t.Errorf("rules:\n%s\nwant:\n%s", rules, want)
	}
	// The missing port, the unconfirmed list and the port outside the bridge.
	if len(skipped) != 3 {
		t.Errorf("skipped = %q", skipped)
	}
}

// Whatever a file on flash says, only checked names and addresses reach nft.
func TestMACACLRulesFromATamperedFile(t *testing.T) {
	const evil = "lan1\" priority 0; } }\nflush ruleset\n#"
	all := func(string) bool { return true }
	for name, e := range map[string]macACLEntry{
		"port":     {Port: evil, Mode: "deny", MACs: []string{aclMAC1}},
		"only mac": {Port: "lan1", Mode: "deny", MACs: []string{"aa } drop; } } flush ruleset"}},
		"mode":     {Port: "lan1", Mode: "flush ruleset", MACs: []string{aclMAC1}},
	} {
		if rules, _ := macACLRules([]macACLEntry{e}, map[string]bool{evil: true, "lan1": true}, all); rules != "" {
			t.Errorf("%s: %s", name, rules)
		}
	}
	rules, skipped := macACLRules([]macACLEntry{{Port: "lan1", Mode: "deny", MACs: []string{"junk", aclMAC1}}}, map[string]bool{"lan1": true}, all)
	if !strings.Contains(rules, "{ "+aclMAC1+" }") || len(skipped) != 1 {
		t.Errorf("the valid address has to stay: %q\n%s", skipped, rules)
	}
}

func TestMACACLChainNamesDoNotCollide(t *testing.T) {
	seen := map[string]string{}
	for _, port := range []string{"lan1.1", "lan1_1", "lan1-1", "lan1:1", "lan1@1", "lan11", "lan1_2e1", "LAN11"} {
		chain := macACLChain(port)
		if other, dup := seen[chain]; dup {
			t.Errorf("%s and %s share %s", port, other, chain)
		}
		seen[chain] = port
	}
}

func TestSetMACACLRejectsBadInput(t *testing.T) {
	applied := aclEnv(t)
	for name, req := range map[string]MACACLSetRequest{
		"no port":        {Mode: "deny", MACs: []string{aclMAC1}},
		"unknown mode":   {Port: "lan1", Mode: "drop", MACs: []string{aclMAC1}},
		"not in bridge":  {Port: "wan", Mode: "deny", MACs: []string{aclMAC1}},
		"port injection": {Port: "lan1\"; }", Mode: "deny", MACs: []string{aclMAC1}},
		"invalid mac":    {Port: "lan1", Mode: "deny", MACs: []string{aclMAC1, "aa:bb:cc"}},
		"mac injection":  {Port: "lan1", Mode: "deny", MACs: []string{aclMAC1 + " } drop; }"}},
		"multicast":      {Port: "lan1", Mode: "deny", MACs: []string{"01:00:5e:00:00:01"}},
		"empty list":     {Port: "lan1", Mode: "allow", MACs: []string{" "}},
	} {
		var input *MACACLInputError
		if err := SetMACACL(req); !errors.As(err, &input) {
			t.Errorf("%s: err = %v, want an input error", name, err)
		}
	}
	err := SetMACACL(MACACLSetRequest{Port: "lan1", Mode: "deny", MACs: []string{"aa:bb:cc"}})
	if err == nil || !strings.Contains(err.Error(), `"aa:bb:cc"`) {
		t.Errorf("the error does not say which address: %v", err)
	}
	if _, err := os.Stat(macAclPath); err == nil || len(*applied) != 0 {
		t.Errorf("something was saved or applied: %v", *applied)
	}
}

func TestSetMACACLNormalizesAndRemoves(t *testing.T) {
	applied := aclEnv(t)
	req := MACACLSetRequest{Port: "lan1", Mode: "allow", MACs: []string{" AA-BB-CC-DD-EE-01\r", "", aclMAC1, aclMAC2}}
	if err := SetMACACL(req); err != nil {
		t.Fatal(err)
	}
	want := []macACLEntry{{Port: "lan1", Mode: "allow", MACs: []string{aclMAC1, aclMAC2}, Confirmed: true}}
	if got := loadMACACLs(); !reflect.DeepEqual(got, want) {
		t.Errorf("saved %+v", got)
	}
	// Off also works for a port that left the bridge.
	macACLPortsFn = func() map[string]bool { return map[string]bool{"lan2": true} }
	if err := SetMACACL(MACACLSetRequest{Port: "lan1", Mode: "off"}); err != nil {
		t.Fatal(err)
	}
	if got := loadMACACLs(); len(got) != 0 {
		t.Errorf("still saved: %+v", got)
	}
	if last := (*applied)[len(*applied)-1]; len(last) != 0 {
		t.Errorf("still applied: %+v", last)
	}
}

// The file of a version before #1687: deny lists start working, allow lists
// wait for the user.
func TestMACACLMigration(t *testing.T) {
	applied := aclEnv(t)
	writeACLFile(t, `[
  {
    "port": "lan1",
    "mode": "deny",
    "macs": ["`+aclMAC1+`"]
  },
  {
    "port": "lan2",
    "mode": "allow",
    "macs": ["`+aclMAC2+`"]
  }
]`)
	enforced := func() string {
		t.Helper()
		rules, _ := macACLRules((*applied)[len(*applied)-1], macACLPortsFn(), netdevExistsFn)
		return rules
	}
	pending := func() map[string]bool {
		out := map[string]bool{}
		for _, p := range ProbeMACACL().Ports {
			if p.Pending {
				out[p.Port] = true
			}
		}
		return out
	}

	for name, apply := range map[string]func(){
		"boot":   func() { SyncMACACL() },
		"resume": func() { noFailures(t, restoreMACACL()) },
		"another port": func() {
			if err := SetMACACL(MACACLSetRequest{Port: "lan3", Mode: "deny", MACs: []string{aclMAC1}}); err != nil {
				t.Fatal(err)
			}
		},
	} {
		apply()
		if rules := enforced(); !strings.Contains(rules, `"lan1"`) || strings.Contains(rules, `"lan2"`) {
			t.Errorf("%s:\n%s", name, rules)
		}
		if got := pending(); !reflect.DeepEqual(got, map[string]bool{"lan2": true}) {
			t.Errorf("%s: pending = %v", name, got)
		}
	}

	if err := SetMACACL(MACACLSetRequest{Port: "lan2", Mode: "allow", MACs: []string{aclMAC2}}); err != nil {
		t.Fatal(err)
	}
	SyncMACACL()
	if rules := enforced(); !strings.Contains(rules, `"lan2"`) || len(pending()) != 0 {
		t.Errorf("saving it again has to confirm it, pending = %v:\n%s", pending(), rules)
	}
}

// With only unconfirmed lists there is nothing to bring back.
func TestResumeWithOnlyPendingLists(t *testing.T) {
	applied := aclEnv(t)
	writeACLFile(t, `[{"port":"lan2","mode":"allow","macs":["`+aclMAC2+`"]}]`)
	if items := restoreMACACL(); len(items) != 0 || len(*applied) != 0 {
		t.Errorf("items %+v, applied %+v", items, *applied)
	}
}

func TestMACACLWhileSuspended(t *testing.T) {
	applied := aclEnv(t)
	writeACLFile(t, `[]`)
	if err := os.WriteFile(suspendMarkerPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := SetMACACL(MACACLSetRequest{Port: "lan2", Mode: "allow", MACs: []string{aclMAC2}}); err != nil {
		t.Fatal(err)
	}
	if err := RestoreMACACL(); err != nil {
		t.Fatal(err)
	}
	if len(*applied) != 0 {
		t.Errorf("applied while suspended: %+v", *applied)
	}
	if got := loadMACACLs(); len(got) != 1 || got[0].pending() {
		t.Errorf("saved %+v, want it confirmed for the resume", got)
	}
}

func TestMACACLLockout(t *testing.T) {
	const self, ip = "aa:bb:cc:dd:ee:99", "192.168.1.50"
	allow := MACACLSetRequest{Port: "lan3", Mode: "allow", MACs: []string{aclMAC1}}
	allowSelf := MACACLSetRequest{Port: "lan3", Mode: "allow", MACs: []string{aclMAC1, strings.ToUpper(self)}}
	deny := MACACLSetRequest{Port: "lan3", Mode: "deny", MACs: []string{aclMAC1}}
	denySelf := MACACLSetRequest{Port: "lan3", Mode: "deny", MACs: []string{self}}
	here, there := map[string][]string{"lan3": {strings.ToUpper(self)}}, map[string][]string{"lan1": {self}}
	for name, tc := range map[string]struct {
		req  MACACLSetRequest
		mac  string
		fdb  map[string][]string
		want bool
	}{
		"allow without it":      {allow, self, here, true},
		"allow with it":         {allowSelf, self, here, false},
		"deny others":           {deny, self, here, false},
		"deny it":               {denySelf, self, here, true},
		"it is on another port": {allow, self, there, false},
		"nobody knows its port": {allow, self, map[string][]string{}, true},
		"seen on both":          {allow, self, map[string][]string{"lan1": {self}, "lan3": {self}}, true},
		"not a neighbour":       {allow, "", here, false},
		"removing the list":     {MACACLSetRequest{Port: "lan3", Mode: "off"}, self, here, false},
	} {
		t.Run(name, func(t *testing.T) {
			applied := aclEnv(t)
			setForTest(t, &macACLClientMACFn, func(got string) string {
				if got != ip {
					t.Errorf("asked for %q", got)
				}
				return tc.mac
			})
			setForTest(t, &probeL2ClientsFn, func() *L2Probe { return nil })
			setForTest(t, &brctlFdbFn, func() map[string][]string { return tc.fdb })
			resetBridgeFdbCache()
			t.Cleanup(resetBridgeFdbCache)

			req := tc.req
			req.ClientIP = ip
			var lockout *MACACLLockoutError
			if err := SetMACACL(req); errors.As(err, &lockout) != tc.want || (err != nil) != tc.want {
				t.Fatalf("err = %v, want a lockout = %v", err, tc.want)
			}
			if tc.want == (len(*applied) != 0) {
				t.Errorf("applied %+v", *applied)
			}
			req.AcceptLockout = true
			if err := SetMACACL(req); err != nil {
				t.Errorf("accepted: %v", err)
			}
		})
	}
}

func TestApplyMACACLReplacesTheOldTable(t *testing.T) {
	e := newSuspendEnv(t)
	SyncMACACL()
	if !e.has("netdev.netgrip_acl") || e.has("bridge.netgrip_acl") {
		t.Errorf("netdev=%v bridge=%v", e.has("netdev.netgrip_acl"), e.has("bridge.netgrip_acl"))
	}
	if err := SetMACACL(MACACLSetRequest{Port: "lan2", Mode: "off"}); err != nil {
		t.Fatal(err)
	}
	if e.has("netdev.netgrip_acl") {
		t.Error("the table stays with no list left")
	}
}

// The ports come from the configuration, and one that became the WAN is out
// even while the running bridge still has it.
func TestMACACLPortsFromTheConfiguration(t *testing.T) {
	e := newSuspendEnv(t)
	setForTest(t, &macACLPortsFn, macACLPorts)
	setForTest(t, &macACLLivePortsFn, func(string) map[string]bool {
		return map[string]bool{"lan2": true, "lan3": true, "lan5": true}
	})
	writeToolFile(t, e.conf, "network", `network.br=device
network.br.name='br-lan'
network.br.type='bridge'
network.br.ports='lan1' 'lan2'
network.lan=interface
network.lan.device='br-lan'
network.wan=interface
network.wan.device='lan3'
`)
	got := macACLPortsFn()
	if !got["lan1"] || !got["lan2"] || !got["lan5"] || got["lan3"] {
		t.Errorf("ports = %v", got)
	}
}

// The generated rules against a real kernel: two devices on a bridge, each
// behind its own port, in throwaway namespaces. Skipped where the machine
// cannot make them.
func TestMACACLRulesFilterInANetns(t *testing.T) {
	for _, tool := range []string{"unshare", "nft", "ip", "ping", "mount"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("no %s", tool)
		}
	}
	probe := "ip link add br0 type bridge && nft add table netdev t && mount -t tmpfs t /run"
	if out, err := exec.Command("unshare", "-Urnm", "sh", "-c", probe).CombinedOutput(); err != nil {
		t.Skipf("no namespaces here: %v\n%s", err, out)
	}

	const macA, macB = "02:00:00:00:00:0a", "02:00:00:00:00:0b"
	ports := map[string]bool{"va": true, "vb": true, "gone": true}
	exists := func(name string) bool { return name != "gone" }
	gone := macACLEntry{Port: "gone", Mode: "deny", MACs: []string{macA}}
	list := func(port, mode, mac string) macACLEntry {
		return macACLEntry{Port: port, Mode: mode, MACs: []string{mac}, Confirmed: true}
	}
	var script strings.Builder
	script.WriteString(`set -e
mount -t tmpfs t /run; mkdir -p /run/netns
ip link add br0 type bridge; ip link set br0 up; ip addr add 10.9.0.254/24 dev br0
for n in a b; do
	ip netns add $n
	ip link add v$n type veth peer name eth0 netns $n
	ip -n $n link set eth0 address 02:00:00:00:00:0$n
	ip link set v$n master br0; ip link set v$n up; ip -n $n link set eth0 up
done
ip -n a addr add 10.9.0.1/24 dev eth0; ip -n b addr add 10.9.0.2/24 dev eth0
ping_() { ip netns exec "$1" ping -c1 -W1 -q "$2" >/dev/null 2>&1; }
i=0; until ping_ a 10.9.0.2 && ping_ a 10.9.0.254; do i=$((i+1)); [ $i -lt 20 ]; done
check() { # name, wanted for a to b, a to the router, b to the router
	for p in "a 10.9.0.2 $2" "a 10.9.0.254 $3" "b 10.9.0.254 $4"; do
		set -- "$1" $p
		ip -n a neigh flush all; ip -n b neigh flush all; ip neigh flush all
		if ping_ $2 $3; then got=yes; else got=no; fi
		[ $got = $4 ] || echo "BAD $1: $2 to $3 passes=$got, want $4"
	done
}
`)
	for _, c := range []struct {
		name, want string
		acls       []macACLEntry
	}{
		{"deny", "no no yes", []macACLEntry{gone, list("va", "deny", macA)}},
		{"deny another", "yes yes yes", []macACLEntry{list("va", "deny", macB)}},
		{"allow", "yes yes yes", []macACLEntry{list("va", "allow", macA)}},
		{"allow another", "no no yes", []macACLEntry{list("va", "allow", macB)}},
		{"two ports", "no yes no", []macACLEntry{list("va", "allow", macA), list("vb", "deny", macB)}},
	} {
		rules, _ := macACLRules(c.acls, ports, exists)
		fmt.Fprintf(&script, "nft -f - <<'EOF'\n%sEOF\ncheck '%s' %s\n", rules, c.name, c.want)
	}
	script.WriteString("nft delete table netdev netgrip_acl\ncheck 'no table' yes yes yes\necho DONE\n")

	cmd := exec.Command("unshare", "-Urnm", "sh", "-c", script.String())
	cmd.WaitDelay = time.Second
	out, err := cmd.CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "DONE" {
		t.Errorf("%v\n%s", err, out)
	}
}
