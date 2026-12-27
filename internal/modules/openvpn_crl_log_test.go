package modules

import (
	"bytes"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// ovpnLog captures what the maintenance writes while a test runs.
func ovpnLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	old := log.Writer()
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(old) })
	return &buf
}

// ovpnLines are the lines the openvpn maintenance wrote.
func ovpnLines(buf *bytes.Buffer) []string {
	var out []string
	for _, line := range strings.Split(buf.String(), "\n") {
		if strings.Contains(line, "openvpn") {
			out = append(out, line)
		}
	}
	return out
}

func TestOVPNCRLTrouble(t *testing.T) {
	created := time.Date(2026, 8, 24, 12, 0, 0, 0, time.UTC)
	ca := newTestCA(t, created)
	for _, tc := range []struct {
		name string
		crl  []byte
		now  time.Time
		want string
	}{
		{"ten years, just issued", ca.crl(t, created, 3650*day), created, ""},
		{"ten years, a year and a day left", ca.crl(t, created, 3650*day), created.Add(3284 * day), ""},
		{"ten years, under a year left", ca.crl(t, created, 3650*day), created.Add(3286 * day), "the crl expires on 2036-08-21"},
		{"easy-rsa default", ca.crl(t, created, 180*day), created, "the crl expires on 2027-02-20"},
		{"expired", ca.crl(t, created, 180*day), created.Add(181 * day), "the crl expired on 2027-02-20"},
		{"issued by a clock running ahead", ca.crl(t, created.Add(2000*day), 3650*day), created.Add(30 * day), "the crl is dated 2032-02-14, which is in the future"},
		{"corrupt", []byte("-----BEGIN X509 CRL-----\nAAAA\n-----END X509 CRL-----\n"), created, "crl.pem cannot be parsed"},
		{"not a pem", []byte("garbage"), created, "crl.pem is not a crl"},
		{"empty", nil, created, "crl.pem is not a crl"},
	} {
		if got := ovpnCRLTrouble(tc.crl, tc.now); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestOVPNCRLUnsignable(t *testing.T) {
	created := time.Date(2026, 8, 24, 12, 0, 0, 0, time.UTC)
	ca := newTestCA(t, created)
	for _, tc := range []struct {
		name string
		ca   []byte
		now  time.Time
		want string
	}{
		{"inside the window", ca.pem, created.Add(day), ""},
		{"the last day", ca.pem, created.Add(3649 * day), ""},
		{"expired", ca.pem, created.Add(3651 * day), "the ca expired on 2036-08-21 by the router clock (2036-08-22), so the crl cannot be reissued until the pki is rebuilt"},
		{"clock at the epoch", ca.pem, time.Unix(0, 0), "the router clock (1970-01-01) is before the ca became valid (2026-08-24), so the crl was not checked"},
		{"not a pem", []byte("garbage"), created, "ca.crt is not a certificate, so the crl cannot be reissued"},
		{"corrupt", []byte("-----BEGIN CERTIFICATE-----\nAAAA\n-----END CERTIFICATE-----\n"), created, "ca.crt cannot be parsed, so the crl cannot be reissued"},
	} {
		if got := ovpnCRLUnsignable(tc.ca, tc.now); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

// The panel renews the CRL quietly, so when it cannot even try there used to
// be nothing in the log at all: the warning on the card was the only sign,
// and it does not say why (#1747).
func TestARenewalThatCannotRunSaysWhy(t *testing.T) {
	t.Run("the ca expired", func(t *testing.T) {
		// A CA from eleven years ago is past the ten years easy-rsa gives it,
		// and the CRL it signed cannot be replaced: that needs a new PKI.
		created := time.Now().Add(-11 * 365 * day)
		ca := newTestCA(t, created)
		_, runs := ovpnCRLFixture(t, ca, ca.crl(t, created, 180*day), true)
		buf := ovpnLog(t)
		refreshOVPNCRL()
		lines := ovpnLines(buf)
		if len(lines) != 1 {
			t.Fatalf("wrote %d lines, want 1: %q", len(lines), lines)
		}
		for _, want := range []string{"the crl expired on", "the ca expired on", "the pki is rebuilt"} {
			if !strings.Contains(lines[0], want) {
				t.Errorf("the line does not say %q: %s", want, lines[0])
			}
		}
		if n := runs(); n != 0 {
			t.Errorf("gen-crl ran %d times with an expired ca", n)
		}
	})

	t.Run("easy-rsa is not installed", func(t *testing.T) {
		created := time.Now().Add(-170 * day)
		ca := newTestCA(t, created)
		ovpnCRLFixture(t, ca, ca.crl(t, created, 180*day), true)
		t.Setenv("PATH", t.TempDir())
		old := easyrsaExtraPaths
		easyrsaExtraPaths = nil
		t.Cleanup(func() { easyrsaExtraPaths = old })
		buf := ovpnLog(t)
		refreshOVPNCRL()
		lines := ovpnLines(buf)
		if len(lines) != 1 {
			t.Fatalf("wrote %d lines, want 1: %q", len(lines), lines)
		}
		for _, want := range []string{"the crl expires on", "easy-rsa is not installed"} {
			if !strings.Contains(lines[0], want) {
				t.Errorf("the line does not say %q: %s", want, lines[0])
			}
		}
		// The retry of gen-crl is for a gen-crl that ran and did not help.
		// Nothing ran here, so nothing is waiting on that clock.
		if !ovpnCRLFailedAt.IsZero() {
			t.Error("a missing easy-rsa was treated as a failed renewal")
		}
	})

	t.Run("the crl cannot be read", func(t *testing.T) {
		created := time.Now().Add(-170 * day)
		ca := newTestCA(t, created)
		pki, _ := ovpnCRLFixture(t, ca, nil, true)
		// A directory where the file goes, so the read fails the same way for
		// everybody: a chmod would still be readable for the root the panel
		// runs as, and the suite does not run as root.
		if err := os.Mkdir(filepath.Join(pki, "crl.pem"), 0o755); err != nil {
			t.Fatal(err)
		}
		buf := ovpnLog(t)
		refreshOVPNCRL()
		lines := ovpnLines(buf)
		if len(lines) != 1 || !strings.Contains(lines[0], "crl.pem cannot be read") {
			t.Fatalf("wrote %q, want one line about an unreadable crl.pem", lines)
		}
	})

	t.Run("the ca cannot be read", func(t *testing.T) {
		created := time.Now().Add(-170 * day)
		ca := newTestCA(t, created)
		pki, _ := ovpnCRLFixture(t, ca, ca.crl(t, created, 180*day), true)
		if err := os.Remove(filepath.Join(pki, "ca.crt")); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(filepath.Join(pki, "ca.crt"), 0o755); err != nil {
			t.Fatal(err)
		}
		buf := ovpnLog(t)
		refreshOVPNCRL()
		lines := ovpnLines(buf)
		if len(lines) != 1 || !strings.Contains(lines[0], "ca.crt cannot be read") {
			t.Fatalf("wrote %q, want one line about an unreadable ca.crt", lines)
		}
	})
}

// The check rides the hourly tick, and none of these reasons goes away on its
// own, so the line has to be spaced or it fills the log by itself.
func TestTheReasonIsLoggedOncePerDayAndNotPerHour(t *testing.T) {
	created := time.Now().Add(-11 * 365 * day)
	ca := newTestCA(t, created)
	ovpnCRLFixture(t, ca, ca.crl(t, created, 180*day), true)
	buf := ovpnLog(t)
	for range 24 {
		refreshOVPNCRL()
	}
	if lines := ovpnLines(buf); len(lines) != 1 {
		t.Fatalf("wrote %d lines in a day of checks, want 1: %q", len(lines), lines)
	}
	ovpnCRLReportedAt = time.Now().Add(-ovpnCRLRetry - time.Minute)
	refreshOVPNCRL()
	if lines := ovpnLines(buf); len(lines) != 2 {
		t.Fatalf("wrote %d lines after the wait, want 2: %q", len(lines), lines)
	}
}

// What is not news: a PKI still to be built, a CRL that is fine, and a server
// somebody set up by hand, whose PKI the panel does not reissue and must not
// complain about either.
func TestWhatIsNotWorthALine(t *testing.T) {
	created := time.Now().Add(-170 * day)
	ca := newTestCA(t, created)
	for name, setup := range map[string]func(t *testing.T){
		"no crl yet": func(t *testing.T) { ovpnCRLFixture(t, ca, nil, true) },
		"a crl that is fine": func(t *testing.T) {
			ovpnCRLFixture(t, ca, ca.crl(t, created, 3650*day), true)
		},
		"a server set up by hand": func(t *testing.T) {
			ovpnCRLFixture(t, ca, ca.crl(t, created, 180*day), false)
		},
	} {
		t.Run(name, func(t *testing.T) {
			setup(t)
			buf := ovpnLog(t)
			refreshOVPNCRL()
			if lines := ovpnLines(buf); len(lines) != 0 {
				t.Fatalf("wrote %q", lines)
			}
		})
	}
}

// A CRL that is fine again clears the spacing too - it may have been replaced
// from LuCI, or the clock may have been the whole problem - so the next
// reason is reported at once instead of up to a day later.
func TestACRLThatIsFineAgainForgetsTheLastReason(t *testing.T) {
	created := time.Now().Add(-170 * day)
	ca := newTestCA(t, created)
	ovpnCRLFixture(t, ca, ca.crl(t, created, 3650*day), true)
	ovpnCRLReportedAt = time.Now()
	refreshOVPNCRL()
	if !ovpnCRLReportedAt.IsZero() {
		t.Error("a crl that is fine left the spacing of the reasons in place")
	}
}

// A renewal that works clears the spacing, so the next problem is reported at
// once instead of up to a day later.
func TestARenewalThatWorksForgetsTheLastReason(t *testing.T) {
	created := time.Now().Add(-170 * day)
	ca := newTestCA(t, created)
	pki, runs := ovpnCRLFixture(t, ca, ca.crl(t, created, 180*day), true)
	writePKI(t, pki, "new.pem", ca.crl(t, time.Now().Add(-time.Minute), 3650*day))
	ovpnCRLReportedAt = time.Now()

	buf := ovpnLog(t)
	refreshOVPNCRL()
	if n := runs(); n != 1 {
		t.Fatalf("gen-crl ran %d times, want 1", n)
	}
	if !ovpnCRLReportedAt.IsZero() {
		t.Error("the renewal did not clear the spacing of the reasons")
	}
	if lines := ovpnLines(buf); len(lines) != 1 || !strings.Contains(lines[0], "renewed") {
		t.Fatalf("wrote %q, want one line about the renewal", lines)
	}
}
