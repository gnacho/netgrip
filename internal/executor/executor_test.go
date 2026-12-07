package executor

import "encoding/json"

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestOpkgListsMissingDir(t *testing.T) {
	t.Run("empty dir means missing", func(t *testing.T) {
		dir := t.TempDir()
		if !opkgListsMissingDir(dir) {
			t.Fatalf("empty dir %q should report lists missing", dir)
		}
	})

	t.Run("dir with an index means present", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "openwrt_core"), []byte("sig\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if opkgListsMissingDir(dir) {
			t.Fatalf("dir %q with an index should report lists present", dir)
		}
	})

	t.Run("missing dir means missing", func(t *testing.T) {
		if !opkgListsMissingDir(filepath.Join(t.TempDir(), "does-not-exist")) {
			t.Fatal("nonexistent dir should report lists missing")
		}
	})
}

func TestValidatePkgAdd(t *testing.T) {
	if err := Validate(Op{Kind: "pkg_add", Args: []string{"curl"}}); err != nil {
		t.Fatalf("valid pkg_add rejected: %v", err)
	}
	if err := Validate(Op{Kind: "pkg_add", Args: nil}); err == nil {
		t.Fatal("pkg_add without packages should be rejected")
	}
	if err := Validate(Op{Kind: "pkg_add", Args: []string{"curl; rm -rf /"}}); err == nil {
		t.Fatal("pkg_add with invalid package name should be rejected")
	}
}

func TestOpUnmarshalObjectArgs(t *testing.T) {
	// uci_set with the NetPulse object form (config/section/option/value).
	var op Op
	if err := json.Unmarshal([]byte(`{"kind":"uci_set","args":{"config":"network","section":"lan","option":"ipaddr","value":"192.168.2.1"}}`), &op); err != nil {
		t.Fatal(err)
	}
	if op.Kind != "uci_set" || len(op.Args) != 2 || op.Args[0] != "network.lan.ipaddr" || op.Args[1] != "192.168.2.1" {
		t.Fatalf("got %+v", op)
	}

	// uci_commit object form.
	if err := json.Unmarshal([]byte(`{"kind":"uci_commit","args":{"config":"wireless"}}`), &op); err != nil {
		t.Fatal(err)
	}
	if len(op.Args) != 1 || op.Args[0] != "wireless" {
		t.Fatalf("uci_commit got %+v", op)
	}

	// service object form.
	if err := json.Unmarshal([]byte(`{"kind":"service","args":{"service":"dnsmasq","action":"restart"}}`), &op); err != nil {
		t.Fatal(err)
	}
	if len(op.Args) != 2 || op.Args[0] != "dnsmasq" || op.Args[1] != "restart" {
		t.Fatalf("service got %+v", op)
	}

	// Positional array form still works.
	if err := json.Unmarshal([]byte(`{"kind":"uci_set","args":["wireless.default_radio0.ssid","Test"]}`), &op); err != nil {
		t.Fatal(err)
	}
	if len(op.Args) != 2 || op.Args[0] != "wireless.default_radio0.ssid" {
		t.Fatalf("array got %+v", op)
	}
}

// fakeUCI puts a stub `uci` on PATH that always answers with the given body.
func fakeUCI(t *testing.T, body string) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "uci")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestUCIDeleteAbsentEntryIsNoOp(t *testing.T) {
	fakeUCI(t, "echo 'uci: Entry not found' >&2; exit 1\n")
	if err := Run(Op{Kind: "uci_delete", Args: []string{"wireless.default_radio0.hidden"}}); err != nil {
		t.Fatalf("deleting an absent entry should be a no-op, got %v", err)
	}
}

func TestUCIDeleteOtherErrorStillFails(t *testing.T) {
	fakeUCI(t, "echo 'uci: I/O error' >&2; exit 1\n")
	if err := Run(Op{Kind: "uci_delete", Args: []string{"wireless.default_radio0.hidden"}}); err == nil {
		t.Fatal("a delete failure other than 'Entry not found' must be reported")
	}
}

func TestDecodeOpArgsMQTTConfigure(t *testing.T) {
	raw := json.RawMessage(`{"enabled":"1","host":"10.0.0.10","port":"1883","user":"u","pass":"p","nodeId":"rt3","interval":"60"}`)
	args, err := decodeOpArgs("mqtt.configure", raw)
	if err != nil {
		t.Fatalf("decodeOpArgs: %v", err)
	}
	want := []string{"1", "10.0.0.10", "1883", "u", "p", "rt3", "60"}
	if len(args) != len(want) {
		t.Fatalf("args = %v, want %v", args, want)
	}
	for i := range want {
		if args[i] != want[i] {
			t.Fatalf("args[%d] = %q, want %q", i, args[i], want[i])
		}
	}
}

func TestDecodeOpArgsMQTTConfigureTLS(t *testing.T) {
	raw := json.RawMessage(`{"enabled":"1","host":"broker.example","port":"8883","user":"u","pass":"p","nodeId":"rt3","interval":"60","tls":"1","tlsInsecure":"true"}`)
	args, err := decodeOpArgs("mqtt.configure", raw)
	if err != nil {
		t.Fatalf("decodeOpArgs: %v", err)
	}
	want := []string{"1", "broker.example", "8883", "u", "p", "rt3", "60", "1", "true"}
	if len(args) != len(want) {
		t.Fatalf("args = %v, want %v", args, want)
	}
	for i := range want {
		if args[i] != want[i] {
			t.Fatalf("args[%d] = %q, want %q", i, args[i], want[i])
		}
	}

	// Without the tls key the shape stays at the original seven args.
	raw = json.RawMessage(`{"enabled":"1","host":"broker.example","port":"1883","user":"","pass":"","nodeId":"rt3","interval":"60","tls":""}`)
	args, err = decodeOpArgs("mqtt.configure", raw)
	if err != nil {
		t.Fatalf("decodeOpArgs: %v", err)
	}
	if len(args) != 7 {
		t.Fatalf("args = %v, want 7 without tls", args)
	}
}

// A command that never returns must cost its deadline, not the request that
// triggered it (#1046).
func TestRunEnforcesDeadline(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "uci"), []byte("#!/bin/sh\nexec sleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))

	old, had := kindDeadlines["uci_commit"]
	kindDeadlines["uci_commit"] = 200 * time.Millisecond
	t.Cleanup(func() {
		if had {
			kindDeadlines["uci_commit"] = old
			return
		}
		delete(kindDeadlines, "uci_commit")
	})

	start := time.Now()
	err := Run(Op{Kind: "uci_commit", Args: []string{"network"}})
	if err == nil {
		t.Fatal("a hung command must return an error")
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("Run took %s, the deadline did not cut the child", elapsed)
	}
}
