package modules

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestRedactUCIStatementHidesSecrets(t *testing.T) {
	const hex64 = "00112233445566778899aabbccddeeff00112233445566778899aabbccddeeff"
	for _, line := range []string{
		// By name.
		"\toption key 'x'", "\toption key1 'x'", "\toption sae_password 'x'", "\toption password 'x'",
		"\toption auth_secret 'x'", "\toption private_key 'x'", "\toption preshared_key 'x'",
		"\toption priv_key_pwd 'x'", "\toption community 'x'", "\toption wps_pin '12345670'", "\toption pincode '1234'",
		"\toption passgroup 'x'",
		"\tlist r0kh 'aa:bb:cc:dd:ee:ff,ap,x'", "\toption param_opt 'x'", "\toption password 'it'\\''s'",
		"\toption password unquoted",
		// By the shape of the value.
		"\toption other '" + hex64 + "'",
		"\toption other '6b1f0c3e-5a52-4d0e-9d4e-0123456789ab'",
		"\toption other 'aB3dE5gH7jK9mN1pQ3sT5uV7wX9yZ1aB3cD5eF7gH9i='",
		"\toption other '/B3dE5gH7jK9mN1pQ3sT5uV7wX9yZ1aB3cD5eF7gH9i='",
		"\toption other 'Bearer aB3dE5gH7jK9mN1pQ3sT5'",
		"\toption update_url 'https://user:x@ddns.example.org/update'",
		"\toption other '-u https://user:x@ddns.example.org/update'",
		"\toption proxy 'user:x@proxy.example.org:3128'",
		"\toption other '-----BEGIN PRIVATE KEY-----'",
		// Pieces of a value of several lines.
		"MIIEvQIBADANBgkqhkiG9w0BAQEFAASC", "x'", "\toption cert 'x",
	} {
		got := redactUCIStatement(line, hiddenChanged)
		if !strings.Contains(got, hiddenChanged) {
			t.Errorf("%q came out as %q, want it hidden", line, got)
			continue
		}
		if m := reUCIValueLine.FindStringSubmatch(line); m != nil && got != m[1]+"'"+hiddenChanged+"'" {
			t.Errorf("%q came out as %q, want only the option name", line, got)
		}
		// A gateway redacts again what a member already did.
		if again := redactUCIStatement(got, hiddenChanged); again != got {
			t.Errorf("a second pass turned %q into %q", got, again)
		}
	}
}

func TestRedactUCIStatementKeepsTheRest(t *testing.T) {
	for _, line := range []string{
		"", "package network", "config interface 'lan'", "config rule",
		"\toption ssid 'home'", "\toption encryption 'psk2+ccmp'", "\toption channel '36'", "\toption ipaddr '192.168.1.1'",
		"\toption path 'platform/soc/1e140000.pcie/pci0000:00/0000:00:00.0/0000:01:00.0'",
		"\toption path '1e140000.pcie/pci0000:00/0000:00:00.0'",
		"\toption timezone 'CET-1CEST,M3.5.0,M10.5.0/3'", "\toption zonename 'America/Argentina/Buenos_Aires'",
		"\toption macaddr 'aa:bb:cc:dd:ee:ff'", "\toption ula_prefix 'fd12:3456:789a::/48'",
		"\toption dhcp_default_duid '000400112233445566778899aabbccddeeff'",
		"\toption public_key 'aB3dE5gH7jK9mN1pQ3sT5uV7wX9yZ1aB3cD5eF7gH9i='",
		"\toption PasswordAuth 'off'", "\toption RootPasswordAuth 'on'",
		"\toption name 'Allow-DHCP-Renew'", "\toption name 'Allow-ICMPv6-Forward'", "\toption name 'Galaxy-Tab-S9-FE-Office'",
		"\toption ssid 'Example-A1B2-5G-Guests'", "\toption hostname 'Router-Office-AX3000-Main'",
		"\toption description 'Pixel-8-Pro-Office-2024'",
		"\toption path '/dev/serial/by-id/usb-Example_Modem1_AbCdEf1hIjKlMnOp-if00'", "\toption username 'user@isp.example'",
		"\tlist server '/example.org/192.168.1.2#5353'", "\tlist dhcp_option '6,192.168.1.2'",
		"\toption cert '/etc/uhttpd.crt'", "\toption update_url 'https://ddns.example.org/update?host=a'",
		"\toption description 'it'\\''s fine'",
	} {
		if got := redactUCIStatement(line, hiddenChanged); got != line {
			t.Errorf("%q came out as %q, want it as is", line, got)
		}
	}
}

