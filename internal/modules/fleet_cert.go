package modules

import (
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"log"
	"strings"
	"sync"
)

// The manager remembers the certificate of each member it reaches over HTTPS
// (#1737). Members use self-signed certificates, so no authority can vouch for
// them: the one seen on the first successful login is expected from then on.
// The check runs during the TLS handshake, before any request is written. When
// it fails the member shows as certificate_changed until an owner accepts the
// new fingerprint (AcceptFleetCertificate).

var (
	ErrFleetFingerprint        = errors.New("a SHA-256 certificate fingerprint is required")
	errFleetCertificateChanged = errors.New("the member answered with another certificate")
)

// fleetCert is what one login expects of the member's certificate, and what it
// got. A nil *fleetCert expects nothing.
type fleetCert struct {
	want string

	mu   sync.Mutex
	seen string
}

// cert is what a login to n expects. An address the operator wrote with
// http:// has nothing to compare, even if HTTPS happens to answer there.
func (n FleetNode) cert() *fleetCert {
	if fleetPlainAddress(n.Address) {
		return nil
	}
	return &fleetCert{want: n.CertSHA256}
}

func fleetPlainAddress(address string) bool {
	return strings.HasPrefix(strings.TrimSpace(address), "http://")
}

// known reports that the member already answered over HTTPS, so it is not
// looked for over plain HTTP any more.
func (c *fleetCert) known() bool { return c != nil && c.want != "" }

func (c *fleetCert) verify(cs tls.ConnectionState) error {
	if c == nil || len(cs.PeerCertificates) == 0 {
		return nil
	}
	got := fingerprint(cs.PeerCertificates[0].Raw)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.seen == "" || got != c.want {
		c.seen = got
	}
	if c.want != "" && got != c.want {
		return errFleetCertificateChanged
	}
	return nil
}

func (c *fleetCert) fingerprint() string {
	if c == nil {
		return ""
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.seen
}

// changed is the login error for err when the certificate was not the expected
// one, or nil.
func (c *fleetCert) changed(err error) error {
	if !errors.Is(err, errFleetCertificateChanged) {
		return nil
	}
	return &fleetLoginError{
		problem:     fleetProblemCertificateChanged,
		fingerprint: c.fingerprint(),
		msg:         "login not attempted: " + errFleetCertificateChanged.Error() + " (" + c.fingerprint() + ")",
	}
}

// learnFleetCert stores the certificate of a login that worked at base, for a
// member that had none stored.
func learnFleetCert(node FleetNode, cert *fleetCert, base string) {
	if cert == nil || cert.known() || !fleetHTTPSOnly(base) {
		return
	}
	fleetConfigMu.Lock()
	defer fleetConfigMu.Unlock()
	cfg, err := LoadFleetConfig()
	if err != nil {
		return
	}
	for i := range cfg.Nodes {
		n := &cfg.Nodes[i]
		if n.ID == node.ID && n.Address == node.Address && n.Password == node.Password && n.CertSHA256 == "" {
			n.CertSHA256 = cert.fingerprint()
			if err := SaveFleetConfig(cfg); err != nil {
				log.Printf("fleet: save the certificate of %s: %v", node.Name, err)
			}
			return
		}
	}
}

// AcceptFleetCertificate makes shown the certificate expected of a member. It
// is the fingerprint the owner was shown: if the member answers with a third
// one, that one has to be accepted too.
//
// It is a change to a member like the address or the credential, so it holds
// the membership lock: during a handover the new manager starts from the
// snapshot taken before it, and a certificate accepted meanwhile would be
// lost with the member asking for it again (#1760). Refused with
// ErrFleetHandoverBusy while a handover runs, as those are.
func AcceptFleetCertificate(id, shown string) error {
	accepted, ok := parseFingerprint(shown)
	if !ok {
		return ErrFleetFingerprint
	}
	release, err := holdFleetMembers()
	if err != nil {
		return err
	}
	defer release()
	if err := setFleetNodeCert(id, accepted); err != nil {
		return err
	}
	forgetFleetNodeStatus(id)
	return nil
}

func setFleetNodeCert(id, accepted string) error {
	fleetConfigMu.Lock()
	defer fleetConfigMu.Unlock()
	cfg, err := LoadFleetConfig()
	if err != nil {
		return err
	}
	for i := range cfg.Nodes {
		if cfg.Nodes[i].ID == id {
			cfg.Nodes[i].CertSHA256 = accepted
			return SaveFleetConfig(cfg)
		}
	}
	return ErrFleetNodeNotFound
}

// parseFingerprint reads a SHA-256 written with or without colons, and returns
// it the way fingerprint writes it.
func parseFingerprint(s string) (string, bool) {
	raw, err := hex.DecodeString(strings.ReplaceAll(strings.TrimSpace(s), ":", ""))
	if err != nil || len(raw) != sha256.Size {
		return "", false
	}
	return formatFingerprint(raw), true
}
