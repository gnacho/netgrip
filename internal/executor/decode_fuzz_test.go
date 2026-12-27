package executor

import (
	"encoding/json"
	"strings"
	"testing"
)

// The object form of `args` exists because NetPulse and the MCP bridge send
// {config,section,option,value} rather than a positional array. A value that
// is not a string goes through TrimSpace of its raw JSON and is accepted, so
// what reaches `uci set` was decided by that fallback and pinned nowhere
// (#1334). These tests are what pins it.

// TestANonStringValueBecomesItsJSONText states the conversion, including the
// cases where the answer is not what a sender would expect: a float keeps the
// text it was written with, and a nested value arrives as JSON.
func TestANonStringValueBecomesItsJSONText(t *testing.T) {
	for _, tc := range []struct {
		name  string
		args  string
		want  string
		valid bool
	}{
		{"a string is itself", `{"config":"network","section":"wan","option":"mtu","value":"1500"}`, "1500", true},
		{"an integer is its digits", `{"config":"network","section":"wan","option":"mtu","value":1500}`, "1500", true},
		{"a bool is true or false", `{"config":"network","section":"wan","option":"mtu","value":true}`, "true", true},
		// uci stores text, so a sender that writes 1.5e3 gets 1.5e3 in the
		// config rather than 1500. Worth knowing rather than discovering.
		{"a float keeps the text it was written with", `{"config":"network","section":"wan","option":"mtu","value":1.5e3}`, "1.5e3", true},
		// null decodes into a string as the empty one, so the option is set
		// to nothing rather than to the word null.
		{"null is empty", `{"config":"network","section":"wan","option":"mtu","value":null}`, "", true},
		{"a nested value arrives as JSON", `{"config":"network","section":"wan","option":"mtu","value":{"a":1}}`, `{"a":1}`, true},
		// And the one that matters: a value carrying a command separator is
		// decoded, then refused.
		{"a separator is decoded and then refused", `{"config":"network","section":"wan","option":"mtu","value":"1500;reboot"}`, "1500;reboot", false},
		{"a newline is refused too", `{"config":"network","section":"wan","option":"mtu","value":"1500\nreboot"}`, "1500\nreboot", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args, err := decodeOpArgs("uci_set", json.RawMessage(tc.args))
			if err != nil {
				t.Fatalf("decode: %v", err)
			}
			if len(args) != 2 {
				t.Fatalf("args = %q, want key and value", args)
			}
			if args[0] != "network.wan.mtu" {
				t.Fatalf("key = %q", args[0])
			}
			if args[1] != tc.want {
				t.Fatalf("value = %q, want %q", args[1], tc.want)
			}
			err = Validate(Op{Kind: "uci_set", Args: args})
			if tc.valid && err != nil {
				t.Fatalf("a usable value was rejected: %v", err)
			}
			if !tc.valid && err == nil {
				t.Fatal("a value carrying a command separator was accepted")
			}
		})
	}
}

// A key is stricter than a value: uciKeyFromObject takes strings only, so a
// number where a section name belongs produces a key that Validate refuses,
// rather than a key built out of raw JSON.
// A key is stricter than a value, and has to be: dropping a part that is not
// a string moved the rest one place up, so {network, 2, mtu} became
// "network.mtu" - a section named mtu, which Validate accepts and uci writes.
func TestANonStringKeyIsRefusedInsteadOfReshaped(t *testing.T) {
	for _, args := range []string{
		`{"config":"network","section":2,"option":"mtu","value":"1500"}`,
		`{"config":1,"section":"wan","option":"mtu","value":"1500"}`,
		`{"config":"network","section":"wan","option":["mtu"],"value":"1500"}`,
	} {
		decoded, err := decodeOpArgs("uci_set", json.RawMessage(args))
		if err == nil {
			t.Fatalf("%s decoded to %q instead of being refused", args, decoded)
		}
	}
	// uci_delete takes the same key, so it takes the same refusal.
	if _, err := decodeOpArgs("uci_delete", json.RawMessage(`{"config":"network","section":2,"option":"mtu"}`)); err == nil {
		t.Fatal("a numeric section was accepted on a delete")
	}
	// A key with no section at all is still legal: `uci_commit network`.
	if _, err := decodeOpArgs("uci_delete", json.RawMessage(`{"config":"network","section":"wan"}`)); err != nil {
		t.Fatalf("a well formed key was refused: %v", err)
	}
}

