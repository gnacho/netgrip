package modules

import (
	"fmt"
	"net"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/gnacho/netgrip/internal/executor"
)

// ACME issuance for the panel (#1104), second slice, on top of OpenWrt's own
// `acme` package (acme-common + acme-acmesh) instead of driving acme.sh by
// hand:
//
//   - `/etc/config/acme` holds a global section (account_email) and one
//     `config cert` per certificate (domains list, validation_method,
//     staging, key_type...). Verified against acme-common's files/acme.init.
//   - `/etc/init.d/acme renew` runs the issuance in the background under
//     procd, and the package's own cron line renews nightly.
//   - The hook links the result into `/etc/ssl/acme/<main_domain>.crt`,
//     `.key`, `.fullchain.crt`, `.chain.crt` (net/acme-acmesh/files/hook.sh).
//
// Reimplementing any of that would duplicate a maintained package and its
// renewal, so the panel writes the UCI and reads the files.
var (
	acmeInitPath = "/etc/init.d/acme"
	// acmeRenew is the seam: the renewal forks into procd and returns.
	acmeRenew = func() error {
		_, err := deadlineStdout(30*time.Second, acmeInitPath, "renew")
		return err
	}
	acmeCertDir = "/etc/ssl/acme"
	// acmeWebroot is where the HTTP-01 challenge is written. uhttpd serves
	// /www on port 80, so the tokens are reachable without touching its
	// configuration; the alternative (the package's default challenge dir)
	// needs a uhttpd alias that only LuCI's app installs.
	acmeWebroot = "/www"
)

// AcmeCert is one `config cert` section and what is on disk for it.
type AcmeCert struct {
	Section    string   `json:"section"`
	Domains    []string `json:"domains"`
	Enabled    bool     `json:"enabled"`
	Validation string   `json:"validation,omitempty"`
	Staging    bool     `json:"staging"`
	// CertPath/KeyPath are the fullchain and key the hook links for the main
	// domain; Present says they are there to serve.
	CertPath string `json:"cert_path,omitempty"`
	KeyPath  string `json:"key_path,omitempty"`
	Present  bool   `json:"present"`
	NotAfter int64  `json:"not_after,omitempty"`
	DaysLeft int    `json:"days_left,omitempty"`
	Trusted  bool   `json:"trusted"`
	// PanelUses is true when the panel is configured to serve this pair.
	PanelUses bool   `json:"panel_uses"`
	Error     string `json:"error,omitempty"`
}

// AcmeProbe is the ACME state the certificate page needs.
type AcmeProbe struct {
	Installed      bool       `json:"installed"`
	ServiceEnabled bool       `json:"service_enabled"`
	Email          string     `json:"email,omitempty"`
	Certificates   []AcmeCert `json:"certificates"`
	// Log is the last few lines the package logged, so a failed issuance
	// says why (the challenge could not be fetched, the DNS API rejected
	// the token) instead of only "no certificate".
	Log []string `json:"log,omitempty"`
}

// acmeLogLines keeps the last few lines of the issuance, oldest first. The
// package logs with an "acme" tag, but what acme.sh prints, the reason of a
// failure included, comes out of procd as "hook[pid]".
func acmeLogLines(raw string) []string {
	out := []string{}
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if !strings.Contains(strings.ToLower(line), "acme") && !strings.Contains(line, " hook[") {
			continue
		}
		out = append(out, line)
	}
	if len(out) > 8 {
		out = out[len(out)-8:]
	}
	return out
}

// acmeLog is a seam: logread does not exist off-router.
var acmeLog = func() string {
	out, err := deadlineOutput("logread")
	if err != nil {
		return ""
	}
	return string(out)
}

// acmeCerts reads the `cert` sections from `uci show acme` and pairs them
// with the files the hook links.
func acmeCerts(show, panelCert, panelKey string) []AcmeCert {
	sections := parseUCIShow(show, "acme")
	out := []AcmeCert{}
	for name, s := range sections {
		if s.Type != "cert" {
			continue
		}
		domains := s.Options["domains"]
		if len(domains) == 0 {
			continue
		}
		main := domains[0]
		cert := AcmeCert{
			Section:    name,
			Domains:    domains,
			Enabled:    s.Option("enabled") != "0",
			Validation: s.Option("validation_method"),
			Staging:    s.Option("staging") == "1",
			CertPath:   acmeCertDir + "/" + main + ".fullchain.crt",
			KeyPath:    acmeCertDir + "/" + main + ".key",
		}
		cert.PanelUses = panelCert == cert.CertPath && panelKey == cert.KeyPath
		if info := certInfo(cert.CertPath, cert.KeyPath, CertSourceCustom); info.Present {
			cert.Present = true
			cert.NotAfter = info.NotAfter
			cert.DaysLeft = info.DaysLeft
			cert.Trusted = info.Trusted
			cert.Error = info.Error
		}
		out = append(out, cert)
	}
	return out
}

