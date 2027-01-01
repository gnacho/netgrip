package modules

import (
	"bufio"
	"net"
	"path/filepath"
	"strings"
	"testing"
)

// The stored password is never returned and an empty field keeps it (#963).
func TestEmailConfigKeepsThePasswordWithoutReturningIt(t *testing.T) {
	t.Cleanup(SetEmailPathForTest(filepath.Join(t.TempDir(), "email.json")))

	if err := SaveEmailConfig(EmailConfig{
		Enabled: true, Host: "smtp.example", Security: "starttls",
		From: "router@example", To: "yo@example", Password: "secreto",
	}); err != nil {
		t.Fatalf("save: %v", err)
	}

	probe := ProbeEmailConfig()
	if probe.Password != "" {
		t.Fatal("the probe returned the password")
	}
	if !probe.HasPassword {
		t.Fatal("the probe should say a password is stored")
	}

	// Saving other fields with an empty password keeps the stored one.
	if err := SaveEmailConfig(EmailConfig{
		Enabled: true, Host: "smtp.example", Port: 587, Security: "starttls",
		From: "router@example", To: "otro@example",
	}); err != nil {
		t.Fatalf("save: %v", err)
	}
	if got := LoadEmailConfig().Password; got != "secreto" {
		t.Fatalf("stored password = %q, want the previous one", got)
	}
	if got := LoadEmailConfig().To; got != "otro@example" {
		t.Fatalf("recipient = %q", got)
	}
}

// The stored password belongs to the server it was entered for.
func TestEmailPasswordIsNotCarriedToAnotherServer(t *testing.T) {
	t.Cleanup(SetEmailPathForTest(filepath.Join(t.TempDir(), "email.json")))
	cfg := EmailConfig{Host: "smtp.example.com", From: "a@example.com", To: "b@example.com", User: "a", Password: "stored"}
	if err := SaveEmailConfig(cfg); err != nil {
		t.Fatal(err)
	}
	cfg.Password = ""
	cfg.Host = " SMTP.example.com "
	if err := SaveEmailConfig(cfg); err != nil {
		t.Fatal(err)
	}
	if got := LoadEmailConfig().Password; got != "stored" {
		t.Fatalf("password for the same server = %q, want it kept", got)
	}
	cfg.Host = "smtp.example.net"
	if err := SaveEmailConfig(cfg); err != nil {
		t.Fatal(err)
	}
	if got := LoadEmailConfig().Password; got != "" {
		t.Fatalf("password after changing the server = %q, want none", got)
	}
}

func TestEmailConfigRejectsIncompleteSettings(t *testing.T) {
	t.Cleanup(SetEmailPathForTest(filepath.Join(t.TempDir(), "email.json")))
	cases := []EmailConfig{
		{From: "a@b", To: "c@d"},    // no host
		{Host: "smtp", To: "c@d"},   // no sender
		{Host: "smtp", From: "a@b"}, // no recipient
		{Host: "smtp", From: "a@b", To: "c@d", Security: "ssl"},
	}
	for i, cfg := range cases {
		if err := ValidateEmailConfig(cfg); err == nil {
			t.Fatalf("case %d was accepted: %+v", i, cfg)
		}
	}
}

// fakeSMTP speaks just enough SMTP for net/smtp with security=none and keeps
// the DATA it received.
func fakeSMTP(t *testing.T) (addr string, received *string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	got := ""
	done := make(chan struct{})
	go func() {
		defer close(done)
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		r := bufio.NewReader(conn)
		w := bufio.NewWriter(conn)
		say := func(line string) {
			_, _ = w.WriteString(line + "\r\n")
			_ = w.Flush()
		}
		say("220 fake ESMTP")
		var data strings.Builder
		inData := false
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			line = strings.TrimRight(line, "\r\n")
			if inData {
				if line == "." {
					inData = false
					got = data.String()
					say("250 queued")
					continue
				}
				data.WriteString(line + "\n")
				continue
			}
			upper := strings.ToUpper(line)
			switch {
			case strings.HasPrefix(upper, "EHLO"), strings.HasPrefix(upper, "HELO"):
				say("250-fake")
				say("250 OK")
			case strings.HasPrefix(upper, "MAIL FROM"), strings.HasPrefix(upper, "RCPT TO"):
				say("250 OK")
			case upper == "DATA":
				inData = true
				say("354 go ahead")
			case upper == "QUIT":
				say("221 bye")
				return
			default:
				say("250 OK")
			}
		}
	}()
	// Wait for the conversation only when the test finishes using it.
	t.Cleanup(func() { <-done })
	return ln.Addr().String(), &got
}

func TestSendEmailTalksSMTPAndCarriesTheMessage(t *testing.T) {
	addr, received := fakeSMTP(t)
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatal(err)
	}
	var portNum int
	for _, c := range port {
		portNum = portNum*10 + int(c-'0')
	}

	err = SendEmail(EmailConfig{
		Host: host, Port: portNum, Security: "none",
		From: "router@example", To: "yo@example, tu@example",
	}, "NetGrip: aviso", "el router se ha caido")
	if err != nil {
		t.Fatalf("SendEmail: %v", err)
	}
	if !strings.Contains(*received, "Subject: NetGrip: aviso") {
		t.Fatalf("message has no subject: %q", *received)
	}
	if !strings.Contains(*received, "el router se ha caido") {
		t.Fatalf("message has no body: %q", *received)
	}
}

// notifyAll sends email when the channel is enabled, with the same text as
// ntfy, and stays quiet when it is not.
func TestNotifyAllIncludesEmailWhenEnabled(t *testing.T) {
	t.Cleanup(SetEmailPathForTest(filepath.Join(t.TempDir(), "email.json")))
	t.Cleanup(func() { emailSend = SendEmail })

	var sent []string
	emailSend = func(_ EmailConfig, subject, body string) error {
		sent = append(sent, subject+"|"+body)
		return nil
	}

	if err := SaveEmailConfig(EmailConfig{
		Enabled: true, Host: "smtp", From: "a@b", To: "c@d", Security: "none",
	}); err != nil {
		t.Fatal(err)
	}
	notifyAll("NetGrip", "html", "plain text", true)
	if len(sent) != 1 || !strings.Contains(sent[0], "plain text") {
		t.Fatalf("emails sent = %v", sent)
	}

	// Disabled: nothing.
	sent = nil
	_ = SaveEmailConfig(EmailConfig{Enabled: false, Host: "smtp", From: "a@b", To: "c@d", Security: "none"})
	notifyAll("NetGrip", "html", "plain text", true)
	if len(sent) != 0 {
		t.Fatalf("a disabled channel sent: %v", sent)
	}
}
