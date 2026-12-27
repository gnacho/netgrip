package executor

import (
	"strings"
	"testing"
)

// Every printable ASCII character is valid in a WPA passphrase.
func printableASCII() string {
	var b strings.Builder
	for c := byte(' '); c <= '~'; c++ {
		b.WriteByte(c)
	}
	return b.String()
}

func TestWifiKeyAndSSIDAcceptEveryPrintableCharacter(t *testing.T) {
	configDir := statefulUCI(t, map[string]string{
		"wireless": "package 'wireless'\n\nconfig wifi-iface 'default_radio0'\n",
		// The repeater writes the name of the upstream network to travelmate
		// as well, and that copy was refused where the station was accepted
		// (#1738): saving an uplink called "Caf; e" failed as a whole,
		// because Apply checks every op before running any of them.
		"travelmate": "package 'travelmate'\n\nconfig uplink 'default_radio0'\n",
	})
	all := printableASCII()
	for _, tc := range []struct{ name, config, option, value string }{
		{"key, first characters", "wireless", "key", all[:63]},
		{"key, last characters", "wireless", "key", all[len(all)-63:]},
		{"key, 64 hex digits", "wireless", "key", strings.Repeat("0123456789abcdef", 4)},
		{"ssid, first characters", "wireless", "ssid", all[:32]},
		{"ssid, middle characters", "wireless", "ssid", all[32:64]},
		{"ssid, last characters", "wireless", "ssid", all[len(all)-32:]},
		{"ssid, not ASCII", "wireless", "ssid", "Café; `niño` 日本"},
		{"uplink ssid, first characters", "travelmate", "ssid", all[:32]},
		{"uplink ssid, middle characters", "travelmate", "ssid", all[32:64]},
		{"uplink ssid, last characters", "travelmate", "ssid", all[len(all)-32:]},
		{"uplink ssid, not ASCII", "travelmate", "ssid", "Café; `niño` 日本"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := Apply([]Op{
				{Kind: "uci_set", Args: []string{tc.config + ".default_radio0." + tc.option, tc.value}},
				{Kind: "uci_commit", Args: []string{tc.config}},
			}, nil); err != nil {
				t.Fatalf("a valid value was refused: %v", err)
			}
			want := "\toption " + tc.option + " '" + tc.value + "'"
			if got := readFakeConfig(t, configDir, tc.config); !strings.Contains(got, want) {
				t.Fatalf("the value did not arrive as it was written, want %q in:\n%s", want, got)
			}
		})
	}
	if err := Validate(Op{Kind: "uci_set", Args: []string{"wireless.@wifi-iface[0].key", "pass;`word"}}); err != nil {
		t.Fatalf("an anonymous section must work like a named one: %v", err)
	}
}

// usteer keeps the names of the networks it steers in a list, so the same
// name arrives as an add_list and was refused there (#1738). There is no
// round trip through the config for this one: the fake uci implements the
// commands the executor uses and add_list is not one of them anywhere else.
// What the list gets written as was measured against the uci of an OpenWrt
// router instead, and is in the pull request.
func TestTheSteeredNetworkListAcceptsEveryPrintableCharacter(t *testing.T) {
	all := printableASCII()
	for _, kind := range []string{"uci_add_list", "uci_del_list"} {
		for _, value := range []string{
			all[:32], all[32:64], all[len(all)-32:], "Café; `niño` 日本",
		} {
			op := Op{Kind: kind, Args: []string{"usteer.@usteer[0].ssid_list", value}}
			if err := Validate(op); err != nil {
				t.Errorf("%s refused %q: %v", kind, value, err)
			}
		}
	}
	if err := Validate(Op{Kind: "uci_add_list", Args: []string{"usteer.main.ssid_list", "Caf; `e"}}); err != nil {
		t.Errorf("a named section must work like an indexed one: %v", err)
	}
}

