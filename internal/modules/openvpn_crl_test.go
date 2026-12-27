package modules

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeEasyrsa puts an easyrsa in PATH that runs script, and points the module
// at a temporary PKI. It returns the PKI directory.
func fakeEasyrsa(t *testing.T, script string) string {
	t.Helper()
	bin, dir := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "easyrsa"), []byte("#!/bin/sh\n"+script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	oldDir, oldPki := ovpnEasyrsaDir, ovpnPkiDir
	ovpnEasyrsaDir, ovpnPkiDir = dir, filepath.Join(dir, "pki")
	t.Cleanup(func() { ovpnEasyrsaDir, ovpnPkiDir = oldDir, oldPki })
	if err := os.Mkdir(ovpnPkiDir, 0o755); err != nil {
		t.Fatal(err)
	}
	return ovpnPkiDir
}

// easy-rsa gives a CRL 180 days unless told otherwise, and an expired CRL
// locks out every client. It has to last as long as the CA (#1582).
func TestEasyrsaCRLLastsAsLongAsTheCA(t *testing.T) {
	t.Setenv("EASYRSA_CRL_DAYS", "7")
	pki := fakeEasyrsa(t, `printf '%s|%s|%s' "$*" "$EASYRSA_PKI" "$EASYRSA_CRL_DAYS" > "$EASYRSA_PKI/call"`)
	if err := easyrsa("gen-crl"); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(pki, "call"))
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Join([]string{"--batch gen-crl", pki, "3650"}, "|")
	if string(got) != want {
		t.Fatalf("easyrsa ran with %q, want %q", got, want)
	}
}

const day = 24 * time.Hour

// testCA issues CRLs for a CA created at a given date and valid for ten years,
// which is what easy-rsa builds.
type testCA struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
	pem  []byte
}

func newTestCA(t *testing.T, created time.Time) testCA {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "Easy-RSA CA"},
		NotBefore:             created,
		NotAfter:              created.Add(3650 * day),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return testCA{cert, key, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})}
}

func (ca testCA) crl(t *testing.T, issued time.Time, validFor time.Duration) []byte {
	t.Helper()
	der, err := x509.CreateRevocationList(rand.Reader, &x509.RevocationList{
		Number:     big.NewInt(1),
		ThisUpdate: issued,
		NextUpdate: issued.Add(validFor),
	}, ca.cert, ca.key)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "X509 CRL", Bytes: der})
}

