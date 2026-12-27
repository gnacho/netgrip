package modules

import (
	"crypto/x509"
	"encoding/pem"
	"log"
	"os"
	"path/filepath"
	"time"
)

const (
	// ovpnCRLMinLeft is longer than the 180 days easy-rsa gives by default,
	// so a CRL from before ovpnCRLDays is replaced on the first check instead
	// of months later, when the panel may no longer be there to do it.
	ovpnCRLMinLeft = 365 * 24 * time.Hour
	// ovpnCRLRetry spaces the attempts when gen-crl does not help (a CA with
	// a passphrase, a full flash).
	ovpnCRLRetry = 24 * time.Hour
)

// ovpnCRLFailedAt is only touched from the hourly maintenance goroutine.
var ovpnCRLFailedAt time.Time

// ovpnCRLNeedsRenewal says whether the CRL is expired, close to it, or not
// valid yet. One that cannot be read counts too: OpenVPN refuses every client
// with it, and the new one is built from the index of the CA, which keeps the
// revocations. Without a readable CA nothing is done.
//
// The clock is only trusted inside the validity of the CA. A router without
// an RTC boots with an old date, and a CRL issued at a date before the CA
// could be expired once NTP lands. From inside the window, a CRL that lasts
// as long as the CA always outlives it. A CRL dated in the future is what a
// clock running ahead leaves behind, and OpenVPN rejects it too.
func ovpnCRLNeedsRenewal(crlPEM, caPEM []byte, now time.Time) bool {
	caBlock, _ := pem.Decode(caPEM)
	if caBlock == nil {
		return false
	}
	ca, err := x509.ParseCertificate(caBlock.Bytes)
	if err != nil || now.Before(ca.NotBefore) || now.After(ca.NotAfter) {
		return false
	}
	crlBlock, _ := pem.Decode(crlPEM)
	if crlBlock == nil {
		return true
	}
	crl, err := x509.ParseRevocationList(crlBlock.Bytes)
	if err != nil {
		return true
	}
	return now.Before(crl.ThisUpdate) || crl.NextUpdate.Sub(now) < ovpnCRLMinLeft
}

// refreshOVPNCRL regenerates the CRL of our server when it needs it. OpenVPN
// reads the file again on each connection, so the service is not restarted.
// While the CRL is good this costs two small file reads and no fork.
func refreshOVPNCRL() {
	crlPath := filepath.Join(ovpnPkiDir, "crl.pem")
	needsRenewal := func() bool {
		crl, err := os.ReadFile(crlPath)
		if err != nil {
			return false
		}
		ca, err := os.ReadFile(filepath.Join(ovpnPkiDir, "ca.crt"))
		if err != nil {
			return false
		}
		return ovpnCRLNeedsRenewal(crl, ca, time.Now())
	}
	if !needsRenewal() {
		return
	}
	if !ovpnCRLFailedAt.IsZero() && time.Since(ovpnCRLFailedAt) < ovpnCRLRetry {
		return
	}
	if easyrsaBin() == "" || !uciSectionExists("openvpn."+ovpnSection) {
		return
	}
	if err := easyrsa("gen-crl"); err != nil {
		ovpnCRLFailedAt = time.Now()
		log.Printf("netgrip: openvpn crl renewal: %v", err)
		return
	}
	if needsRenewal() {
		ovpnCRLFailedAt = time.Now()
		log.Printf("netgrip: openvpn crl renewal: the new crl is still short-lived")
		return
	}
	ovpnCRLFailedAt = time.Time{}
	log.Printf("netgrip: openvpn crl renewed")
}
