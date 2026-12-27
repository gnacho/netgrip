package modules

import (
	"crypto/sha256"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gnacho/netgrip/internal/certs"
)

// Real certificates for the panel (#1104), first slice: say what is being
// served and whether a browser will trust it, and let a certificate issued
// elsewhere be imported after the same vetting a generated one gets.
//
// ACME issuance is the second slice: it needs an ACME client on the router,
// and shipping one is a bigger decision than validating a PEM.

// TLSCertInfo is one certificate/key pair as the panel sees it.
type TLSCertInfo struct {
	Present bool   `json:"present"`
	Source  string `json:"source,omitempty"`
	Path    string `json:"path,omitempty"`
	Subject string `json:"subject,omitempty"`
	Issuer  string `json:"issuer,omitempty"`
	// DNSNames and IPs are the subjectAltName entries: what the browser
	// compares against the URL it was asked to open.
	DNSNames []string `json:"dns_names,omitempty"`
	IPs      []string `json:"ips,omitempty"`
	// NotBefore/NotAfter are unix seconds, the same shape the rest of the
	// API uses for times.
	NotBefore int64 `json:"not_before,omitempty"`
	NotAfter  int64 `json:"not_after,omitempty"`
	DaysLeft  int   `json:"days_left,omitempty"`
	// SelfSigned is issuer == subject and the signature verifies with its
	// own key: a browser warns about it unless it was installed by hand.
	SelfSigned bool `json:"self_signed"`
	// Trusted is the answer to "does a browser open this without a warning":
	// the chain verifies against the system roots.
	Trusted bool `json:"trusted"`
	// TrustError says why it is not trusted (unknown authority, expired,
	// name mismatch would only apply with a target host, so it is not
	// checked here).
	TrustError string `json:"trust_error,omitempty"`
	// Fingerprint is the SHA-256 of the leaf, so two pairs can be told apart
	// without showing a serial or a whole certificate.
	Fingerprint string `json:"fingerprint,omitempty"`
	// Error is set when the pair exists but cannot be loaded at all.
	Error string `json:"error,omitempty"`
}

// TLSCertsProbe is what the panel reports for the certificate page.
type TLSCertsProbe struct {
	// Active is the pair the listener would serve right now, resolved the
	// same way startup resolves it.
	Active TLSCertInfo `json:"active"`
	// Panel is the panel's own pair, the one an import writes.
	Panel TLSCertInfo `json:"panel"`
	// ACME reports whether an ACME client is installed; issuance comes next.
	ACMEAcmeAvailable bool `json:"acme_available"`
}

// verifyChain answers whether the leaf chains to a system root, with the rest
// of the file as intermediates. A failure is reported, not swallowed: "not
// trusted" without a reason is not actionable.
func verifyChain(chain [][]byte, leaf *x509.Certificate, now time.Time) (bool, string) {
	roots, err := x509.SystemCertPool()
	if err != nil || roots == nil {
		return false, "the router has no system trust store (ca-bundle missing)"
	}
	inter := x509.NewCertPool()
	for _, der := range chain[1:] {
		if c, err := x509.ParseCertificate(der); err == nil {
			inter.AddCert(c)
		}
	}
	if _, err := leaf.Verify(x509.VerifyOptions{
		Roots:         roots,
		Intermediates: inter,
		CurrentTime:   now,
	}); err != nil {
		return false, err.Error()
	}
	return true, ""
}

// certInfo reads one pair. A missing pair is not an error: the page has to be
// able to say "the panel has no certificate of its own" without a 500.
func certInfo(certFile, keyFile, source string) TLSCertInfo {
	info := TLSCertInfo{Source: source, Path: certFile}
	if !fileReadable(certFile) || !fileReadable(keyFile) {
		return info
	}
	info.Present = true
	pair, err := certs.LoadPair(certFile, keyFile)
	if err != nil {
		info.Error = err.Error()
		return info
	}
	leaf := pair.Leaf
	now := time.Now()
	info.Subject = leaf.Subject.String()
	info.Issuer = leaf.Issuer.String()
	info.DNSNames = append([]string{}, leaf.DNSNames...)
	for _, ip := range leaf.IPAddresses {
		info.IPs = append(info.IPs, ip.String())
	}
	info.NotBefore = leaf.NotBefore.Unix()
	info.NotAfter = leaf.NotAfter.Unix()
	info.DaysLeft = int(leaf.NotAfter.Sub(now).Hours() / 24)
	info.SelfSigned = leaf.Subject.String() == leaf.Issuer.String() &&
		leaf.CheckSignatureFrom(leaf) == nil
	info.Trusted, info.TrustError = verifyChain(pair.Certificate, leaf, now)
	info.Fingerprint = fingerprint(leaf.Raw)
	return info
}