func TestOVPNCRLNeedsRenewal(t *testing.T) {
	created := time.Date(2026, 8, 24, 12, 0, 0, 0, time.UTC)
	ca := newTestCA(t, created)
	halfYear := ca.crl(t, created, 180*day)
	tenYears := ca.crl(t, created, 3650*day)
	fromTheFuture := ca.crl(t, created.Add(2000*day), 3650*day)

	for _, tc := range []struct {
		name string
		crl  []byte
		ca   []byte
		now  time.Time
		want bool
	}{
		{"ten years, just issued", tenYears, ca.pem, created, false},
		{"ten years, a year and a day left", tenYears, ca.pem, created.Add(3284 * day), false},
		{"ten years, under a year left", tenYears, ca.pem, created.Add(3286 * day), true},
		{"easy-rsa default, just issued", halfYear, ca.pem, created, true},
		{"easy-rsa default, about to expire", halfYear, ca.pem, created.Add(179 * day), true},
		{"easy-rsa default, expired", halfYear, ca.pem, created.Add(181 * day), true},
		{"clock before the CA", halfYear, ca.pem, created.Add(-900 * day), false},
		{"clock at the epoch", halfYear, ca.pem, time.Unix(0, 0), false},
		{"clock after the CA", halfYear, ca.pem, created.Add(3651 * day), false},
		{"issued by a clock running ahead", fromTheFuture, ca.pem, created.Add(30 * day), true},
		{"corrupt crl", []byte("-----BEGIN X509 CRL-----\nAAAA\n-----END X509 CRL-----\n"), ca.pem, created, true},
		{"not a pem", []byte("garbage"), ca.pem, created, true},
		{"not a pem, clock before the CA", []byte("garbage"), ca.pem, created.Add(-900 * day), false},
		{"empty crl", nil, ca.pem, created, true},
		{"corrupt ca", halfYear, []byte("garbage"), created, false},
	} {
		if got := ovpnCRLNeedsRenewal(tc.crl, tc.ca, tc.now); got != tc.want {
			t.Errorf("%s: needs renewal = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// ovpnCRLFixture builds a PKI whose easyrsa counts its runs in the returned
// file and installs new.pem as the CRL when there is one.
func ovpnCRLFixture(t *testing.T, ca testCA, crl []byte, section bool) (pki string, runs func() int) {
	t.Helper()
	pki = fakeEasyrsa(t, `echo "$*" >> "$EASYRSA_PKI/runs"
[ -f "$EASYRSA_PKI/new.pem" ] || { echo "no passphrase" >&2; exit 1; }
cp "$EASYRSA_PKI/new.pem" "$EASYRSA_PKI/crl.pem"
`)
	ovpnCRLFailedAt, ovpnCRLReportedAt = time.Time{}, time.Time{}
	t.Cleanup(func() { ovpnCRLFailedAt, ovpnCRLReportedAt = time.Time{}, time.Time{} })
	SetUciExecForTest(t, func(...string) ([]byte, error) {
		if section {
			return []byte("openvpn\n"), nil
		}
		return nil, errors.New("entry not found")
	})
	writePKI(t, pki, "ca.crt", ca.pem)
	if crl != nil {
		writePKI(t, pki, "crl.pem", crl)
	}
	return pki, func() int {
		out, err := os.ReadFile(filepath.Join(pki, "runs"))
		if err != nil {
			return 0
		}
		if n := strings.Count(string(out), "--batch gen-crl\n"); n == strings.Count(string(out), "\n") {
			return n
		}
		t.Fatalf("easyrsa ran something other than gen-crl:\n%s", out)
		return 0
	}
}

func writePKI(t *testing.T, pki, name string, data []byte) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(pki, name), data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestRefreshOVPNCRLRenewsOnce(t *testing.T) {
	created := time.Now().Add(-170 * day)
	ca := newTestCA(t, created)
	pki, runs := ovpnCRLFixture(t, ca, ca.crl(t, created, 180*day), true)
	renewed := ca.crl(t, time.Now().Add(-time.Minute), 3650*day)
	writePKI(t, pki, "new.pem", renewed)

	refreshOVPNCRL()
	refreshOVPNCRL()
	if n := runs(); n != 1 {
		t.Fatalf("gen-crl ran %d times, want 1", n)
	}
	got, err := os.ReadFile(filepath.Join(pki, "crl.pem"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(renewed) {
		t.Fatal("crl.pem was not replaced")
	}
}

// A gen-crl that fails, or that does not leave a longer CRL, must not be
// repeated on every check.
func TestRefreshOVPNCRLBacksOff(t *testing.T) {
	created := time.Now().Add(-170 * day)
	ca := newTestCA(t, created)
	short := ca.crl(t, created, 180*day)
	for name, result := range map[string][]byte{"gen-crl fails": nil, "still short": short} {
		t.Run(name, func(t *testing.T) {
			pki, runs := ovpnCRLFixture(t, ca, short, true)
			if result != nil {
				writePKI(t, pki, "new.pem", result)
			}
			refreshOVPNCRL()
			refreshOVPNCRL()
			if n := runs(); n != 1 {
				t.Fatalf("gen-crl ran %d times in a row, want 1", n)
			}
			ovpnCRLFailedAt = time.Now().Add(-ovpnCRLRetry - time.Minute)
			refreshOVPNCRL()
			if n := runs(); n != 2 {
				t.Fatalf("gen-crl ran %d times after the wait, want 2", n)
			}
		})
	}
}

func TestRefreshOVPNCRLLeavesTheRestAlone(t *testing.T) {
	created := time.Now().Add(-170 * day)
	ca := newTestCA(t, created)
	short := ca.crl(t, created, 180*day)

	t.Run("no crl", func(t *testing.T) {
		_, runs := ovpnCRLFixture(t, ca, nil, true)
		refreshOVPNCRL()
		if n := runs(); n != 0 {
			t.Fatalf("gen-crl ran %d times without a crl", n)
		}
	})
	t.Run("server not configured", func(t *testing.T) {
		_, runs := ovpnCRLFixture(t, ca, short, false)
		refreshOVPNCRL()
		if n := runs(); n != 0 {
			t.Fatalf("gen-crl ran %d times without our server", n)
		}
	})
	t.Run("no easy-rsa", func(t *testing.T) {
		ovpnCRLFixture(t, ca, short, true)
		t.Setenv("PATH", t.TempDir())
		old := easyrsaExtraPaths
		easyrsaExtraPaths = nil
		t.Cleanup(func() { easyrsaExtraPaths = old })
		refreshOVPNCRL()
		if !ovpnCRLFailedAt.IsZero() {
			t.Fatal("a missing easy-rsa was treated as a failure")
		}
	})
	t.Run("good crl does not fork", func(t *testing.T) {
		_, runs := ovpnCRLFixture(t, ca, ca.crl(t, created, 3650*day), true)
		SetUciExecForTest(t, func(...string) ([]byte, error) {
			t.Error("uci ran for a crl that is fine")
			return nil, nil
		})
		refreshOVPNCRL()
		if n := runs(); n != 0 {
			t.Fatalf("gen-crl ran %d times for a crl that is fine", n)
		}
	})
}

// The check has to ride the hourly tick: a router that is never restarted
// would otherwise reach the expiry anyway.
func TestHourlyMaintenanceRenewsTheCRL(t *testing.T) {
	oldDir := snapshotDir
	snapshotDir = t.TempDir()
	t.Cleanup(func() { snapshotDir = oldDir })
	if err := os.Mkdir(filepath.Join(snapshotDir, "20261211-120000"), 0o755); err != nil {
		t.Fatal(err)
	}
	created := time.Now().Add(-170 * day)
	ca := newTestCA(t, created)
	pki, runs := ovpnCRLFixture(t, ca, ca.crl(t, created, 180*day), true)
	writePKI(t, pki, "new.pem", ca.crl(t, time.Now().Add(-time.Minute), 3650*day))

	hourlyMaintenance(time.Now())
	if n := runs(); n != 1 {
		t.Fatalf("gen-crl ran %d times, want 1", n)
	}
}

// A renewal that read the index before a revocation and wrote the CRL after it
// would let the revoked client back in.
func TestEasyrsaRunsOneAtATime(t *testing.T) {
	fakeEasyrsa(t, `mkdir "$EASYRSA_PKI/busy" || exit 1
sleep 0.2
rmdir "$EASYRSA_PKI/busy"
`)
	errs := make(chan error, 2)
	for range 2 {
		go func() { errs <- easyrsa("gen-crl") }()
	}
	for range 2 {
		if err := <-errs; err != nil {
			t.Errorf("two easyrsa runs overlapped: %v", err)
		}
	}
}