// The address says which provider it is, so it stays up to the host.
func TestRedactUCIStatementHidesWhatFollowsTheHost(t *testing.T) {
	const token = "AbCdEf1hIjKlMnOpQrStUvWx"
	for value, want := range map[string]string{
		"https://sync.example.org/u/" + token + "/":                       "https://sync.example.org/(hidden)",
		"https://ddns.example.org/update?host=a&hash=" + token:            "https://ddns.example.org/(hidden)",
		"https://ddns.example.org/update?" + token + "9z==":               "https://ddns.example.org/(hidden)",
		"https://ddns.example.org:8443?host=a&token=x":                    "https://ddns.example.org:8443/(hidden)",
		"https://ddns.example.org/Ab/" + token + "/cD":                    "https://ddns.example.org/(hidden)",
		"https://" + token + "/update":                                    "(hidden)",
		"https://user:x/y@ddns.example.org/" + token:                      "(hidden)",
		"-u https://ddns.example.org/" + token:                            "(hidden)",
		"https://ddns.example.org/update?host=a":                          "https://ddns.example.org/update?host=a",
		"https://ddns.example.org/nic/update?hostname=[DOMAIN]&myip=[IP]": "https://ddns.example.org/nic/update?hostname=[DOMAIN]&myip=[IP]",
	} {
		line := "\toption update_url '" + value + "'"
		got := redactUCIStatement(line, hiddenValue)
		if got != "\toption update_url '"+want+"'" {
			t.Errorf("%q came out as %q, want the value %q", line, got, want)
		}
		if again := redactUCIStatement(got, hiddenValue); again != got {
			t.Errorf("a second pass turned %q into %q", got, again)
		}
	}
	// By name, nothing of the value stays.
	if got := redactUCIStatement("\toption password 'https://example.org/x'", hiddenValue); got != "\toption password '(hidden)'" {
		t.Errorf("password = %q", got)
	}
}

func TestRedactConfigDiffs(t *testing.T) {
	const (
		radio = "package wireless\n\nconfig wifi-device 'radio0'\n\toption channel '36'\n\n"
		guest = "config wifi-iface 'guest'\n\toption key 'samekey'\n\n"
		pem   = "\toption ca 'line one\n\toption ssid '\\''inner\nline three'\n"
	)
	in := []ConfigDiff{{
		Config: "wireless",
		Before: radio + "config wifi-iface 'main'\n\toption key 'oldkey'\n" + pem + "\n" + guest,
		After:  radio + "config wifi-iface 'extra'\n\toption key 'samekey'\n\nconfig wifi-iface 'main'\n\toption key 'newkey'\n" + pem + "\n" + guest,
	}}
	original := slices.Clone(in)
	want := []ConfigDiff{{
		Config: "wireless",
		Before: radio + "config wifi-iface 'main'\n\toption key '(hidden)'\n\toption ca '(hidden)'\n\nconfig wifi-iface 'guest'\n\toption key '(hidden)'\n\n",
		After: radio + "config wifi-iface 'extra'\n\toption key '(hidden, changed)'\n\n" +
			"config wifi-iface 'main'\n\toption key '(hidden, changed)'\n\toption ca '(hidden)'\n\nconfig wifi-iface 'guest'\n\toption key '(hidden)'\n\n",
	}}
	if got := RedactConfigDiffs(in); !slices.Equal(got, want) {
		t.Fatalf("got  %+v\nwant %+v", got, want)
	}
	if !slices.Equal(in, original) {
		t.Fatal("the input was changed")
	}
	if RedactConfigDiffs(nil) != nil {
		t.Fatal("no diffs must stay null in the reply")
	}
	plain := []ConfigDiff{{Config: "firewall", Before: driftFirewall, After: driftExport(driftFirewall, driftTelnet)}}
	if got := RedactConfigDiffs(plain); !slices.Equal(got, plain) {
		t.Fatalf("an export without secrets changed: %+v", got)
	}
}

// Hiding happens on the way out: the copy on disk is what a restore imports.
func TestRedactingLeavesTheSnapshotAlone(t *testing.T) {
	const old = "package wireless\n\nconfig wifi-iface 'main'\n\toption key 'oldkey'\n"
	writeDriftBaseline(t, map[string]string{"wireless": old})
	fakeUCIExport(t, map[string]string{"wireless": strings.Replace(old, "oldkey", "newkey", 1)})

	probe := ProbeDrift()
	want := withSection("config wifi-iface 'main'", append(added("\toption key '(hidden, changed)'"), removed("\toption key '(hidden)'")...))
	if got := probe.Redacted(); got.Changes != 2 || len(got.Configs) != 1 || !slices.Equal(got.Configs[0].Lines, want) {
		t.Fatalf("redacted = %+v, want %+v", got, want)
	}
	if text := probe.Configs[0].Lines[0].Text; text != "\toption key 'newkey'" {
		t.Fatalf("the probe itself was changed: %q", text)
	}
	data, err := os.ReadFile(filepath.Join(snapshotDir, "20261221-130000", "wireless.uci"))
	if err != nil || string(data) != old {
		t.Fatalf("snapshot = %q, %v", data, err)
	}
}
