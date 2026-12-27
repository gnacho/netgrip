package modules

import (
	"errors"
	"strings"
	"testing"
)

// What hostapd takes as the key of a WPA network: a passphrase, or the raw
// PSK that `wpa_passphrase` prints and that another router's config holds.
// The panel used to refuse the PSK in its own editor (#1732) and to accept
// 64 characters that are not one in the repeater.
func TestValidWPAKey(t *testing.T) {
	hex64 := strings.Repeat("0123456789abcdef", 4)
	for _, tc := range []struct {
		name string
		key  string
		want bool
	}{
		{"eight characters", "12345678", true},
		{"seven characters", "1234567", false},
		{"63 characters", strings.Repeat("a", 63), true},
		{"64 characters that are not hex", strings.Repeat("a", 63) + "z", false},
		{"65 characters", strings.Repeat("a", 65), false},
		{"a raw psk", hex64, true},
		{"a raw psk in capitals", strings.ToUpper(hex64), true},
		{"a raw psk with one letter past f", strings.Repeat("0123456789abcdeg", 4), false},
		{"a raw psk with a space in it", hex64[:63] + " ", false},
		{"a passphrase with spaces around it", "  pass me  ", true},
		{"a passphrase of printable characters", "Caf; `niño` 日本", true},
		{"empty", "", false},
	} {
		if got := validWPAKey(tc.key); got != tc.want {
			t.Errorf("%s: validWPAKey(%q) = %v, want %v", tc.name, tc.key, got, tc.want)
		}
	}
}

// The editor writes the key it was given, and a 64 digit PSK is one it used
// to refuse outright.
func TestTheEditorTakesARawPSK(t *testing.T) {
	hex64 := strings.Repeat("0123456789abcdef", 4)
	ops, err := wifiEditOpsFor("default_radio0", WifiEdit{Section: "default_radio0", Key: hex64})
	if err != nil {
		t.Fatalf("a raw psk was refused: %v", err)
	}
	var written string
	for _, op := range ops {
		if op.Kind == "uci_set" && op.Args[0] == "wireless.default_radio0.key" {
			written = op.Args[1]
		}
	}
	if written != hex64 {
		t.Fatalf("the key written is %q, want the psk", written)
	}
	if _, err := wifiEditOpsFor("default_radio0", WifiEdit{
		Section: "default_radio0", Key: strings.Repeat("a", 63) + "z",
	}); !errors.Is(err, errWPAKey) {
		t.Fatalf("64 characters that are not hex gave %v, want the key error", err)
	}
}

// The repeater connects to somebody else's network, so its key is even more
// likely to be a raw PSK. It took any 64 characters, hex or not, and its
// message said 63 either way.
func TestTheRepeaterTakesARawPSKAndNothingThatLooksLikeOne(t *testing.T) {
	radios := []string{"radio0"}
	for _, tc := range []struct {
		name string
		key  string
		ok   bool
	}{
		{"a raw psk", strings.Repeat("0123456789abcdef", 4), true},
		{"64 characters that are not hex", strings.Repeat("a", 63) + "z", false},
		{"a passphrase", "guest-network", true},
		{"too short", "1234567", false},
	} {
		n := RepeaterNetwork{SSID: "Hotel_Guest", Radio: "radio0", Encryption: "psk2", Key: tc.key}
		err := n.check(radios)
		if tc.ok && err != nil {
			t.Errorf("%s: refused: %v", tc.name, err)
		}
		if !tc.ok && !errors.Is(err, errWPAKey) {
			t.Errorf("%s: got %v, want the key error", tc.name, err)
		}
	}
}

// The guest and IoT networks are psk2 too, and their check only had a floor,
// so a passphrase longer than hostapd takes was saved and left the radio
// unable to come up (#1732).
func TestTheGuestAndIoTNetworksUseTheSameKeyRule(t *testing.T) {
	hex64 := strings.Repeat("0123456789abcdef", 4)
	for _, tc := range []struct {
		name string
		key  string
		ok   bool
	}{
		{"a passphrase", "guest-network", true},
		{"a raw psk", hex64, true},
		{"too long for hostapd", strings.Repeat("a", 70), false},
		{"64 characters that are not hex", strings.Repeat("a", 63) + "z", false},
		{"too short", "1234567", false},
	} {
		// No guest network yet, so both go down the creating branch.
		SetUciExecForTest(t, func(...string) ([]byte, error) { return nil, errors.New("no uci here") })
		_, guestErr := guestOps(GuestConfig{Enabled: true, SSID: "Guests", Key: tc.key})
		_, iotErr := iotOps(IoTConfig{Enabled: true, SSID: "IoT", Key: tc.key, Band: "2g"})
		for what, err := range map[string]error{"guest": guestErr, "iot": iotErr} {
			if tc.ok && errors.Is(err, errWPAKey) {
				t.Errorf("%s: %s refused the key: %v", tc.name, what, err)
			}
			if !tc.ok && !errors.Is(err, errWPAKey) {
				t.Errorf("%s: %s gave %v, want the key error", tc.name, what, err)
			}
		}
	}
}

// A key made of spaces is a key. Deciding that from the trimmed value told
// the panel the network was open (#1732).
func TestAKeyOfSpacesStillCountsAsAKey(t *testing.T) {
	SetUciExecForTest(t, func(args ...string) ([]byte, error) {
		if args[len(args)-1] == "wireless.default_radio0.key" {
			return []byte("        \n"), nil
		}
		return nil, errors.New("not set")
	})
	if !wifiHasKey("default_radio0") {
		t.Error("a key of eight spaces was read as no key at all")
	}
}

// A key that begins or ends with a space is saved as typed - those are valid
// passphrase characters - and the panel showed it trimmed, so what the owner
// read back and passed on was not the key the clients need (#1732).
func TestTheKeyIsShownWithItsSpaces(t *testing.T) {
	for _, key := range []string{"  pass me  ", "pass me\t", " "} {
		SetUciExecForTest(t, func(args ...string) ([]byte, error) {
			if len(args) < 3 || args[1] != "get" || args[2] != "wireless.default_radio0.key" {
				t.Fatalf("uci ran with %v", args)
			}
			// What `uci get` prints: the value and a newline of its own.
			return []byte(key + "\n"), nil
		})
		if got := WifiKey("default_radio0"); got != key {
			t.Errorf("WifiKey = %q, want %q", got, key)
		}
	}
}

// And the newline uci adds is still not part of the key.
func TestTheKeyDoesNotCarryTheNewlineOfUCI(t *testing.T) {
	SetUciExecForTest(t, func(...string) ([]byte, error) { return []byte("plain-key\n"), nil })
	if got := WifiKey("default_radio0"); got != "plain-key" {
		t.Errorf("WifiKey = %q, want %q", got, "plain-key")
	}
}
