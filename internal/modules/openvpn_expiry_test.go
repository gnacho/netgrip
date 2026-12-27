package modules

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/json"
	"encoding/pem"
	"errors"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// issued signs a certificate the way easy-rsa leaves it in pki/issued: the
// text dump of openssl first, the PEM block after it.
func (ca testCA) issued(t *testing.T, name string, notAfter time.Time) []byte {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.CreateCertificate(rand.Reader, &x509.Certificate{
		SerialNumber: big.NewInt(2),
		Subject:      pkix.Name{CommonName: name},
		NotBefore:    ca.cert.NotBefore,
		NotAfter:     notAfter,
	}, ca.cert, &key.PublicKey, ca.key)
	if err != nil {
		t.Fatal(err)
	}
	dump := "Certificate:\n    Data:\n        Version: 3 (0x2)\n        Subject: CN=" + name + "\n"
	return append([]byte(dump), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})...)
}

// ovpnExpiryJSON is the part of GET /api/openvpn the card reads its dates
// from, decoded by its JSON names.
type ovpnExpiryJSON struct {
	Clients []struct {
		Name     string `json:"name"`
		NotAfter int64  `json:"not_after"`
	} `json:"clients"`
	CANotAfter     int64 `json:"ca_not_after"`
	ServerNotAfter int64 `json:"server_not_after"`
	CRLNotAfter    int64 `json:"crl_not_after"`
	CRLUnreadable  bool  `json:"crl_unreadable"`
}

// probeOVPNExpiry runs the probe over a temporary PKI on a host with no uci,
// and returns the JSON it serves along with its decoded dates.
func probeOVPNExpiry(t *testing.T, files map[string][]byte) (string, ovpnExpiryJSON) {
	t.Helper()
	pki := fakeEasyrsa(t, "")
	SetUciExecForTest(t, func(...string) ([]byte, error) { return nil, errors.New("entry not found") })
	if err := os.Mkdir(filepath.Join(pki, "issued"), 0o700); err != nil {
		t.Fatal(err)
	}
	for name, data := range files {
		writePKI(t, pki, name, data)
	}
	raw, err := json.Marshal(ProbeOVPN())
	if err != nil {
		t.Fatal(err)
	}
	var got ovpnExpiryJSON
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	return string(raw), got
}

func TestProbeOVPNReportsWhenEachPieceExpires(t *testing.T) {
	created := time.Date(2026, 8, 24, 12, 0, 0, 0, time.UTC)
	ca := newTestCA(t, created)
	server, alice, crl := created.Add(825*day), created.Add(3650*day), created.Add(180*day)
	raw, got := probeOVPNExpiry(t, map[string][]byte{
		"ca.crt":            ca.pem,
		"issued/server.crt": ca.issued(t, "server", server),
		"issued/alice.crt":  ca.issued(t, "alice", alice),
		"issued/bob.crt":    []byte("garbage"),
		"crl.pem":           ca.crl(t, created, 180*day),
	})

	if want := created.Add(3650 * day).Unix(); got.CANotAfter != want {
		t.Errorf("ca_not_after = %d, want %d", got.CANotAfter, want)
	}
	if got.ServerNotAfter != server.Unix() {
		t.Errorf("server_not_after = %d, want %d", got.ServerNotAfter, server.Unix())
	}
	if got.CRLNotAfter != crl.Unix() {
		t.Errorf("crl_not_after = %d, want %d", got.CRLNotAfter, crl.Unix())
	}
	if got.CRLUnreadable || strings.Contains(raw, "crl_unreadable") {
		t.Errorf("a good crl is reported as unreadable: %s", raw)
	}
	clients := map[string]int64{}
	for _, c := range got.Clients {
		clients[c.Name] = c.NotAfter
	}
	if len(clients) != 2 || clients["alice"] != alice.Unix() {
		t.Errorf("clients = %v, want alice until %d and bob", clients, alice.Unix())
	}
	// A certificate that cannot be read stays in the list, so it can still be
	// revoked, and carries no date.
	if date, listed := clients["bob"]; !listed || date != 0 {
		t.Errorf("bob: listed = %v, not_after = %d, want listed without a date", listed, date)
	}
}