// ProbeACME reads the package state and what it has issued.
func ProbeACME() AcmeProbe {
	probe := AcmeProbe{Certificates: []AcmeCert{}}
	if _, err := os.Stat(acmeInitPath); err != nil {
		return probe
	}
	probe.Installed = true
	probe.ServiceEnabled = executor.ServiceEnabled("acme")
	if out, err := uciExec("show", "acme"); err == nil {
		show := string(out)
		probe.Email = acmeEmail(uciGet(acmeAccount + ".account_email"))
		panelCert, panelKey := certPathsInUse()
		probe.Certificates = acmeCerts(show, panelCert, panelKey)
	}
	probe.Log = acmeLogLines(acmeLog())
	return probe
}

// acmeAccount is the section the package takes the account from: the first of
// its type and no other. The stock config already has one, so a second section
// of our own was ignored and every issuance used the example address (#1104).
const acmeAccount = "acme.@acme[0]"

// acmeEmail drops the address the stock config ships. The CA rejects it, and
// taking it for the user's would hide that an email is still needed.
func acmeEmail(email string) string {
	if strings.HasSuffix(strings.ToLower(email), "@example.org") {
		return ""
	}
	return email
}

var reDomain = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$`)

// ValidateAcmeDomain refuses what ACME cannot issue for and what would land
// in a shell argument: an IP, a single label, an uppercase or IDN form that
// the CA would reject anyway.
func ValidateAcmeDomain(domain string) error {
	if domain == "" {
		return fmt.Errorf("a domain is required")
	}
	if len(domain) > 253 {
		return fmt.Errorf("the domain is too long")
	}
	if strings.ToLower(domain) != domain {
		return fmt.Errorf("write the domain in lowercase, without a trailing dot or a scheme")
	}
	if net.ParseIP(domain) != nil {
		return fmt.Errorf("%q is an IP address: ACME issues for names, not addresses", domain)
	}
	if !reDomain.MatchString(domain) {
		return fmt.Errorf("%q is not a hostname: it needs at least one dot and only letters, digits and hyphens", domain)
	}
	return nil
}

// AcmeRequest is what the page sends: a hostname and how to prove control.
type AcmeRequest struct {
	Domain  string `json:"domain"`
	Email   string `json:"email"`
	Staging bool   `json:"staging"`
	// Method is "webroot" (HTTP-01, served by uhttpd on port 80) or "dns"
	// (DNS-01, needed when port 80 is not reachable; the provider does the
	// work and the panel only stores its credentials).
	Method      string   `json:"method"`
	DNSProvider string   `json:"dns_provider,omitempty"`
	Credentials []string `json:"credentials,omitempty"`
}

var reACMEDNSProvider = regexp.MustCompile(`^dns_[a-z0-9_]+$`)
var reACMECredential = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*=.*$`)

// ValidateAcmeRequest checks what would otherwise fail minutes into a build
// on the router, or worse, store a credential line that acme.sh would eval
// into something unexpected.
func ValidateAcmeRequest(req AcmeRequest) error {
	if err := ValidateAcmeDomain(req.Domain); err != nil {
		return err
	}
	switch req.Method {
	case "", "webroot":
		return nil
	case "dns":
		if !reACMEDNSProvider.MatchString(req.DNSProvider) {
			return fmt.Errorf("%q is not a dnsapi provider: it looks like dns_cloudflare, dns_gandi_livedns...", req.DNSProvider)
		}
		if len(req.Credentials) == 0 {
			return fmt.Errorf("the DNS provider needs at least one credential")
		}
		if len(req.Credentials) > 10 {
			return fmt.Errorf("too many credential lines")
		}
		for _, line := range req.Credentials {
			line = strings.TrimSpace(line)
			if len(line) > 500 {
				return fmt.Errorf("a credential line is too long")
			}
			if !reACMECredential.MatchString(line) {
				return fmt.Errorf("credentials are KEY=value lines (got %q)", line)
			}
		}
		return nil
	default:
		return fmt.Errorf("unknown validation method %q", req.Method)
	}
}

// acmeCredential single-quotes the value of a KEY=value line. The package runs
// the line through eval, so a token with a $ or an & reached the DNS provider
// cut short (#1104). Quotes the user already typed around it are dropped first.
func acmeCredential(line string) string {
	key, value, _ := strings.Cut(strings.TrimSpace(line), "=")
	if n := len(value); n >= 2 && value[0] == value[n-1] && (value[0] == '"' || value[0] == '\'') {
		value = value[1 : n-1]
	}
	return key + "='" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}

