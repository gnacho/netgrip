package modules

import (
	"crypto/x509"
	"encoding/pem"
	"os"
)

// ovpnCertNotAfter returns when the certificate in a PEM file expires, in
// unix seconds, and 0 when there is none to read. easy-rsa writes the text
// dump of openssl before the PEM block, which Decode skips.
func ovpnCertNotAfter(path string) int64 {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	block, _ := pem.Decode(data)
	if block == nil {
		return 0
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return 0
	}
	return cert.NotAfter.Unix()
}

// ovpnCRLNotAfter returns when the CRL expires, in unix seconds. A file that
// is there and gives no date is reported as unreadable: OpenVPN refuses every
// client with it, the same as with an expired one. A missing file is neither,
// that is a PKI still to be built.
func ovpnCRLNotAfter(path string) (notAfter int64, unreadable bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, !os.IsNotExist(err)
	}
	block, _ := pem.Decode(data)
	if block == nil {
		return 0, true
	}
	crl, err := x509.ParseRevocationList(block.Bytes)
	if err != nil {
		return 0, true
	}
	if crl.NextUpdate.IsZero() {
		// nextUpdate is optional, and without it the list has no end.
		return 0, false
	}
	return crl.NextUpdate.Unix(), false
}