// A CRL that does not parse is a warning on the card, not a failed request:
// the rest of the state still has to come through.
func TestProbeOVPNFlagsACRLItCannotRead(t *testing.T) {
	created := time.Date(2026, 8, 24, 12, 0, 0, 0, time.UTC)
	ca := newTestCA(t, created)
	for _, tc := range []struct {
		name       string
		crl        []byte
		unreadable bool
	}{
		{"not a pem", []byte("garbage"), true},
		{"corrupt", []byte("-----BEGIN X509 CRL-----\nAAAA\n-----END X509 CRL-----\n"), true},
		{"empty", []byte{}, true},
		{"missing", nil, false},
	} {
		files := map[string][]byte{
			"ca.crt":           ca.pem,
			"issued/alice.crt": ca.issued(t, "alice", created.Add(825*day)),
		}
		if tc.crl != nil {
			files["crl.pem"] = tc.crl
		}
		raw, got := probeOVPNExpiry(t, files)
		if got.CRLUnreadable != tc.unreadable {
			t.Errorf("%s: crl_unreadable = %v, want %v", tc.name, got.CRLUnreadable, tc.unreadable)
		}
		if strings.Contains(raw, "crl_not_after") {
			t.Errorf("%s: a crl without a date carries one: %s", tc.name, raw)
		}
		if got.CANotAfter == 0 || len(got.Clients) != 1 || got.Clients[0].NotAfter == 0 {
			t.Errorf("%s: the rest of the state was lost: %s", tc.name, raw)
		}
	}
}

// Before there is a PKI the dates are left out, so an older client of the API
// sees the same payload as before.
func TestProbeOVPNWithoutPKIHasNoDates(t *testing.T) {
	raw, _ := probeOVPNExpiry(t, nil)
	for _, key := range []string{"ca_not_after", "server_not_after", "crl_not_after", "crl_unreadable", "not_after"} {
		if strings.Contains(raw, key) {
			t.Errorf("%s in the state of a router with no PKI: %s", key, raw)
		}
	}
}

// nextUpdate is optional in a CRL. One without it never expires, which is not
// the same as one that expired at the start of the calendar.
func TestProbeOVPNCRLWithoutNextUpdateHasNoDate(t *testing.T) {
	sha256WithECDSA := pkix.AlgorithmIdentifier{Algorithm: asn1.ObjectIdentifier{1, 2, 840, 10045, 4, 3, 2}}
	der, err := asn1.Marshal(struct {
		TBS struct {
			Version    int
			Signature  pkix.AlgorithmIdentifier
			Issuer     pkix.RDNSequence
			ThisUpdate time.Time `asn1:"utc"`
		}
		Algorithm pkix.AlgorithmIdentifier
		Signature asn1.BitString
	}{
		TBS: struct {
			Version    int
			Signature  pkix.AlgorithmIdentifier
			Issuer     pkix.RDNSequence
			ThisUpdate time.Time `asn1:"utc"`
		}{1, sha256WithECDSA, pkix.Name{CommonName: "Easy-RSA CA"}.ToRDNSequence(), time.Date(2026, 8, 24, 12, 0, 0, 0, time.UTC)},
		Algorithm: sha256WithECDSA,
		Signature: asn1.BitString{Bytes: []byte{0}, BitLength: 8},
	})
	if err != nil {
		t.Fatal(err)
	}
	if crl, err := x509.ParseRevocationList(der); err != nil || !crl.NextUpdate.IsZero() {
		t.Fatalf("the fixture is not a crl without nextUpdate: %v", err)
	}
	ca := newTestCA(t, time.Date(2026, 8, 24, 12, 0, 0, 0, time.UTC))
	raw, got := probeOVPNExpiry(t, map[string][]byte{
		"ca.crt":  ca.pem,
		"crl.pem": pem.EncodeToMemory(&pem.Block{Type: "X509 CRL", Bytes: der}),
	})
	if got.CANotAfter == 0 || strings.Contains(raw, "crl_not_after") || got.CRLUnreadable {
		t.Fatalf("want the date of the CA and a readable crl without one: %s", raw)
	}
}
