package modules

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func useTempApk(t *testing.T) (keysDir, worldPath string) {
	t.Helper()
	dir := t.TempDir()
	keysDir = filepath.Join(dir, "keys")
	worldPath = filepath.Join(dir, "world")
	if err := os.MkdirAll(keysDir, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		apkKeysDir = "/etc/apk/keys"
		apkWorldPath = "/etc/apk/world"
	})
	apkKeysDir, apkWorldPath = keysDir, worldPath
	return keysDir, worldPath
}

func TestParseApkWorld(t *testing.T) {
	got := parseApkWorld(`# comment
alpine-baselayout

netgrip=0.88.0-r1
busybox@netgrip
!oldpkg
dnsmasq@local=2.90-r1
`)
	if len(got) != 5 {
		t.Fatalf("entries = %d, want 5: %+v", len(got), got)
	}
	byName := map[string]ApkWorldEntry{}
	for _, e := range got {
		byName[e.Name] = e
	}
	if e := byName["netgrip"]; !e.Pinned || e.Version != "0.88.0-r1" {
		t.Errorf("netgrip = %+v, want pinned 0.88.0-r1", e)
	}
	if e := byName["busybox"]; e.Pinned || e.Tag != "netgrip" {
		t.Errorf("busybox = %+v, want unpinned from tag netgrip", e)
	}
	if e := byName["oldpkg"]; e.Pinned {
		t.Errorf("oldpkg = %+v, a ! entry is not a pin", e)
	}
	if e := byName["dnsmasq"]; !e.Pinned || e.Tag != "local" || e.Version != "2.90-r1" {
		t.Errorf("dnsmasq = %+v, want tag local pinned 2.90-r1", e)
	}
	if _, ok := byName["alpine-baselayout"]; !ok {
		t.Error("plain entry missing")
	}
}

func TestProbeApkTrustReadsKeysAndWorld(t *testing.T) {
	keysDir, worldPath := useTempApk(t)
	ec := "-----BEGIN PUBLIC KEY-----\nMFkwEwYHKoZIzj0CAQYIKoZIzj0DAQcDQgAE\n-----END PUBLIC KEY-----\n"
	rsa := "-----BEGIN RSA PUBLIC KEY-----\nMIIBCgKCAQEA\n-----END RSA PUBLIC KEY-----\n"
	if err := os.WriteFile(filepath.Join(keysDir, "b.pem"), []byte(rsa), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(keysDir, "a.pem"), []byte(ec), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(worldPath, []byte("netgrip=1.0-r1\nbusybox\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	probe := ProbeApkTrust()
	if !probe.Applicable {
		t.Fatal("applicable must be true when the keys dir exists")
	}
	if len(probe.Keys) != 2 || probe.Keys[0].File != "a.pem" || probe.Keys[0].Type != "PUBLIC KEY" {
		t.Fatalf("keys = %+v, want a.pem first with its PEM type", probe.Keys)
	}
	if probe.Keys[0].SHA256 == "" || probe.Keys[0].SHA256 == probe.Keys[1].SHA256 {
		t.Fatalf("fingerprints look wrong: %+v", probe.Keys)
	}
	if len(probe.World) != 2 || !probe.World[0].Pinned {
		t.Fatalf("world = %+v", probe.World)
	}
}

func TestProbeApkTrustWithoutApk(t *testing.T) {
	dir := t.TempDir()
	t.Cleanup(func() {
		apkKeysDir = "/etc/apk/keys"
		apkWorldPath = "/etc/apk/world"
	})
	apkKeysDir = filepath.Join(dir, "missing")
	apkWorldPath = filepath.Join(dir, "world")

	probe := ProbeApkTrust()
	if probe.Applicable {
		t.Fatal("applicable must be false without a keys dir (opkg releases)")
	}
	if probe.WorldError == "" {
		t.Fatal("a missing world must be reported, not hidden")
	}
}

func TestSetApkPinAndUnpin(t *testing.T) {
	_, worldPath := useTempApk(t)
	original := "netgrip@netgrip\nbusybox=1.36-r1\ndnsmasq\n"
	if err := os.WriteFile(worldPath, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, _, err := SetApkPin("netgrip", "0.89.0-r1"); err != nil {
		t.Fatalf("pin: %v", err)
	}
	raw, _ := os.ReadFile(worldPath)
	if !strings.Contains(string(raw), "netgrip@netgrip=0.89.0-r1") {
		t.Fatalf("pin did not keep the tag: %q", raw)
	}

	if _, _, err := SetApkPin("netgrip", ""); err != nil {
		t.Fatalf("unpin: %v", err)
	}
	raw, _ = os.ReadFile(worldPath)
	if !strings.Contains(string(raw), "netgrip@netgrip\n") {
		t.Fatalf("unpin did not restore the bare entry: %q", raw)
	}
	if !strings.Contains(string(raw), "busybox=1.36-r1") {
		t.Fatalf("unpin touched another entry: %q", raw)
	}

	before := string(raw)
	if _, _, err := SetApkPin("absent", "1.0"); err == nil {
		t.Fatal("pinning a package that is not in the world must fail")
	}
	after, _ := os.ReadFile(worldPath)
	if string(after) != before {
		t.Fatalf("a failed pin changed the world:\n%s", after)
	}
}

func TestSetApkPinRejectsBadInput(t *testing.T) {
	_, worldPath := useTempApk(t)
	if err := os.WriteFile(worldPath, []byte("netgrip\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, version string }{
		{"netgrip;reboot", ""},
		{"../etc/passwd", ""},
		{"netgrip", "1.0 && rm -rf /"},
		{"netgrip", "v1.0"},
	} {
		if _, _, err := SetApkPin(tc.name, tc.version); err == nil {
			t.Fatalf("accepted name=%q version=%q", tc.name, tc.version)
		}
	}
	raw, _ := os.ReadFile(worldPath)
	if string(raw) != "netgrip\n" {
		t.Fatalf("a rejected pin changed the world: %q", raw)
	}
}
