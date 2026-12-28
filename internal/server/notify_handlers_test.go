package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gnacho/netgrip/internal/modules"
)

// The test email used a fixed Spanish subject and body whatever the panel
// language; the panel sends its language code and the handler picks the
// message, falling back to English when the code is absent or unknown (#1680).
func TestEmailTestUsesThePanelLanguage(t *testing.T) {
	t.Cleanup(modules.SetEmailPathForTest(filepath.Join(t.TempDir(), "email.json")))
	if err := modules.SaveEmailConfig(modules.EmailConfig{
		Enabled: true, Host: "smtp", From: "a@b", To: "c@d", Security: "none",
	}); err != nil {
		t.Fatal(err)
	}
	old := sendTestEmail
	t.Cleanup(func() { sendTestEmail = old })
	var gotSubject, gotBody string
	sendTestEmail = func(_ modules.EmailConfig, subject, body string) error {
		gotSubject, gotBody = subject, body
		return nil
	}
	s := newTokenServer(t)

	rec := authedRequest(t, s, http.MethodPost, "/api/email/test", `{"lang":"es"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d %s", rec.Code, rec.Body.String())
	}
	if gotSubject != "NetGrip: prueba de avisos" || gotBody != "Si lees esto, los avisos por email funcionan." {
		t.Fatalf("sent subject %q body %q, want the Spanish message", gotSubject, gotBody)
	}

	rec = authedRequest(t, s, http.MethodPost, "/api/email/test", `{"lang":"ja"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("ja: status = %d %s", rec.Code, rec.Body.String())
	}
	if gotSubject != "NetGrip: テスト通知" {
		t.Fatalf("sent subject %q, want the Japanese one", gotSubject)
	}

	// No language, or an unknown one, falls back to English; a subject or
	// body in the request is ignored.
	for _, body := range []string{"", `{"lang":"xx","subject":"hack","body":"hack"}`} {
		rec = authedRequest(t, s, http.MethodPost, "/api/email/test", body)
		if rec.Code != http.StatusOK {
			t.Fatalf("fallback: status = %d %s", rec.Code, rec.Body.String())
		}
		if gotSubject != "NetGrip: test alert" || !strings.Contains(gotBody, "email alerts are working") {
			t.Fatalf("fallback subject %q body %q, want English defaults", gotSubject, gotBody)
		}
	}
}

// The ntfy test handler built its error body by concatenating err.Error() into
// JSON: a quoted message produced a body the panel could not parse (#1680).
func TestNtfyTestErrorWithQuotesIsStillJSON(t *testing.T) {
	broker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `bad "quoted" broker error`, http.StatusBadRequest)
	}))
	t.Cleanup(broker.Close)
	t.Cleanup(modules.SetNtfyConfigPathForTest(filepath.Join(t.TempDir(), "ntfy.json")))
	if err := modules.SaveNtfyConfig(modules.NtfyConfig{Server: broker.URL, Topic: "alerts", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	s := newTokenServer(t)
	rec := authedRequest(t, s, http.MethodPost, "/api/ntfy/test", "")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d %s, want 400", rec.Code, rec.Body.String())
	}
	var body struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("the reply is not JSON: %v\n%s", err, rec.Body.String())
	}
	if !strings.Contains(body.Error, `bad "quoted" broker error`) {
		t.Fatalf("error = %q, want the broker's message", body.Error)
	}
}

// The Telegram handlers had the same concatenation.
func TestTelegramErrorsWithQuotesAreStillJSON(t *testing.T) {
	quoted := errors.New(`telegram said "invalid token"`)
	oldLoad, oldValidate, oldSend := loadTelegramConfig, validateTelegram, sendTelegram
	t.Cleanup(func() { loadTelegramConfig, validateTelegram, sendTelegram = oldLoad, oldValidate, oldSend })
	loadTelegramConfig = func() modules.TelegramConfig {
		return modules.TelegramConfig{Enabled: true, BotToken: "token", ChatID: "42"}
	}
	validateTelegram = func(string, string) (string, string, error) { return "", "", quoted }
	sendTelegram = func(modules.TelegramConfig, string, bool) error { return quoted }
	s := newTokenServer(t)

	rec := authedRequest(t, s, http.MethodPost, "/api/telegram",
		`{"botToken":"token","chatId":"42","enabled":true}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("set: status = %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("set reply is not JSON: %v\n%s", err, rec.Body.String())
	}
	if !strings.Contains(out.Error, `"invalid token"`) {
		t.Fatalf("set error = %q", out.Error)
	}

	rec = authedRequest(t, s, http.MethodPost, "/api/telegram/test", "")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("test: status = %d %s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("test reply is not JSON: %v\n%s", err, rec.Body.String())
	}
	if !strings.Contains(out.Error, `"invalid token"`) {
		t.Fatalf("test error = %q", out.Error)
	}
}