// acmeIssueOps writes the account email and the panel's cert section, then
// enables nightly renewal. Validation happens before this, in
// ValidateAcmeRequest.
func acmeIssueOps(req AcmeRequest, account string) []executor.Op {
	stagingVal := "0"
	if req.Staging {
		stagingVal = "1"
	}
	method := req.Method
	if method == "" {
		method = "webroot"
	}
	ops := []executor.Op{}
	if account == "" {
		account = "acme.global"
		ops = append(ops, executor.Op{Kind: "uci_set", Args: []string{account, "acme"}})
	}
	if req.Email != "" {
		ops = append(ops, executor.Op{Kind: "uci_set", Args: []string{account + ".account_email", req.Email}})
	}
	ops = append(ops,
		executor.Op{Kind: "uci_set", Args: []string{"acme.netgrip", "cert"}},
		// The list is replaced, not appended: the section belongs to the
		// panel and a leftover domain would request a name nobody asked for.
		executor.Op{Kind: "uci_delete", Args: []string{"acme.netgrip.domains"}},
		executor.Op{Kind: "uci_add_list", Args: []string{"acme.netgrip.domains", req.Domain}},
		executor.Op{Kind: "uci_set", Args: []string{"acme.netgrip.enabled", "1"}},
		executor.Op{Kind: "uci_set", Args: []string{"acme.netgrip.validation_method", method}},
		executor.Op{Kind: "uci_set", Args: []string{"acme.netgrip.staging", stagingVal}},
		executor.Op{Kind: "uci_set", Args: []string{"acme.netgrip.key_type", "ec256"}},
	)
	if method == "dns" {
		ops = append(ops,
			executor.Op{Kind: "uci_set", Args: []string{"acme.netgrip.dns", req.DNSProvider}},
			executor.Op{Kind: "uci_delete", Args: []string{"acme.netgrip.credentials"}},
		)
		for _, line := range req.Credentials {
			ops = append(ops, executor.Op{Kind: "uci_add_list", Args: []string{"acme.netgrip.credentials", acmeCredential(line)}})
		}
		// A leftover webroot from a previous HTTP-01 attempt is dead weight
		// now, and the package only reads it in webroot mode anyway.
		ops = append(ops, executor.Op{Kind: "uci_delete", Args: []string{"acme.netgrip.webroot"}})
	} else {
		ops = append(ops,
			executor.Op{Kind: "uci_set", Args: []string{"acme.netgrip.webroot", acmeWebroot}},
			executor.Op{Kind: "uci_delete", Args: []string{"acme.netgrip.dns"}},
			executor.Op{Kind: "uci_delete", Args: []string{"acme.netgrip.credentials"}},
		)
	}
	ops = append(ops,
		executor.Op{Kind: "uci_commit", Args: []string{"acme"}},
		executor.Op{Kind: "initd", Args: []string{"acme", "enable"}},
	)
	return ops
}

// StartPanelCertificate configures the acme package for one hostname and
// starts the issuance. It returns as soon as the renewal is scheduled: the
// issuance runs in the background under procd, and holding an HTTP request
// open for two minutes is how proxies turn a success into a 504. The page
// polls ProbeACME and adopts the pair when it appears.
func StartPanelCertificate(req AcmeRequest) (*AcmeProbe, error) {
	if err := ValidateAcmeRequest(req); err != nil {
		return nil, err
	}
	probe := ProbeACME()
	if !probe.Installed {
		return &probe, fmt.Errorf("the acme package is not installed (acme-common and acme-acmesh)")
	}
	email := req.Email
	if email == "" {
		email = probe.Email
	}
	if email == "" {
		return &probe, fmt.Errorf("an account email is required for registration")
	}
	req.Email = email
	account := ""
	if uciGet(acmeAccount) != "" {
		account = acmeAccount
	}
	if err := executor.Apply(acmeIssueOps(req, account), nil); err != nil {
		return &probe, fmt.Errorf("write the acme configuration: %w", err)
	}
	if err := acmeRenew(); err != nil {
		return &probe, fmt.Errorf("start the issuance: %w", err)
	}
	after := ProbeACME()
	return &after, nil
}

// AdoptACME issues nothing: it points the panel at a pair the acme package
// has already produced, after the same vetting any other pair gets. Separate
// from Start so a GET never changes what is served.
func AdoptACME(domain string) (*AcmeProbe, error) {
	if err := ValidateAcmeDomain(domain); err != nil {
		return nil, err
	}
	certPath := acmeCertDir + "/" + domain + ".fullchain.crt"
	keyPath := acmeCertDir + "/" + domain + ".key"
	if !fileReadable(certPath) || !fileReadable(keyPath) {
		return nil, fmt.Errorf("there is no certificate for %s yet", domain)
	}
	if err := EnableHTTPSWithPaths(certPath, keyPath); err != nil {
		return nil, fmt.Errorf("serve %s: %w", domain, err)
	}
	after := ProbeACME()
	return &after, nil
}

// RenewACME asks the package to renew every enabled certificate now. The
// nightly cron does this on its own; the button exists for the case where
// somebody is looking at an expiring certificate and does not want to wait
// for 00:00.
func RenewACME() (*AcmeProbe, error) {
	probe := ProbeACME()
	if !probe.Installed {
		return &probe, fmt.Errorf("the acme package is not installed (acme-common and acme-acmesh)")
	}
	if err := acmeRenew(); err != nil {
		return &probe, fmt.Errorf("start the renewal: %w", err)
	}
	after := ProbeACME()
	return &after, nil
}
