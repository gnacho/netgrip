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
	configDir := statefulUCI(t, map[string]string{"wireless": "package 'wireless'\n\nconfig wifi-iface 'default_radio0'\n"})
	all := printableASCII()
	for _, tc := range []struct{ name, option, value string }{
		{"key, first characters", "key", all[:63]},
		{"key, last characters", "key", all[len(all)-63:]},
		{"key, 64 hex digits", "key", strings.Repeat("0123456789abcdef", 4)},
		{"ssid, first characters", "ssid", all[:32]},
		{"ssid, middle characters", "ssid", all[32:64]},
		{"ssid, last characters", "ssid", all[len(all)-32:]},
		{"ssid, not ASCII", "ssid", "Café; `niño` 日本"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := Apply([]Op{
				{Kind: "uci_set", Args: []string{"wireless.default_radio0." + tc.option, tc.value}},
				{Kind: "uci_commit", Args: []string{"wireless"}},
			}, nil); err != nil {
				t.Fatalf("a valid value was refused: %v", err)
			}
			want := "\toption " + tc.option + " '" + tc.value + "'"
			if got := readFakeConfig(t, configDir, "wireless"); !strings.Contains(got, want) {
				t.Fatalf("the value did not arrive as it was written, want %q in:\n%s", want, got)
			}
		})
	}
	if err := Validate(Op{Kind: "uci_set", Args: []string{"wireless.@wifi-iface[0].key", "pass;`word"}}); err != nil {
		t.Fatalf("an anonymous section must work like a named one: %v", err)
	}
}

func TestOtherUCIValuesStayStrict(t *testing.T) {
	for _, tc := range []struct{ kind, key, chars string }{
		{"uci_set", "wireless.default_radio0.key", "\n\r"},
		{"uci_set", "wireless.default_radio0.ssid", "\n\r"},
		{"uci_set", "wireless.default_radio0.device", ";`\n\r"},
		{"uci_set", "wireless.default_radio0.key1", ";`\n\r"},
		{"uci_set", "wireless.default_radio0.wpa_ssid", ";`\n\r"},
		// Two parts name a section, not an option.
		{"uci_set", "wireless.key", ";`\n\r"},
		{"uci_set", "wireless.ssid", ";`\n\r"},
		{"uci_set", "network.lan.key", ";`\n\r"},
		{"uci_set", "travelmate.ng_cafe.ssid", ";`\n\r"},
		// The exception is the wireless config and nothing that looks like it.
		{"uci_set", "my_wireless.default_radio0.key", ";`\n\r"},
		{"uci_set", "network.wireless.default_radio0.key", ";`\n\r"},
		{"uci_set", "wireless.default_radio0.extra.ssid", ";`\n\r"},
		// Option names are case sensitive.
		{"uci_set", "wireless.default_radio0.KEY", ";`\n\r"},
		{"uci_set", "wireless.default_radio0.Ssid", ";`\n\r"},
		{"uci_add_list", "wireless.default_radio0.key", ";`\n\r"},
		{"uci_del_list", "wireless.default_radio0.ssid", ";`\n\r"},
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
