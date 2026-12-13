package ci

// The bench gate is shell, and shell is only correct against a real shell:
// these tests run ci/bench-check.sh with fake ssh-keyscan, ssh-keygen, ssh
// and ip on PATH, so every check is exercised end to end without a router
// and without any of them reaching the network.

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const (
	testFingerprint  = "SHA256:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	otherFingerprint = "SHA256:ZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZZ"
)

type benchOpts struct {
	// inventory is the inventory file body.
	inventory string
	// scannedFP is the fingerprint ssh-keygen reports for the scanned key.
	scannedFP string
	// board is what `ubus call system board | jsonfilter` prints, line by line.
	board []string
	// routeIface is the interface `ip route get` reports.
	routeIface string
	// sshExit is the exit code the fake ssh returns.
	sshExit int
}

type bench struct {
	t   *testing.T
	dir string
	bin string
	inv string
}

func newBench(t *testing.T, opts benchOpts) *bench {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	if err := os.Mkdir(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	writeTool := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+body), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	// ssh-keyscan prints one public key line; the key material does not
	// matter, the fingerprint the fake ssh-keygen prints is what the gate
	// compares.
	writeTool("ssh-keyscan", `printf '%s ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIFAKEKEY\n' "$*"`+"\n")

	// ssh-keygen drains stdin (so the pipeline does not die on SIGPIPE) and
	// prints the fingerprint the test controls.
	fp := strings.TrimPrefix(opts.scannedFP, "SHA256:")
	writeTool("ssh-keygen", "cat >/dev/null\n"+
		fmt.Sprintf("printf '256 SHA256:%s no comment (ED25519)\\n'\n", fp))

	// ssh records the options it was handed, so a test can prove the
	// throwaway known_hosts is in use, then prints the declared board.
	body := fmt.Sprintf("printf '%%s\\n' \"$@\" > %q\n", filepath.Join(dir, "ssh.args"))
	for _, line := range opts.board {
		body += fmt.Sprintf("printf '%%s\\n' %q\n", line)
	}
	body += fmt.Sprintf("exit %d\n", opts.sshExit)
	writeTool("ssh", body)

	writeTool("ip", fmt.Sprintf("printf '192.168.2.1 dev %s src 192.168.2.100 uid 1000\\n'\n", opts.routeIface))

	inv := filepath.Join(dir, "bench.conf")
	if err := os.WriteFile(inv, []byte(opts.inventory), 0o644); err != nil {
		t.Fatal(err)
	}
	return &bench{t: t, dir: dir, bin: bin, inv: inv}
}

func (b *bench) run(args ...string) (string, int) {
	b.t.Helper()
	script, err := filepath.Abs("bench-check.sh")
	if err != nil {
		b.t.Fatal(err)
	}
	cmd := exec.Command("sh", append([]string{script}, args...)...)
	cmd.Env = append(os.Environ(), "PATH="+b.bin+":/usr/bin:/bin")
	out, err := cmd.CombinedOutput()
	code := 0
	if exit, ok := err.(*exec.ExitError); ok {
		code = exit.ExitCode()
	} else if err != nil {
		b.t.Fatalf("run: %v", err)
	}
	return string(out), code
}

