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

// ovpnCRLReportedAt spaces the lines about a renewal that cannot even be
// attempted. Those reasons do not go away on their own - a CA that expired,
// an easy-rsa that is not installed - and the check runs every hour, so
// without this the same sentence would be written 24 times a day (#1747).
var ovpnCRLReportedAt time.Time

// ovpnDate is how a certificate date is written in the log: the day is what
// anybody comparing it against the card is going to read.
func ovpnDate(t time.Time) string { return t.UTC().Format("2006-01-02") }

// reportOVPNCRL writes one line about a CRL that cannot be renewed, at most
// one per ovpnCRLRetry.
func reportOVPNCRL(now time.Time, format string, args ...any) {
	if !ovpnCRLReportedAt.IsZero() && now.Sub(ovpnCRLReportedAt) < ovpnCRLRetry {
		return
	}
	ovpnCRLReportedAt = now
	log.Printf("netgrip: openvpn: "+format, args...)
}

// ovpnCRLTrouble says what is wrong with the CRL, as the first half of a log
// line, with no regard for whether anything can be done about it. "" means it
// is good for at least ovpnCRLMinLeft, which is what the hourly check asks
// for: a CRL that lasts as long as the CA, not the 180 days easy-rsa gives by
// default.
//
// A CRL that cannot be read counts as trouble: OpenVPN refuses every client
// with it, the same as with an expired one. One dated in the future is what a
// clock running ahead leaves behind, and OpenVPN rejects that too.
func ovpnCRLTrouble(crlPEM []byte, now time.Time) string {
	block, _ := pem.Decode(crlPEM)
	if block == nil {
		return "crl.pem is not a crl"
	}
	crl, err := x509.ParseRevocationList(block.Bytes)
	if err != nil {
		return "crl.pem cannot be parsed"
	}
	switch {
	case now.Before(crl.ThisUpdate):
		return "the crl is dated " + ovpnDate(crl.ThisUpdate) + ", which is in the future"
	case crl.NextUpdate.IsZero():
		// nextUpdate is optional in the format; easy-rsa always writes one.
		return "the crl has no expiry date"
	case !crl.NextUpdate.After(now):
		return "the crl expired on " + ovpnDate(crl.NextUpdate)
	case crl.NextUpdate.Sub(now) < ovpnCRLMinLeft:
		return "the crl expires on " + ovpnDate(crl.NextUpdate)
	}
	return ""
}

// ovpnCRLUnsignable says why the CA cannot sign a new CRL, as the second half
// of a log line. "" means it can.
//
// The clock is only trusted inside the validity of the CA. A router without
// an RTC boots with an old date, and a CRL issued at a date before the CA
// could be expired once NTP lands. From inside the window, a CRL that lasts
// as long as the CA always outlives it.
func ovpnCRLUnsignable(caPEM []byte, now time.Time) string {
	block, _ := pem.Decode(caPEM)
	if block == nil {
		return "ca.crt is not a certificate, so the crl cannot be reissued"
	}
	ca, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return "ca.crt cannot be parsed, so the crl cannot be reissued"
	}
	switch {
	case now.After(ca.NotAfter):
		// Both dates, because the other reading of this is a clock running
		// ahead: the CA is fine and the router thinks it is 2038.
		return "the ca expired on " + ovpnDate(ca.NotAfter) + " by the router clock (" + ovpnDate(now) +
			"), so the crl cannot be reissued until the pki is rebuilt"
	case now.Before(ca.NotBefore):
		return "the router clock (" + ovpnDate(now) + ") is before the ca became valid (" +
			ovpnDate(ca.NotBefore) + "), so the crl was not checked"
	}
	return ""
}

// ovpnCRLNeedsRenewal says whether the panel should reissue the CRL: there is
// something wrong with it and the CA can still sign the new one. The new one
// is built from the index of the CA, which keeps the revocations.
func ovpnCRLNeedsRenewal(crlPEM, caPEM []byte, now time.Time) bool {
	return ovpnCRLUnsignable(caPEM, now) == "" && ovpnCRLTrouble(crlPEM, now) != ""
}

// refreshOVPNCRL regenerates the CRL of our server when it needs it. OpenVPN
// reads the file again on each connection, so the service is not restarted.
// While the CRL is good this costs two small file reads and no fork.
func refreshOVPNCRL() {
	now := time.Now()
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
	crlPEM, err := os.ReadFile(crlPath)
	if err != nil {
		// A PKI still to be built has no crl.pem, and that is not news. A
		// crl.pem that is there and cannot be read is: the panel cannot tell
		// whether OpenVPN is turning every client away (#1747).
		if !os.IsNotExist(err) {
			reportOVPNCRL(now, "crl.pem cannot be read: %v", err)
		}
		return
	}
	caPEM, err := os.ReadFile(filepath.Join(ovpnPkiDir, "ca.crt"))
	if err != nil {
		if !os.IsNotExist(err) {
			reportOVPNCRL(now, "ca.crt cannot be read, so the crl cannot be reissued: %v", err)
		}
		return
	}
	trouble := ovpnCRLTrouble(crlPEM, now)
	if trouble == "" {
		// Nothing to renew, so a problem that comes back later is news again.
		ovpnCRLReportedAt = time.Time{}
		return
	}
	// Until now the card's warning was the only sign of a renewal that could
	// not even be attempted, and the panel renews quietly, so there was
	// nothing to tell the difference from a panel that never tried (#1747).
	if why := ovpnCRLUnsignable(caPEM, now); why != "" {
		reportOVPNCRL(now, "%s, and %s", trouble, why)
		return
	}
	if !ovpnCRLFailedAt.IsZero() && now.Sub(ovpnCRLFailedAt) < ovpnCRLRetry {
		return
	}
	if easyrsaBin() == "" {
		reportOVPNCRL(now, "%s, and easy-rsa is not installed, so it cannot be reissued", trouble)
		return
	}
	if !uciSectionExists("openvpn." + ovpnSection) {
		// A PKI without the panel's server section belongs to a server
		// somebody set up by hand. Not ours to reissue, and not ours to
		// complain about either.
		return
	}
	if err := easyrsa("gen-crl"); err != nil {
		ovpnCRLFailedAt = now
		log.Printf("netgrip: openvpn crl renewal: %v", err)
		return
	}
	if needsRenewal() {
		ovpnCRLFailedAt = now
		log.Printf("netgrip: openvpn crl renewal: the new crl is still short-lived")
		return
	}
	ovpnCRLFailedAt, ovpnCRLReportedAt = time.Time{}, time.Time{}
	log.Printf("netgrip: openvpn crl renewed")
}
