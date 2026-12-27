package modules

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeEasyrsa puts an easyrsa in PATH that runs script, and points the module
// at a temporary PKI. It returns the PKI directory.
func fakeEasyrsa(t *testing.T, script string) string {
	t.Helper()
	bin, dir := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "easyrsa"), []byte("#!/bin/sh\n"+script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	oldDir, oldPki := ovpnEasyrsaDir, ovpnPkiDir
	ovpnEasyrsaDir, ovpnPkiDir = dir, filepath.Join(dir, "pki")
	t.Cleanup(func() { ovpnEasyrsaDir, ovpnPkiDir = oldDir, oldPki })
	if err := os.Mkdir(ovpnPkiDir, 0o755); err != nil {
		t.Fatal(err)
	}
	return ovpnPkiDir
}

// easy-rsa gives a CRL 180 days unless told otherwise, and an expired CRL
// locks out every client. It has to last as long as the CA (#1582).
func TestEasyrsaCRLLastsAsLongAsTheCA(t *testing.T) {
	t.Setenv("EASYRSA_CRL_DAYS", "7")
	pki := fakeEasyrsa(t, `printf '%s|%s|%s' "$*" "$EASYRSA_PKI" "$EASYRSA_CRL_DAYS" > "$EASYRSA_PKI/call"`)
	if err := easyrsa("gen-crl"); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(pki, "call"))
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Join([]string{"--batch gen-crl", pki, "3650"}, "|")
	if string(got) != want {
		t.Fatalf("easyrsa ran with %q, want %q", got, want)
	}
}