// CertFingerprint is the SHA-256 of the certificate in a file, or "" when it
// cannot be read.
func CertFingerprint(certFile string) string {
	leaf, err := certs.ReadLeaf(certFile)
	if err != nil {
		return ""
	}
	return fingerprint(leaf.Raw)
}

func fingerprint(der []byte) string {
	sum := sha256.Sum256(der)
	return formatFingerprint(sum[:])
}

func formatFingerprint(sum []byte) string {
	parts := make([]string, 0, len(sum))
	for _, b := range sum {
		parts = append(parts, fmt.Sprintf("%02X", b))
	}
	return strings.Join(parts, ":")
}

// ProbeTLSCerts reports the pair in use and the panel's own.
func ProbeTLSCerts() TLSCertsProbe {
	certFile, keyFile := certPathsInUse()
	probe := TLSCertsProbe{
		Active:            certInfo(certFile, keyFile, CertSource()),
		Panel:             certInfo(certPath, keyPath, CertSourcePanel),
		ACMEAcmeAvailable: acmeClientAvailable(),
	}
	return probe
}

// certPathsInUse mirrors the startup order: the configured pair, then the
// panel's own, then the router's.
func certPathsInUse() (string, string) {
	if c, k := HTTPSCertPaths(); c != "" && k != "" {
		return c, k
	}
	if certServable(certPath, keyPath) {
		return certPath, keyPath
	}
	return RouterCertPaths()
}

// ImportTLSCertificate validates a pair and makes it the panel's own.
//
// The vetting happens on the real parser before anything is written, so a
// mismatched key or an expired certificate cannot replace a working one. The
// previous pair is kept as .bak: an import that turns out to be wrong is
// worth undoing with cp, not with a ssh session.
func ImportTLSCertificate(certPEM, keyPEM string) (TLSCertInfo, error) {
	certPEM = strings.TrimSpace(certPEM)
	keyPEM = strings.TrimSpace(keyPEM)
	if certPEM == "" || keyPEM == "" {
		return TLSCertInfo{}, fmt.Errorf("both the certificate and the key are required")
	}
	dir := filepath.Dir(certPath)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return TLSCertInfo{}, fmt.Errorf("mkdir %s: %w", dir, err)
	}
	// Vet in the destination directory, then move: a temp dir on tmpfs
	// would let a huge paste fill RAM before failing on the write.
	tmpCert, err := os.CreateTemp(dir, "import-*.crt")
	if err != nil {
		return TLSCertInfo{}, err
	}
	defer os.Remove(tmpCert.Name())
	tmpKey, err := os.CreateTemp(dir, "import-*.key")
	if err != nil {
		return TLSCertInfo{}, err
	}
	defer os.Remove(tmpKey.Name())
	if _, err := tmpCert.WriteString(certPEM + "\n"); err != nil {
		return TLSCertInfo{}, err
	}
	if err := tmpCert.Close(); err != nil {
		return TLSCertInfo{}, err
	}
	if _, err := tmpKey.WriteString(keyPEM + "\n"); err != nil {
		return TLSCertInfo{}, err
	}
	if err := tmpKey.Close(); err != nil {
		return TLSCertInfo{}, err
	}
	if err := certs.Usable(tmpCert.Name(), tmpKey.Name(), time.Now()); err != nil {
		return TLSCertInfo{}, fmt.Errorf("the certificate cannot be served: %w", err)
	}

	// Keep the old pair, then write the new one atomically.
	if fileReadable(certPath) {
		if data, err := os.ReadFile(certPath); err == nil {
			_ = writeFileAtomic(certPath+".bak", data)
		}
	}
	if fileReadable(keyPath) {
		if data, err := os.ReadFile(keyPath); err == nil {
			_ = writeFileAtomic(keyPath+".bak", data)
		}
	}
	if err := writeFileAtomic(certPath, []byte(certPEM+"\n")); err != nil {
		return TLSCertInfo{}, err
	}
	if err := os.Chmod(certPath, 0600); err != nil {
		return TLSCertInfo{}, err
	}
	if err := writeFileAtomic(keyPath, []byte(keyPEM+"\n")); err != nil {
		return TLSCertInfo{}, err
	}
	if err := os.Chmod(keyPath, 0600); err != nil {
		return TLSCertInfo{}, err
	}
	// Serve it: the listener re-reads on mtime change, and enabling points
	// the configuration at the panel's pair when it was on another.
	if err := enableHTTPSForImport(CertSourcePanel); err != nil {
		return certInfo(certPath, keyPath, CertSourcePanel), fmt.Errorf("the pair was written but the panel could not be pointed at it: %w", err)
	}
	return certInfo(certPath, keyPath, CertSourcePanel), nil
}

