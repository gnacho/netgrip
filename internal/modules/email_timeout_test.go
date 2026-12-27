package modules

import (
	"bufio"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

// trustTestCert returns a certificate valid for 127.0.0.1 and makes SendEmail
// trust it for the duration of the test.
func trustTestCert(t *testing.T) *tls.Config {
	t.Helper()
	srv := httptest.NewTLSServer(nil)
	t.Cleanup(srv.Close)
	old := smtpRootCAs
	smtpRootCAs = x509.NewCertPool()
	smtpRootCAs.AddCert(srv.Certificate())
	t.Cleanup(func() { smtpRootCAs = old })
	return &tls.Config{Certificates: srv.TLS.Certificates}
}

// stalledSMTP accepts connections, runs talk on each one and then keeps it
// open without another word until the test ends.
func stalledSMTP(t *testing.T, talk func(net.Conn)) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	stop := make(chan struct{})
	t.Cleanup(func() { close(stop); _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				talk(conn)
				<-stop
			}()
		}
	}()
	return ln.Addr().(*net.TCPAddr).Port
}

// sendWithin fails the test, instead of hanging it, when SendEmail does not
// come back.
func sendWithin(t *testing.T, limit time.Duration, security string, port int) error {
	t.Helper()
	done := make(chan error, 1)
	go func() {
		done <- SendEmail(EmailConfig{
			Host: "127.0.0.1", Port: port, Security: security,
			From: "router@example", To: "yo@example",
		}, "subject", "body")
	}()
	select {
	case err := <-done:
		return err
	case <-time.After(limit):
		t.Fatalf("SendEmail still blocked after %s", limit)
		return nil
	}
}

// A server that accepts the connection and stops talking costs the deadline,
// not the sender: notifyAll runs inside the monitor loop and before the
// self-update restart (#1581).
func TestSendEmailGivesUpOnAStalledServer(t *testing.T) {
	serverTLS := trustTestCert(t)
	oldTimeout := smtpTimeout
	smtpTimeout = 200 * time.Millisecond
	t.Cleanup(func() { smtpTimeout = oldTimeout })

	silent := func(net.Conn) {}
	handshake := func(conn net.Conn) { _ = tls.Server(conn, serverTLS).Handshake() }
	offerStartTLS := func(conn net.Conn) {
		r := bufio.NewReader(conn)
		fmt.Fprint(conn, "220 fake ESMTP\r\n")
		_, _ = r.ReadString('\n') // EHLO
		fmt.Fprint(conn, "250-fake\r\n250 STARTTLS\r\n")
		_, _ = r.ReadString('\n') // STARTTLS
		fmt.Fprint(conn, "220 go ahead\r\n")
	}

	cases := []struct {
		name, security string
		talk           func(net.Conn)
	}{
		{"none, no greeting", "none", silent},
		{"starttls, no greeting", "starttls", silent},
		{"starttls, silent after the upgrade", "starttls", func(conn net.Conn) { offerStartTLS(conn); handshake(conn) }},
		{"tls, no handshake", "tls", silent},
		{"tls, no greeting", "tls", handshake},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := sendWithin(t, 3*time.Second, c.security, stalledSMTP(t, c.talk))
			if !errors.Is(err, os.ErrDeadlineExceeded) {
				t.Fatalf("err = %v, want the deadline", err)
			}
		})
	}
}

// Connecting has its own, shorter limit in the three modes.
func TestSendEmailLimitsTheDial(t *testing.T) {
	old := smtpDialTimeout
	smtpDialTimeout = time.Nanosecond
	t.Cleanup(func() { smtpDialTimeout = old })

	for _, security := range []string{"none", "starttls", "tls"} {
		t.Run(security, func(t *testing.T) {
			err := sendWithin(t, 3*time.Second, security, stalledSMTP(t, func(net.Conn) {}))
			var netErr net.Error
			if !errors.As(err, &netErr) || !netErr.Timeout() || !strings.Contains(err.Error(), "dial") {
				t.Fatalf("err = %v, want a dial timeout", err)
			}
		})
	}
}

// A healthy implicit TLS server still gets the message.
func TestSendEmailDeliversOverImplicitTLS(t *testing.T) {
	serverTLS := trustTestCert(t)
	plain, received := fakeSMTP(t)
	port := stalledSMTP(t, func(conn net.Conn) {
		backend, err := net.Dial("tcp", plain)
		if err != nil {
			return
		}
		defer backend.Close()
		front := tls.Server(conn, serverTLS)
		go func() { _, _ = io.Copy(backend, front) }()
		_, _ = io.Copy(front, backend)
	})

	if err := sendWithin(t, 10*time.Second, "tls", port); err != nil {
		t.Fatalf("SendEmail: %v", err)
	}
	if !strings.Contains(*received, "Subject: subject") {
		t.Fatalf("message = %q", *received)
	}
}
