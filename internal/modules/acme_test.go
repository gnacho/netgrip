package modules

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

const acmeShow = `acme.@acme[0]=acme
acme.@acme[0].account_email='ops@example.org'
acme.netgrip=cert
acme.netgrip.domains='panel.example.org'
acme.netgrip.enabled='1'
acme.netgrip.validation_method='webroot'
acme.netgrip.webroot='/www'
acme.netgrip.staging='0'
acme.other=cert
acme.other.domains='example.net' 'www.example.net'
acme.other.enabled='0'
acme.other.validation_method='dns'
`

func TestAcmeCertsParsesSectionsAndFiles(t *testing.T) {
	dir := t.TempDir()
	oldDir := acmeCertDir
	acmeCertDir = dir
	t.Cleanup(func() { acmeCertDir = oldDir })

	// One issued pair on disk, for the panel's own section.
	certPEM, keyPEM, err := buildSelfSigned("panel.example.org", nil, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	certPath := filepath.Join(dir, "panel.example.org.fullchain.crt")
	keyPath := filepath.Join(dir, "panel.example.org.key")
	if err := os.WriteFile(certPath, certPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyPath, keyPEM, 0o600); err != nil {
		t.Fatal(err)
	}

	certs := acmeCerts(acmeShow, certPath, keyPath)
	if len(certs) != 2 {
		t.Fatalf("certs = %+v, want two", certs)
	}
	bySection := map[string]AcmeCert{}
	for _, c := range certs {
		bySection[c.Section] = c
	}
	netgrip := bySection["netgrip"]
	if !netgrip.Enabled || netgrip.Validation != "webroot" || len(netgrip.Domains) != 1 {
		t.Fatalf("netgrip = %+v", netgrip)
	}
	if !netgrip.Present || !netgrip.PanelUses || netgrip.NotAfter == 0 {
		t.Fatalf("issued pair not seen: %+v", netgrip)
	}
	other := bySection["other"]
	if other.Enabled || len(other.Domains) != 2 || other.Present || other.PanelUses {
		t.Fatalf("other = %+v", other)
	}
	// The main domain names the files, not the section.
	if other.CertPath != filepath.Join(dir, "example.net.fullchain.crt") {
		t.Fatalf("cert path = %q", other.CertPath)
	}
}

func TestValidateAcmeDomain(t *testing.T) {
	good := []string{"panel.example.org", "a-b.example.net", "x1.y2.co"}
	for _, d := range good {
		if err := ValidateAcmeDomain(d); err != nil {
			t.Errorf("%q rejected: %v", d, err)
		}
	}
	bad := []string{"", "localhost", "192.168.1.1", "Panel.Example.org", "https://panel.example.org", "pa nel.example.org", "example.org;reboot", ".example.org", "-a.example.org", "example.org."}
	for _, d := range bad {
		if err := ValidateAcmeDomain(d); err == nil {
			t.Errorf("%q accepted", d)
		}
	}
}

func TestAcmeIssueOps(t *testing.T) {
	ops := acmeIssueOps("panel.example.org", "ops@example.org", true)
	want := map[string]string{
		"acme.global.account_email":      "ops@example.org",
		"acme.netgrip.validation_method": "webroot",
		"acme.netgrip.webroot":           acmeWebroot,
		"acme.netgrip.staging":           "1",
		"acme.netgrip.enabled":           "1",
		"acme.netgrip.key_type":          "ec256",
	}
	got := map[string]string{}
	for _, op := range ops {
		if op.Kind == "uci_set" && len(op.Args) == 2 {
			got[op.Args[0]] = op.Args[1]
		}
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, want %q", k, got[k], v)
		}
	}
	if !hasOpArg(ops, "uci_delete", "acme.netgrip.domains") {
		t.Fatalf("the domain list is not replaced: %+v", ops)
	}
	if !hasOpArg(ops, "uci_add_list", "acme.netgrip.domains") {
		t.Fatalf("the domain is not added: %+v", ops)
	}
	if !hasOpArg(ops, "uci_commit", "acme") || !hasOpArg(ops, "initd", "acme") {
		t.Fatalf("ops miss the commit or the service: %+v", ops)
	}
}

func TestIssueWithoutACMEInstalled(t *testing.T) {
	old := acmeInitPath
	acmeInitPath = filepath.Join(t.TempDir(), "missing")
	t.Cleanup(func() { acmeInitPath = old })

	if _, err := StartPanelCertificate("panel.example.org", "ops@example.org", true); err == nil {
		t.Fatal("issuing without the acme package must fail")
	}
}

func TestAdoptWithoutCertificate(t *testing.T) {
	dir := t.TempDir()
	oldDir := acmeCertDir
	acmeCertDir = dir
	t.Cleanup(func() { acmeCertDir = oldDir })

	if _, err := AdoptACME("panel.example.org"); err == nil {
		t.Fatal("adopting a certificate that is not there must fail")
	}
	if _, err := AdoptACME("not a domain"); err == nil {
		t.Fatal("adopting an invalid domain must fail")
	}
}

func TestRenewWithoutACMEInstalled(t *testing.T) {
	old := acmeInitPath
	acmeInitPath = filepath.Join(t.TempDir(), "missing")
	t.Cleanup(func() { acmeInitPath = old })

	if _, err := RenewACME(); err == nil {
		t.Fatal("renewing without the acme package must fail")
	}
}

func TestRenewStartsThePackage(t *testing.T) {
	dir := t.TempDir()
	init := filepath.Join(dir, "acme")
	if err := os.WriteFile(init, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	oldInit, oldRenew := acmeInitPath, acmeRenew
	acmeInitPath = init
	called := 0
	acmeRenew = func() error { called++; return nil }
	t.Cleanup(func() { acmeInitPath, acmeRenew = oldInit, oldRenew })
	SetUciExecForTest(t, func(args ...string) ([]byte, error) { return nil, os.ErrNotExist })

	if _, err := RenewACME(); err != nil {
		t.Fatalf("renew: %v", err)
	}
	if called != 1 {
		t.Fatalf("renew called %d times, want 1", called)
	}
}