func TestOtherUCIValuesStayStrict(t *testing.T) {
	for _, tc := range []struct{ kind, key, chars string }{
		{"uci_set", "wireless.default_radio0.key", "\n\r"},
		{"uci_set", "wireless.default_radio0.ssid", "\n\r"},
		{"uci_set", "travelmate.ng_cafe.ssid", "\n\r"},
		{"uci_add_list", "usteer.@usteer[0].ssid_list", "\n\r"},
		{"uci_del_list", "usteer.@usteer[0].ssid_list", "\n\r"},
		{"uci_set", "wireless.default_radio0.device", ";`\n\r"},
		{"uci_set", "wireless.default_radio0.key1", ";`\n\r"},
		{"uci_set", "wireless.default_radio0.wpa_ssid", ";`\n\r"},
		// Two parts name a section, not an option.
		{"uci_set", "wireless.key", ";`\n\r"},
		{"uci_set", "wireless.ssid", ";`\n\r"},
		{"uci_set", "network.lan.key", ";`\n\r"},
		// travelmate holds the name of the upstream network and nothing else
		// of it: the key it does not read stays strict, like any other option.
		{"uci_set", "travelmate.ng_cafe.key", ";`\n\r"},
		{"uci_set", "travelmate.global.trm_enabled", ";`\n\r"},
		{"uci_set", "travelmate.ssid", ";`\n\r"},
		{"uci_set", "travelmate.ng_cafe.extra.ssid", ";`\n\r"},
		{"uci_set", "travelmate.ng_cafe.Ssid", ";`\n\r"},
		// The exception is the wireless config and nothing that looks like it.
		{"uci_set", "my_wireless.default_radio0.key", ";`\n\r"},
		{"uci_set", "my_travelmate.ng_cafe.ssid", ";`\n\r"},
		{"uci_set", "network.wireless.default_radio0.key", ";`\n\r"},
		{"uci_set", "network.travelmate.ng_cafe.ssid", ";`\n\r"},
		{"uci_set", "wireless.default_radio0.extra.ssid", ";`\n\r"},
		// Option names are case sensitive.
		{"uci_set", "wireless.default_radio0.KEY", ";`\n\r"},
		{"uci_set", "wireless.default_radio0.Ssid", ";`\n\r"},
		// No option of wireless or travelmate is a list, and none of usteer's
		// other lists holds a network name.
		{"uci_add_list", "wireless.default_radio0.key", ";`\n\r"},
		{"uci_del_list", "wireless.default_radio0.ssid", ";`\n\r"},
		{"uci_add_list", "travelmate.ng_cafe.ssid", ";`\n\r"},
		{"uci_add_list", "usteer.@usteer[0].aggressiveness_mac_list", ";`\n\r"},
		{"uci_add_list", "usteer.@usteer[0].ssid", ";`\n\r"},
		{"uci_add_list", "usteer.ssid_list", ";`\n\r"},
		{"uci_add_list", "my_usteer.@usteer[0].ssid_list", ";`\n\r"},
		{"uci_add_list", "usteer.@usteer[0].extra.ssid_list", ";`\n\r"},
		{"uci_add_list", "usteer.@usteer[0].SSID_list", ";`\n\r"},
		// The list exception is about add_list and del_list: nothing writes
		// ssid_list with a plain set, which would replace the whole list.
		{"uci_set", "usteer.@usteer[0].ssid_list", ";`\n\r"},
	} {
		for _, c := range tc.chars {
			if err := Validate(Op{Kind: tc.kind, Args: []string{tc.key, "before" + string(c) + "after"}}); err == nil {
				t.Errorf("%s %s accepted %q", tc.kind, tc.key, c)
			}
		}
	}
	// No args at all is an error, not a crash.
	for _, kind := range []string{"uci_set", "uci_add_list", "uci_del_list"} {
		if err := Validate(Op{Kind: kind}); err == nil {
			t.Errorf("%s with no args accepted", kind)
		}
	}
}

func TestUCIErrorsNameTheOptionAndNotTheValue(t *testing.T) {
	statefulUCI(t, map[string]string{"wireless": "package 'wireless'\n"})
	const secret = "correct-horse"
	for _, kind := range []string{"uci_set", "uci_add_list", "uci_del_list"} {
		const key = "wireless.missing.key"
		for name, err := range map[string]error{
			"refused":    Validate(Op{Kind: kind, Args: []string{key, secret + "\n"}}),
			"uci failed": Run(Op{Kind: kind, Args: []string{key, secret}}),
		} {
			if err == nil {
				t.Fatalf("%s, %s: no error", kind, name)
			}
			if strings.Contains(err.Error(), secret) {
				t.Errorf("%s, %s: the error carries the value: %v", kind, name, err)
			}
			if !strings.Contains(err.Error(), key) {
				t.Errorf("%s, %s: the error does not name the option: %v", kind, name, err)
			}
		}
		for _, args := range [][]string{{"wireless.missing.key", secret, "extra"}, {"Not A Key", secret}} {
			err := Validate(Op{Kind: kind, Args: args})
			if err == nil || strings.Contains(err.Error(), secret) {
				t.Errorf("%s %d args: got %v", kind, len(args), err)
			}
		}
	}
}
