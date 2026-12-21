package modules

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestParseUCIChangeLine(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want UCIChange
		ok   bool
	}{
		{
			name: "set",
			in:   "network.lan.ipaddr='192.168.1.10'",
			want: UCIChange{Config: "network", Section: "lan", Option: "ipaddr", Action: "set", Staged: "192.168.1.10"},
			ok:   true,
		},
		{
			name: "delete",
			in:   "-network.lan.dns",
			want: UCIChange{Config: "network", Section: "lan", Option: "dns", Action: "delete"},
			ok:   true,
		},
		{
			name: "list add",
			in:   "network.lan.dns+='9.9.9.9'",
			want: UCIChange{Config: "network", Section: "lan", Option: "dns", Action: "add", Staged: "9.9.9.9"},
			ok:   true,
		},
		{
			name: "list remove",
			in:   "network.lan.dns-='9.9.9.9'",
			want: UCIChange{Config: "network", Section: "lan", Option: "dns", Action: "remove", Staged: "9.9.9.9"},
			ok:   true,
		},
		{
			name: "anonymous section",
			in:   "dhcp.@host[0].name='portatil'",
			want: UCIChange{Config: "dhcp", Section: "@host[0]", Option: "name", Action: "set", Staged: "portatil"},
			ok:   true,
		},
		{
			name: "pending section without option",
			in:   "network.wwan2=interface",
			want: UCIChange{Config: "network", Section: "wwan2", Action: "set", Staged: "interface"},
			ok:   true,
		},
		{
			name: "quoted value with a dot keeps the option intact",
			in:   "dhcp.lan.domain='casa.local'",
			want: UCIChange{Config: "dhcp", Section: "lan", Option: "domain", Action: "set", Staged: "casa.local"},
			ok:   true,
		},
		{name: "blank", in: "   ", ok: false},
		{name: "uci warning", in: "uci: Entry not found", ok: false},
		{name: "no dot", in: "garbage", ok: false},
		{name: "empty section", in: "network..ipaddr='x'", ok: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := parseUCIChangeLine(tc.in)
			if ok != tc.ok {
				t.Fatalf("ok = %v, want %v (got %+v)", ok, tc.ok, got)
			}
			if ok && got != tc.want {
				t.Errorf("change = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestProbeUCIChangesResolvesCurrentAndSkipsLists(t *testing.T) {
	var lookups []string
	SetUciExecForTest(t, func(args ...string) ([]byte, error) {
		if len(args) == 1 && args[0] == "changes" {
			return []byte(strings.Join([]string{
				"network.lan.ipaddr='192.168.1.10'",
				"-network.lan.dns",
				"network.lan.dns+='9.9.9.9'",
				"dhcp.@host[0].name='portatil'",
				"",
			}, "\n")), nil
		}
		if len(args) == 3 && args[0] == "-q" && args[1] == "get" {
			lookups = append(lookups, args[2])
			switch args[2] {
			case "network.lan.ipaddr":
				return []byte("192.168.1.1\n"), nil
			case "network.lan.dns":
				return []byte("1.1.1.1\n"), nil
			}
			return nil, errors.New("uci: Entry not found")
		}
		return nil, errors.New("unexpected uci call: " + strings.Join(args, " "))
	})

	probe := ProbeUCIChanges()
	if probe.ReadError != "" {
		t.Fatalf("ReadError = %q, want empty", probe.ReadError)
	}
	if len(probe.Changes) != 4 {
		t.Fatalf("changes = %d, want 4: %+v", len(probe.Changes), probe.Changes)
	}
	// Lists are not looked up for their current *value*: uci get would
	// return one element and lie. The 4th call is fillSectionTypes
	// resolving "network.lan" once (cached across every lan.* change,
	// including the list ones, which the section-type pass does not skip).
	if len(lookups) != 4 {
		t.Fatalf("lookups = %v, want 4 (ipaddr, dns delete, host name, network.lan section type)", lookups)
	}
	byOption := map[string]UCIChange{}
	for _, c := range probe.Changes {
		byOption[c.Action+"/"+c.Option] = c
	}
	if got := byOption["set/ipaddr"].Current; got != "192.168.1.1" {
		t.Errorf("ipaddr Current = %q, want 192.168.1.1", got)
	}
	if got := byOption["delete/dns"].Current; got != "1.1.1.1" {
		t.Errorf("dns Current = %q, want 1.1.1.1", got)
	}
	if got := byOption["add/dns"].Current; got != "" {
		t.Errorf("list add Current = %q, want empty", got)
	}
	if got := byOption["set/name"].Current; got != "" {
		t.Errorf("new option Current = %q, want empty", got)
	}
	if len(probe.Configs) != 2 || probe.Configs[0] != "dhcp" || probe.Configs[1] != "network" {
		t.Errorf("configs = %v, want [dhcp network]", probe.Configs)
	}
}

func TestProbeUCIChangesResolvesSectionType(t *testing.T) {
	var getCalls []string
	SetUciExecForTest(t, func(args ...string) ([]byte, error) {
		if len(args) == 1 && args[0] == "changes" {
			return []byte(strings.Join([]string{
				"network.lan.ipaddr='192.168.1.10'",   // existing named section: needs a lookup
				"network.lan.netmask='255.255.255.0'", // same section: should reuse the cached lookup
				"network.wwan2=interface",             // new named section: type comes from Staged
				"dhcp.@host[0].name='portatil'",       // anonymous section: type comes from the name
				"",
			}, "\n")), nil
		}
		if len(args) == 3 && args[0] == "-q" && args[1] == "get" {
			getCalls = append(getCalls, args[2])
			switch args[2] {
			case "network.lan.ipaddr", "network.lan.netmask":
				return []byte("x\n"), nil
			case "network.lan":
				return []byte("interface\n"), nil
			}
			return nil, errors.New("uci: Entry not found")
		}
		return nil, errors.New("unexpected uci call: " + strings.Join(args, " "))
	})

	probe := ProbeUCIChanges()
	byKey := map[string]UCIChange{}
	for _, c := range probe.Changes {
		byKey[c.Config+"."+c.Section+"."+c.Option] = c
	}

	if got := byKey["network.lan.ipaddr"].SectionType; got != "interface" {
		t.Errorf("lan.ipaddr SectionType = %q, want interface", got)
	}
	if got := byKey["network.lan.netmask"].SectionType; got != "interface" {
		t.Errorf("lan.netmask SectionType = %q, want interface", got)
	}
	if got := byKey["network.wwan2."].SectionType; got != "interface" {
		t.Errorf("wwan2 SectionType = %q, want interface (from Staged, no lookup)", got)
	}
	if got := byKey["dhcp.@host[0].name"].SectionType; got != "host" {
		t.Errorf("dhcp host SectionType = %q, want host (from the anonymous section name)", got)
	}

	sectionLookups := 0
	for _, g := range getCalls {
		if g == "network.lan" {
			sectionLookups++
		}
	}
	if sectionLookups != 1 {
		t.Errorf("network.lan section-type lookups = %d, want 1 (cached across ipaddr and netmask)", sectionLookups)
	}
}

func TestProbeUCIChangesEmpty(t *testing.T) {
	SetUciExecForTest(t, func(args ...string) ([]byte, error) {
		if len(args) == 1 && args[0] == "changes" {
			return []byte(""), nil
		}
		return nil, errors.New("unexpected uci call")
	})
	probe := ProbeUCIChanges()
	if probe.Changes == nil || len(probe.Changes) != 0 {
		t.Errorf("changes = %#v, want an empty slice", probe.Changes)
	}
	if probe.Configs == nil || len(probe.Configs) != 0 {
		t.Errorf("configs = %#v, want an empty slice", probe.Configs)
	}
	if probe.ReadError != "" {
		t.Errorf("ReadError = %q, want empty", probe.ReadError)
	}
}

func TestProbeUCIChangesReportsFailure(t *testing.T) {
	SetUciExecForTest(t, func(args ...string) ([]byte, error) {
		return nil, errors.New("uci: command not found")
	})
	probe := ProbeUCIChanges()
	if probe.ReadError == "" {
		t.Fatal("ReadError empty, want the uci failure text")
	}
	if len(probe.Changes) != 0 {
		t.Errorf("changes = %+v, want none on failure", probe.Changes)
	}
}

func TestProbeUCIChangesTruncates(t *testing.T) {
	lines := make([]string, 0, uciChangesLimit+5)
	for i := 0; i < uciChangesLimit+5; i++ {
		lines = append(lines, "network.lan.opt"+strings.Repeat("x", i%3)+"='x'")
	}
	SetUciExecForTest(t, func(args ...string) ([]byte, error) {
		return []byte(strings.Join(lines, "\n")), nil
	})
	probe := ProbeUCIChanges()
	if !probe.Truncated {
		t.Error("Truncated = false, want true past the limit")
	}
	if len(probe.Changes) != uciChangesLimit {
		t.Errorf("changes = %d, want %d", len(probe.Changes), uciChangesLimit)
	}
}

// The banner's job is to say that something is about to change, not what the
// credential is. Before #1397 both the staged passphrase and the committed one
// travelled to the browser and the dialog printed them side by side.
func TestProbeUCIChangesNeverSendsCredentials(t *testing.T) {
	var lookups []string
	SetUciExecForTest(t, func(args ...string) ([]byte, error) {
		if len(args) == 1 && args[0] == "changes" {
			return []byte(strings.Join([]string{
				"wireless.default_radio0.key='ClaveWifiNueva'",
				"network.wan.password='pppoe-nueva'",
				"network.wan.username='nacho@isp'",
				"wireguard.peer.public_key='cHVibGljCg=='",
				"",
			}, "\n")), nil
		}
		if len(args) == 3 && args[0] == "-q" && args[1] == "get" {
			lookups = append(lookups, args[2])
			switch args[2] {
			case "wireless.default_radio0.key":
				return []byte("ClaveWifiVieja\n"), nil
			case "network.wan.password":
				return []byte("pppoe-vieja\n"), nil
			case "network.wan.username":
				return []byte("viejo@isp\n"), nil
			}
			return nil, errors.New("uci: Entry not found")
		}
		return nil, errors.New("unexpected uci call: " + strings.Join(args, " "))
	})

	probe := ProbeUCIChanges()
	body, err := json.Marshal(probe)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, credential := range []string{"ClaveWifiNueva", "ClaveWifiVieja", "pppoe-nueva", "pppoe-vieja"} {
		if strings.Contains(string(body), credential) {
			t.Errorf("%q travels to the browser:\n%s", credential, body)
		}
	}
	byOption := map[string]UCIChange{}
	for _, c := range probe.Changes {
		byOption[c.Option] = c
	}
	// The change is still reported, which is the whole point of the banner.
	for _, option := range []string{"key", "password"} {
		c, ok := byOption[option]
		if !ok {
			t.Fatalf("%s is not reported at all", option)
		}
		if !c.Secret || c.Staged != "" || c.Current != "" {
			t.Errorf("%s = %+v, want secret with no values", option, c)
		}
	}
	// A credential is never even read, so there is nothing to throw away.
	for _, l := range lookups {
		if strings.HasSuffix(l, ".password") || strings.HasSuffix(l, ".key") {
			t.Errorf("uci get %s was run for a credential", l)
		}
	}
	// What is not a credential keeps its before and after: a PPPoE user name
	// is on the form in plain sight, and a public key is meant to be read.
	if got := byOption["username"]; got.Secret || got.Current != "viejo@isp" || got.Staged != "nacho@isp" {
		t.Errorf("username = %+v, want the pair in clear", got)
	}
	if got := byOption["public_key"]; got.Secret || got.Staged != "cHVibGljCg==" {
		t.Errorf("public_key = %+v, want staged in clear", got)
	}
}