// enableHTTPSForImport is a seam: the real EnableHTTPS writes UCI through
// the executor, which a unit test has no router for.
var enableHTTPSForImport = EnableHTTPS

// ExportTLSCertificate returns the pair the panel is serving, as PEM, so it
// can be moved to another router or kept as a backup.
func ExportTLSCertificate() (certPEM, keyPEM string, err error) {
	certFile, keyFile := certPathsInUse()
	rawCert, err := os.ReadFile(certFile)
	if err != nil {
		return "", "", fmt.Errorf("read certificate: %w", err)
	}
	rawKey, err := os.ReadFile(keyFile)
	if err != nil {
		return "", "", fmt.Errorf("read key: %w", err)
	}
	return pemEncodeCert(rawCert), pemEncodeKey(rawKey), nil
}

// pemEncodeCert turns a DER or PEM certificate file into PEM.
func pemEncodeCert(raw []byte) string {
	if strings.Contains(string(raw), "-----BEGIN") {
		return string(raw)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: raw}))
}

// pemEncodeKey does the same for a private key, telling PKCS#1, PKCS#8 and
// SEC1 apart by asking the parser instead of sniffing the first bytes.
//
// The label has to say what the bytes are. The panel's own import tries every
// format whatever the label says, but OpenSSL and the standard parsers believe
// it, and the export is for taking the pair somewhere else.
//
// A file that is already PEM is held to the same: earlier versions saved keys
// under the wrong label. One that is right, or that cannot be read (it may
// have a passphrase), comes back as it is.
func pemEncodeKey(raw []byte) string {
	if strings.Contains(string(raw), "-----BEGIN") {
		for rest := raw; ; {
			var blk *pem.Block
			if blk, rest = pem.Decode(rest); blk == nil {
				return string(raw)
			}
			// An EC file may carry its curve in a block before the key.
			if out := pemLabelKey(blk.Bytes); out != nil {
				if out.Type == blk.Type {
					return string(raw)
				}
				return string(pem.EncodeToMemory(out))
			}
		}
	}
	if blk := pemLabelKey(raw); blk != nil {
		return string(pem.EncodeToMemory(blk))
	}
	// Unrecognised: hand it back encoded as-is rather than silently empty.
	return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: raw}))
}

// pemLabelKey returns the key in a block with the label its format has, or nil
// when the bytes are not a key.
func pemLabelKey(raw []byte) *pem.Block {
	if key, err := x509.ParsePKCS1PrivateKey(raw); err == nil {
		return &pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}
	}
	if key, err := x509.ParsePKCS8PrivateKey(raw); err == nil {
		der, err := x509.MarshalPKCS8PrivateKey(key)
		if err == nil {
			return &pem.Block{Type: "PRIVATE KEY", Bytes: der}
		}
	}
	// SEC1 is what the router's own /etc/uhttpd.key holds: EC, in DER.
	if key, err := x509.ParseECPrivateKey(raw); err == nil {
		der, err := x509.MarshalECPrivateKey(key)
		if err == nil {
			return &pem.Block{Type: "EC PRIVATE KEY", Bytes: der}
		}
	}
	return nil
}

// acmeClientAvailable reports whether an ACME client is installed. Only the
// binary is checked: issuance is the next slice, and claiming a feature from
// the presence of a binary would be the kind of half-truth this panel avoids.
func acmeClientAvailable() bool {
	for _, bin := range []string{"acme.sh", "uacme"} {
		if _, err := os.Stat("/usr/sbin/" + bin); err == nil {
			return true
		}
		if _, err := os.Stat("/usr/bin/" + bin); err == nil {
			return true
		}
	}
	return false
}