func TestBenchCheckIdentifiesMatchingDevice(t *testing.T) {
	b := newBench(t, benchOpts{
		inventory:  "lab|192.168.2.1|" + testFingerprint + "|SIM AX1800T|ramips/mt7621|eth1\n",
		scannedFP:  testFingerprint,
		board:      []string{"SIM AX1800T", "ramips/mt7621", "OpenWrt 25.12.5 r1"},
		routeIface: "eth1",
	})

	out, code := b.run("lab", "--inventory", b.inv)
	if code != 0 {
		t.Fatalf("exit = %d, want 0\n%s", code, out)
	}
	for _, want := range []string{
		"device=lab",
		"host=192.168.2.1",
		"iface=eth1",
		"hostkey=SHA256:AAAA",
		"model=SIM AX1800T",
		"target=ramips/mt7621",
		"bench=ok",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
}

func TestBenchCheckRefusesWrongHostKey(t *testing.T) {
	// The inventory expects one key, the device answers with another: a
	// different router having taken the address is exactly this case.
	b := newBench(t, benchOpts{
		inventory:  "lab|192.168.2.1|" + testFingerprint + "|||eth1\n",
		scannedFP:  otherFingerprint,
		routeIface: "eth1",
	})

	out, code := b.run("lab", "--inventory", b.inv)
	if code != 2 {
		t.Fatalf("exit = %d, want 2 (host key)\n%s", code, out)
	}
	if !strings.Contains(out, "host key") {
		t.Errorf("refusal should name the host key, got:\n%s", out)
	}
}

func TestBenchCheckRefusesWrongModel(t *testing.T) {
	b := newBench(t, benchOpts{
		inventory:  "lab|192.168.2.1|" + testFingerprint + "|SIM AX1800T|ramips/mt7621|\n",
		scannedFP:  testFingerprint,
		board:      []string{"Xiaomi Router AX3200", "mediatek/filogic", "OpenWrt 25.12.6"},
		routeIface: "eth1",
	})

	out, code := b.run("lab", "--inventory", b.inv)
	if code != 3 {
		t.Fatalf("exit = %d, want 3 (model)\n%s", code, out)
	}
	if !strings.Contains(out, "Xiaomi Router AX3200") || !strings.Contains(out, "SIM AX1800T") {
		t.Errorf("refusal should name both models, got:\n%s", out)
	}
}

func TestBenchCheckRefusesWrongRoute(t *testing.T) {
	b := newBench(t, benchOpts{
		inventory:  "lab|192.168.2.1|" + testFingerprint + "|||eth1\n",
		scannedFP:  testFingerprint,
		board:      []string{"whatever"},
		routeIface: "wlan0", // reached over the house network, not the bench link
	})

	out, code := b.run("lab", "--inventory", b.inv)
	if code != 4 {
		t.Fatalf("exit = %d, want 4 (route)\n%s", code, out)
	}
	if !strings.Contains(out, "wlan0") {
		t.Errorf("refusal should name the interface found, got:\n%s", out)
	}
}

func TestBenchCheckRefusesUnknownDevice(t *testing.T) {
	b := newBench(t, benchOpts{
		inventory:  "lab|192.168.2.1|" + testFingerprint + "|\n",
		scannedFP:  testFingerprint,
		routeIface: "eth1",
	})

	out, code := b.run("not-on-the-bench", "--inventory", b.inv)
	if code != 1 {
		t.Fatalf("exit = %d, want 1 (unknown device)\n%s", code, out)
	}
	if !strings.Contains(out, "not in") {
		t.Errorf("refusal should say it is not in the inventory, got:\n%s", out)
	}
}

func TestBenchCheckRefusesDuplicateRows(t *testing.T) {
	b := newBench(t, benchOpts{
		inventory: "lab|192.168.2.1|" + testFingerprint + "|\n" +
			"lab|192.168.2.9|" + testFingerprint + "|\n",
		scannedFP:  testFingerprint,
		routeIface: "eth1",
	})

	out, code := b.run("lab", "--inventory", b.inv)
	if code != 1 {
		t.Fatalf("exit = %d, want 1 (duplicate rows)\n%s", code, out)
	}
	if !strings.Contains(out, "appears 2 times") {
		t.Errorf("refusal should name the duplicate count, got:\n%s", out)
	}
}

func TestBenchCheckSkipsChecksWithEmptyFields(t *testing.T) {
	// Only the address and host key declared: model, target and interface are
	// checks the inventory chose not to make, not checks that failed.
	b := newBench(t, benchOpts{
		inventory:  "lab|192.168.2.1|" + testFingerprint + "|||\n",
		scannedFP:  testFingerprint,
		board:      []string{"anything at all", "whatever/target", "any release"},
		routeIface: "wlan9",
	})

	out, code := b.run("lab", "--inventory", b.inv)
	if code != 0 {
		t.Fatalf("exit = %d, want 0 with empty optional fields\n%s", code, out)
	}
}

func TestBenchCheckPinsTheVerifiedKeyForSSH(t *testing.T) {
	// The session must use the key that was just verified, not whatever is in
	// ~/.ssh/known_hosts: otherwise the model check could run against a
	// different host than the one the fingerprint check passed.
	b := newBench(t, benchOpts{
		inventory:  "lab|192.168.2.1|" + testFingerprint + "|||\n",
		scannedFP:  testFingerprint,
		board:      []string{"m"},
		routeIface: "eth1",
	})

	if _, code := b.run("lab", "--inventory", b.inv); code != 0 {
		t.Fatalf("exit = %d, want 0", code)
	}

	args, err := os.ReadFile(filepath.Join(b.dir, "ssh.args"))
	if err != nil {
		t.Fatal(err)
	}
	got := string(args)
	for _, want := range []string{"StrictHostKeyChecking=yes", "UserKnownHostsFile=", "BatchMode=yes"} {
		if !strings.Contains(got, want) {
			t.Errorf("ssh args missing %q:\n%s", want, got)
		}
	}
}

func TestBenchCheckFailsWhenSSHSessionFails(t *testing.T) {
	b := newBench(t, benchOpts{
		inventory:  "lab|192.168.2.1|" + testFingerprint + "|||\n",
		scannedFP:  testFingerprint,
		routeIface: "eth1",
		sshExit:    1, // unreachable, no auth, anything
	})

	out, code := b.run("lab", "--inventory", b.inv)
	if code != 1 {
		t.Fatalf("exit = %d, want 1 (ssh failed)\n%s", code, out)
	}
	if !strings.Contains(out, "could not read the system board") {
		t.Errorf("refusal should say the board could not be read, got:\n%s", out)
	}
}