// badInArgument are the characters that make a command argument ambiguous.
// reBadChars rejects them in a value, and the fuzz target checks that nothing
// carrying one ever comes out of the decoder accepted. The key and the ssid of
// a wifi interface are the exception: only a line break is refused there.
const badInArgument = ";\n\r`"

// FuzzDecodeOpArgs feeds arbitrary JSON to the object and positional forms.
// The properties:
//
//   - decoding never panics, whatever the shape;
//   - an op that Validate accepts carries no character that would end its
//     argument early, so the decoder cannot smuggle one past the allowlist
//     through the object form;
//   - the object form is not a privileged path: re-encoding an accepted op's
//     args as the positional form decodes to the same thing.
func FuzzDecodeOpArgs(f *testing.F) {
	for _, kind := range []string{"uci_set", "uci_delete", "uci_commit", "service", "install", "mqtt.configure", "reboot"} {
		f.Add(kind, `{"config":"network","section":"wan","option":"mtu","value":1500}`)
		f.Add(kind, `["network.wan.mtu","1500"]`)
	}
	f.Add("uci_set", `{"config":"network","section":"@device[0]","option":"name","value":"wan.20"}`)
	f.Add("uci_set", `{"config":"network","section":"wan","option":"mtu","value":"1500;reboot"}`)
	f.Add("uci_set", `{"config":"wireless","section":"guest","option":"key","value":"pass;word"}`)
	f.Add("mqtt.configure", `{"enabled":true,"host":"h","port":1883,"user":"u","pass":"p","nodeId":"n","interval":60,"tls":true,"tlsInsecure":false}`)
	f.Add("service", `{"name":"dnsmasq","action":"restart"}`)
	f.Add("uci_commit", `{"config":"network"}`)
	f.Add("uci_set", `{"config":{"nested":[1,2]},"value":[1,2,3]}`)
	f.Add("", `null`)

	f.Fuzz(func(t *testing.T, kind, args string) {
		if !json.Valid([]byte(args)) {
			t.Skip()
		}
		decoded, err := decodeOpArgs(kind, json.RawMessage(args))
		if err != nil {
			return
		}
		op := Op{Kind: kind, Args: decoded}
		if Validate(op) != nil {
			return
		}
		for i, a := range decoded {
			bad := badInArgument
			if kind == "uci_set" && i == 1 && reWifiText.MatchString(decoded[0]) {
				bad = "\n\r"
			}
			if strings.ContainsAny(a, bad) {
				t.Fatalf("accepted op %q arg %d = %q carries one of %q", kind, i, a, bad)
			}
		}
		// The same args, written the way a positional sender would, must
		// decode to the same op: the object form takes no shortcut the
		// array form does not have.
		positional, err := json.Marshal(decoded)
		if err != nil {
			t.Fatalf("re-encoding %q failed: %v", decoded, err)
		}
		again, err := decodeOpArgs(kind, positional)
		if err != nil {
			t.Fatalf("the positional form of an accepted op was rejected: %v", err)
		}
		if len(again) != len(decoded) {
			t.Fatalf("positional round trip: %q became %q", decoded, again)
		}
		for i := range again {
			if again[i] != decoded[i] {
				t.Fatalf("positional round trip: %q became %q", decoded, again)
			}
		}
	})
}

// FuzzOpUnmarshalJSON covers the door the fuzz above does not: the whole op
// as it arrives on the wire, kind included.
func FuzzOpUnmarshalJSON(f *testing.F) {
	f.Add(`{"kind":"uci_set","args":{"config":"network","section":"wan","option":"mtu","value":1500}}`)
	f.Add(`{"kind":"uci_set","args":["network.wan.mtu","1500"]}`)
	f.Add(`{"kind":"reboot"}`)
	f.Add(`{"kind":"uci_set","args":"not a list"}`)
	f.Add(`{"args":{"config":"network"}}`)

	f.Fuzz(func(t *testing.T, body string) {
		var op Op
		if err := json.Unmarshal([]byte(body), &op); err != nil {
			return
		}
		if Validate(op) != nil {
			return
		}
		for i, a := range op.Args {
			if strings.ContainsAny(a, badInArgument) {
				t.Fatalf("accepted op %q arg %d = %q carries one of %q", op.Kind, i, a, badInArgument)
			}
		}
	})
}
