package modules

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// pinCertPaths points the panel pair at a temp dir and neutralises the UCI
// write an import ends with.
func pinPanelPair(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	oldCert, oldKey, oldEnable := certPath, keyPath, enableHTTPSForImport
	certPath = filepath.Join(dir, "cert.pem")
	keyPath = filepath.Join(dir, "key.pem")
	enableHTTPSForImport = func(string) error { return nil }
	t.Cleanup(func() {
		certPath, keyPath, enableHTTPSForImport = oldCert, oldKey, oldEnable
	})
	return dir
}

func TestCertInfoOfSelfSignedPair(t *testing.T) {
	pinPanelPair(t)
	certPEM, keyPEM, err := buildSelfSigned("router", []net.IP{net.ParseIP("192.0.2.1")}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(certPath, certPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyPath, keyPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	info := certInfo(certPath, keyPath, CertSourcePanel)
	if !info.Present || info.Error != "" {
		t.Fatalf("info = %+v", info)
	}
	if !info.SelfSigned {
		t.Fatalf("self-signed pair reported as CA-issued: %+v", info)
	}
	if info.Trusted {
		t.Fatalf("self-signed pair reported as trusted: %+v", info)
	}
	if info.TrustError == "" {
		t.Fatal("not trusted without a reason")
	}
	if len(info.IPs) != 1 || info.IPs[0] != "192.0.2.1" {
		t.Fatalf("IPs = %v", info.IPs)
	}
	if info.DaysLeft <= 0 {
		t.Fatalf("days left = %d", info.DaysLeft)
	}
	if len(info.Fingerprint) < 32 {
		t.Fatalf("fingerprint = %q", info.Fingerprint)
	}
}

func TestCertInfoMissingPair(t *testing.T) {
	pinPanelPair(t)
	info := certInfo(certPath, keyPath, CertSourcePanel)
	if info.Present || info.Error != "" {
		t.Fatalf("missing pair = %+v, want present=false and no error", info)
	}
}

func TestImportRejectsMismatchedKey(t *testing.T) {
	pinPanelPair(t)
	certPEM, _, err := buildSelfSigned("router", nil, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	_, otherKey, err := buildSelfSigned("router", nil, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ImportTLSCertificate(string(certPEM), string(otherKey)); err == nil {
		t.Fatal("a key from another pair was accepted")
	}
	if _, err := os.Stat(certPath); err == nil {
		t.Fatal("a rejected import wrote the certificate anyway")
	}
}

func TestImportRejectsGarbage(t *testing.T) {
	pinPanelPair(t)
	if _, err := ImportTLSCertificate("not a certificate", "not a key"); err == nil {
		t.Fatal("garbage was accepted")
	}
	if _, err := ImportTLSCertificate("", ""); err == nil {
		t.Fatal("empty input was accepted")
	}
}

func TestImportKeepsThePreviousPairAndExports(t *testing.T) {
	pinPanelPair(t)
	oldCert, oldKey, err := buildSelfSigned("router", nil, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ImportTLSCertificate(string(oldCert), string(oldKey)); err != nil {
		t.Fatalf("first import: %v", err)
	}
	newCert, newKey, err := buildSelfSigned("router", []net.IP{net.ParseIP("192.0.2.2")}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	info, err := ImportTLSCertificate(string(newCert), string(newKey))
	if err != nil {
		t.Fatalf("second import: %v", err)
	}
	if !info.Present || len(info.IPs) != 1 || info.IPs[0] != "192.0.2.2" {
		t.Fatalf("imported info = %+v", info)
	}
	backup, err := os.ReadFile(certPath + ".bak")
	if err != nil {
		t.Fatalf("previous certificate not kept: %v", err)
	}
	if !strings.Contains(string(backup), "BEGIN CERTIFICATE") {
		t.Fatalf("backup does not look like a certificate: %q", backup)
	}

	exportedCert, exportedKey, err := ExportTLSCertificate()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(exportedCert, "BEGIN CERTIFICATE") || !strings.Contains(exportedKey, "PRIVATE KEY") {
		t.Fatalf("export = %q / %q", exportedCert[:40], exportedKey[:40])
	}
	// The exported pair loads: a backup that cannot be re-imported is not one.
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "c.pem"), []byte(exportedCert), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "k.pem"), []byte(exportedKey), 0o600); err != nil {
		t.Fatal(err)
	}
	if info := certInfo(filepath.Join(dir, "c.pem"), filepath.Join(dir, "k.pem"), "test"); info.Error != "" {
		t.Fatalf("exported pair does not load: %s", info.Error)
	}
}
