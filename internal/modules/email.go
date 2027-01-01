package modules

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"net"
	"net/smtp"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Email channel (#963). GoodCloud's default alert channel is email, and a
// self-hosted panel should not force a third-party account for "the router is
// down". The password is write-only: probe never returns it.

var emailConfigPath = "/etc/netgrip/email.json"

// Limits of one delivery, vars so tests can shorten them. The total is longer
// than the 10 s of Telegram and ntfy because SMTP takes several round trips and
// some servers hold the greeting back for up to half a minute against spam.
var (
	smtpDialTimeout = 15 * time.Second
	smtpTimeout     = 60 * time.Second
)

// smtpRootCAs is nil, the system roots, except in tests with their own server.
var smtpRootCAs *x509.CertPool

type EmailConfig struct {
	Enabled  bool   `json:"enabled"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Security string `json:"security"` // starttls | tls | none
	User     string `json:"user"`
	From     string `json:"from"`
	To       string `json:"to"`
	// Password is accepted on write and never returned.
	Password string `json:"password,omitempty"`
	// HasPassword tells the UI whether one is stored, without showing it.
	HasPassword bool `json:"has_password,omitempty"`
}

func LoadEmailConfig() EmailConfig {
	data, err := os.ReadFile(emailConfigPath)
	if err != nil {
		return EmailConfig{}
	}
	var cfg EmailConfig
	if json.Unmarshal(data, &cfg) != nil {
		return EmailConfig{}
	}
	return cfg
}

// ProbeEmailConfig is what the API returns: the stored password is replaced
// by a boolean.
func ProbeEmailConfig() EmailConfig {
	cfg := LoadEmailConfig()
	cfg.HasPassword = cfg.Password != ""
	cfg.Password = ""
	return cfg
}

// SaveEmailConfig stores the config. An empty password keeps the stored one,
// so the UI can save the other fields without ever handling the secret, as
// long as it is the same server.
func SaveEmailConfig(cfg EmailConfig) error {
	stored := LoadEmailConfig()
	if strings.TrimSpace(cfg.Password) == "" && strings.EqualFold(strings.TrimSpace(cfg.Host), strings.TrimSpace(stored.Host)) {
		cfg.Password = stored.Password
	}
	cfg.HasPassword = false
	if cfg.Port == 0 {
		if cfg.Security == "tls" {
			cfg.Port = 465
		} else {
			cfg.Port = 587
		}
	}
	if cfg.Security == "" {
		cfg.Security = "starttls"
	}
	if err := os.MkdirAll(filepath.Dir(emailConfigPath), 0755); err != nil {
		return fmt.Errorf("mkdir: %w", err)
	}
	data, err := json.Marshal(cfg)
	if err != nil {
		return fmt.Errorf("marshal: %w", err)
	}
	return os.WriteFile(emailConfigPath, data, 0600)
}

// ValidateEmailConfig is the check the save and the test share, so a config
// that saves is a config that can send.
func ValidateEmailConfig(cfg EmailConfig) error {
	if strings.TrimSpace(cfg.Host) == "" {
		return fmt.Errorf("email host is empty")
	}
	if strings.TrimSpace(cfg.From) == "" {
		return fmt.Errorf("email sender is empty")
	}
	if strings.TrimSpace(cfg.To) == "" {
		return fmt.Errorf("email recipient is empty")
	}
	switch cfg.Security {
	case "", "starttls", "tls", "none":
	default:
		return fmt.Errorf("security must be starttls, tls or none")
	}
	return nil
}

// SendEmail delivers one message. The three security modes are what real
// relays ask for: submission with STARTTLS on 587, implicit TLS on 465, and
// plain for a local relay.
func SendEmail(cfg EmailConfig, subject, body string) error {
	if err := ValidateEmailConfig(cfg); err != nil {
		return err
	}
	port := cfg.Port
	if port == 0 {
		if cfg.Security == "tls" {
			port = 465
		} else {
			port = 587
		}
	}
	addr := net.JoinHostPort(cfg.Host, fmt.Sprint(port))

	var auth smtp.Auth
	if cfg.User != "" || cfg.Password != "" {
		auth = smtp.PlainAuth("", cfg.User, cfg.Password, cfg.Host)
	}

	message := buildEmail(cfg, subject, body)

	// One deadline on the TCP connection covers the TLS handshake and the whole
	// conversation, also after STARTTLS wraps it: a server that accepts and
	// stops talking must not hold the caller.
	deadline := time.Now().Add(smtpTimeout)
	dialer := net.Dialer{Timeout: smtpDialTimeout, Deadline: deadline}

	if cfg.Security == "tls" {
		raw, err := dialer.Dial("tcp", addr)
		if err != nil {
			return fmt.Errorf("tls dial: %w", err)
		}
		_ = raw.SetDeadline(deadline)
		conn := tls.Client(raw, &tls.Config{ServerName: cfg.Host, RootCAs: smtpRootCAs})
		if err := conn.Handshake(); err != nil {
			_ = raw.Close()
			return fmt.Errorf("tls dial: %w", err)
		}
		client, err := smtp.NewClient(conn, cfg.Host)
		if err != nil {
			_ = conn.Close()
			return fmt.Errorf("smtp: %w", err)
		}
		defer client.Close()
		if auth != nil {
			if err := client.Auth(auth); err != nil {
				return fmt.Errorf("smtp auth: %w", err)
			}
		}
		return deliver(client, cfg, message)
	}

	conn, err := dialer.Dial("tcp", addr)
	if err != nil {
		return fmt.Errorf("smtp dial: %w", err)
	}
	_ = conn.SetDeadline(deadline)
	client, err := smtp.NewClient(conn, cfg.Host)
	if err != nil {
		_ = conn.Close()
		return fmt.Errorf("smtp dial: %w", err)
	}
	defer client.Close()
	if cfg.Security != "none" {
		if ok, _ := client.Extension("STARTTLS"); !ok {
			return fmt.Errorf("server does not offer STARTTLS")
		}
		if err := client.StartTLS(&tls.Config{ServerName: cfg.Host, RootCAs: smtpRootCAs}); err != nil {
			return fmt.Errorf("starttls: %w", err)
		}
	}
	if auth != nil {
		if err := client.Auth(auth); err != nil {
			return fmt.Errorf("smtp auth: %w", err)
		}
	}
	return deliver(client, cfg, message)
}

func deliver(client *smtp.Client, cfg EmailConfig, message string) error {
	if err := client.Mail(cfg.From); err != nil {
		return fmt.Errorf("mail from: %w", err)
	}
	for _, rcpt := range strings.Split(cfg.To, ",") {
		rcpt = strings.TrimSpace(rcpt)
		if rcpt == "" {
			continue
		}
		if err := client.Rcpt(rcpt); err != nil {
			return fmt.Errorf("rcpt %s: %w", rcpt, err)
		}
	}
	w, err := client.Data()
	if err != nil {
		return fmt.Errorf("data: %w", err)
	}
	if _, err := w.Write([]byte(message)); err != nil {
		return fmt.Errorf("write: %w", err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("close: %w", err)
	}
	return client.Quit()
}

func buildEmail(cfg EmailConfig, subject, body string) string {
	headers := []string{
		"From: " + cfg.From,
		"To: " + cfg.To,
		"Subject: " + subject,
		"MIME-Version: 1.0",
		"Content-Type: text/plain; charset=UTF-8",
	}
	return strings.Join(headers, "\r\n") + "\r\n\r\n" + body + "\r\n"
}

// SetEmailPathForTest points the config at a temp file.
func SetEmailPathForTest(path string) func() {
	old := emailConfigPath
	emailConfigPath = path
	return func() { emailConfigPath = old }
}
