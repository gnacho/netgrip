package modules

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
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
	ops := acmeIssueOps(AcmeRequest{Domain: "panel.example.org", Email: "ops@example.org", Staging: true}, "")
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

	if _, err := StartPanelCertificate(AcmeRequest{Domain: "panel.example.org", Email: "ops@example.org"}); err == nil {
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

func TestValidateAcmeRequestDNS(t *testing.T) {
	good := AcmeRequest{Domain: "panel.example.org", Method: "dns", DNSProvider: "dns_cloudflare", Credentials: []string{`CF_Token="abc"`, `CF_Account_ID="123"`}}
	if err := ValidateAcmeRequest(good); err != nil {
		t.Fatalf("valid dns request rejected: %v", err)
	}
	bad := []AcmeRequest{
		{Domain: "panel.example.org", Method: "dns", DNSProvider: "cloudflare", Credentials: []string{`CF_Token="abc"`}},
		{Domain: "panel.example.org", Method: "dns", DNSProvider: "dns_cloudflare"},
		{Domain: "panel.example.org", Method: "dns", DNSProvider: "dns_cloudflare", Credentials: []string{"no equals sign"}},
		{Domain: "panel.example.org", Method: "dns", DNSProvider: "dns_cloudflare", Credentials: []string{"1bad=x"}},
		{Domain: "panel.example.org", Method: "telepathy"},
	}
	for _, req := range bad {
		if err := ValidateAcmeRequest(req); err == nil {
			t.Errorf("request accepted: %+v", req)
		}
	}
}

func TestAcmeIssueOpsDNS(t *testing.T) {
	ops := acmeIssueOps(AcmeRequest{
		Domain:      "panel.example.org",
		Email:       "ops@example.org",
		Method:      "dns",
		DNSProvider: "dns_cloudflare",
		Credentials: []string{`CF_Token="abc"`},
	}, "")
	values := map[string]string{}
	lists := map[string][]string{}
	for _, op := range ops {
		if len(op.Args) != 2 {
			continue
		}
		switch op.Kind {
		case "uci_set":
			values[op.Args[0]] = op.Args[1]
		case "uci_add_list":
			lists[op.Args[0]] = append(lists[op.Args[0]], op.Args[1])
		}
	}
	if values["acme.netgrip.validation_method"] != "dns" || values["acme.netgrip.dns"] != "dns_cloudflare" {
		t.Fatalf("values = %+v", values)
	}
	if len(lists["acme.netgrip.credentials"]) != 1 || lists["acme.netgrip.credentials"][0] != `CF_Token='abc'` {
		t.Fatalf("credentials = %+v", lists["acme.netgrip.credentials"])
	}
	if !hasOpArg(ops, "uci_delete", "acme.netgrip.webroot") {
		t.Fatalf("a stale webroot is left behind: %+v", ops)
	}
	// And the webroot path clears any stale DNS credentials.
	web := acmeIssueOps(AcmeRequest{Domain: "panel.example.org", Email: "ops@example.org"}, "")
	if !hasOpArg(web, "uci_delete", "acme.netgrip.credentials") || !hasOpArg(web, "uci_delete", "acme.netgrip.dns") {
		t.Fatalf("webroot leaves stale dns config: %+v", web)
	}
}

func TestAcmeLogLines(t *testing.T) {
	raw := `Thu Dec  8 00:00:00 2026 daemon.notice acme: Starting certificate issuance/renewal
Thu Dec  8 00:00:01 2026 daemon.info acme-acmesh: using port 80
Thu Dec  8 00:00:05 2026 kern.warn kernel: [1.0] unrelated
Thu Dec  8 00:00:07 2026 daemon.err acme-acmesh: Fetching http://panel.example.org/.well-known/acme-challenge/xyz: Connection refused
`
	lines := acmeLogLines(raw)
	if len(lines) != 3 {
		t.Fatalf("lines = %#v, want the three acme ones", lines)
	}
	if !strings.Contains(lines[2], "Connection refused") {
		t.Fatalf("last line = %q", lines[2])
	}

	// Only the last few: the log is for what just happened.
	raw = ""
	for i := 0; i < 20; i++ {
		raw += "daemon.notice acme: line " + strconv.Itoa(i) + "\n"
	}
	lines = acmeLogLines(raw)
	if len(lines) != 8 || !strings.Contains(lines[7], "line 19") {
		t.Fatalf("cap = %#v", lines)
	}
	if len(acmeLogLines("")) != 0 {
		t.Fatal("empty log must stay empty")
	}
}

func TestProbeCarriesTheLog(t *testing.T) {
	dir := t.TempDir()
	oldInit, oldLog := acmeInitPath, acmeLog
	acmeInitPath = filepath.Join(dir, "acme")
	if err := os.WriteFile(acmeInitPath, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	acmeLog = func() string { return "daemon.err acme-acmesh: could not reach the challenge\n" }
	t.Cleanup(func() { acmeInitPath, acmeLog = oldInit, oldLog })
	SetUciExecForTest(t, func(args ...string) ([]byte, error) { return nil, os.ErrNotExist })

	probe := ProbeACME()
	if !probe.Installed || len(probe.Log) != 1 {
		t.Fatalf("probe = %+v", probe)
	}
}

// The package only reads the first acme section, and the stock config has one
// with an example address. The email goes there or it is never used.
func TestAcmeEmailGoesToTheSectionThePackageReads(t *testing.T) {
	ops := acmeIssueOps(AcmeRequest{Domain: "panel.example.org", Email: "me@home.net"}, acmeAccount)
	if !hasOpArg(ops, "uci_set", "acme.@acme[0].account_email") || hasOpArg(ops, "uci_set", "acme.global") {
		t.Fatalf("ops = %+v", ops)
	}
	if got := acmeEmail("email@example.org"); got != "" {
		t.Errorf("stock address taken for the user's: %q", got)
	}
	if got := acmeEmail("me@home.net"); got != "me@home.net" {
		t.Errorf("email = %q", got)
	}
}

// Taken from a real failed issuance: the line with the reason has no "acme".
func TestAcmeLogKeepsTheReason(t *testing.T) {
	lines := acmeLogLines("daemon.err hook[4172]: router.home.net: Invalid status. Verification error details: Get\n" +
		"daemon.info dnsmasq[1]: started\n")
	if len(lines) != 1 || !strings.Contains(lines[0], "Invalid status") {
		t.Fatalf("lines = %#v", lines)
	}
}

// The package evals each line: the value has to come out as it was typed.
func TestAcmeCredentialSurvivesTheEval(t *testing.T) {
	for in, want := range map[string]string{
		`T=plain`:      `plain`,
		`T="quoted"`:   `quoted`,
		`T='quoted'`:   `quoted`,
		`T=a$HOME&b c`: `a$HOME&b c`,
		`T=it's`:       `it's`,
		`T=$(id)`:      `$(id)`,
	} {
		out, err := exec.Command("sh", "-c", `eval printf %s "$1"`, "sh", acmeCredential(in)).Output()
		if err != nil || string(out) != "T="+want {
			t.Errorf("%s came out as %q (%v)", in, out, err)
		}
	}
}
