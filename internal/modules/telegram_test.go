package modules

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"syscall"
	"testing"
)

const (
	testTelegramToken  = "123456:BOT-SECRET"
	testTelegramSecret = "BOT-SECRET"
	// The token as a reply quotes it when it echoes a URL-encoded copy of the
	// request.
	testTelegramEscaped = "123456%3ABOT-SECRET"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// stubTelegramTransport replaces the transport both SendTelegram
// (http.DefaultClient) and ValidateTelegram (its own client) end up using.
func stubTelegramTransport(t *testing.T, rt roundTripFunc) {
	t.Helper()
	orig := http.DefaultTransport
	http.DefaultTransport = rt
	t.Cleanup(func() { http.DefaultTransport = orig })
}

func telegramReply(status int, body string) (*http.Response, error) {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{},
		Body:       io.NopCloser(strings.NewReader(body)),
	}, nil
}

// telegramRedirect answers with a redirect whose Location net/http cannot
// parse and therefore quotes in the error it returns.
func telegramRedirect(location string) roundTripFunc {
	return func(*http.Request) (*http.Response, error) {
		resp, err := telegramReply(http.StatusFound, "")
		resp.Header.Set("Location", location)
		return resp, err
	}
}

func checkTelegramErr(t *testing.T, err error, secret, wantCause string) {
	t.Helper()
	if err == nil {
		t.Fatal("expected error")
	}
	msg := err.Error()
	if strings.Contains(msg, secret) {
		t.Errorf("error leaks the bot token: %q", msg)
	}
	if !strings.Contains(msg, wantCause) {
		t.Errorf("error = %q, want the cause %q kept", msg, wantCause)
	}
}

// checkTelegramRequestErr is checkTelegramErr for failures raised before any
// reply exists: there the request URL has to be gone altogether.
func checkTelegramRequestErr(t *testing.T, err error, secret, wantCause string) {
	t.Helper()
	checkTelegramErr(t, err, secret, wantCause)
	if err != nil && strings.Contains(err.Error(), "api.telegram.org/bot") {
		t.Errorf("error carries the request URL: %q", err.Error())
	}
}

// Transport failures every Bot API call has to survive without printing the
// URL, which carries the token in its path.
var telegramTransportFailures = []struct {
	name      string
	fail      func(*http.Request) error
	wantCause string
}{
	{
		name: "connection refused",
		fail: func(*http.Request) error {
			return &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}
		},
		wantCause: "connection refused",
	},
	{
		name: "dns",
		fail: func(*http.Request) error {
			return &net.DNSError{Err: "no such host", Name: "api.telegram.org", IsNotFound: true}
		},
		wantCause: "lookup api.telegram.org: no such host",
	},
	{
		name:      "timeout",
		fail:      func(*http.Request) error { return context.DeadlineExceeded },
		wantCause: "context deadline exceeded",
	},
	{
		name: "wrapped url error",
		fail: func(r *http.Request) error {
			return fmt.Errorf("proxy: %w", &url.Error{Op: r.Method, URL: r.URL.String(), Err: errors.New("proxy unreachable")})
		},
		wantCause: "proxy unreachable",
	},
}

func TestSendTelegramErrorOmitsToken(t *testing.T) {
	cfg := TelegramConfig{BotToken: testTelegramToken, ChatID: "1", Enabled: true}

	for _, tc := range telegramTransportFailures {
		t.Run(tc.name, func(t *testing.T) {
			stubTelegramTransport(t, func(r *http.Request) (*http.Response, error) {
				return nil, tc.fail(r)
			})
			checkTelegramRequestErr(t, SendTelegram(cfg, "hello", false), testTelegramSecret, tc.wantCause)
		})
	}

	replies := []struct {
		name      string
		status    int
		body      string
		wantCause string
	}{
		{"api error", http.StatusUnauthorized, `{"ok":false,"error_code":401,"description":"Unauthorized"}`, "telegram 401: Unauthorized"},
		{"api error echoing the path", http.StatusNotFound, `{"ok":false,"error_code":404,"description":"no route for /bot` + testTelegramToken + `/sendMessage"}`, "telegram 404: no route for"},
		{"non json 4xx echoing the path", http.StatusNotFound, "The requested URL /bot" + testTelegramToken + "/sendMessage was not found", "status 404"},
		{"non json 5xx echoing the url", http.StatusBadGateway, "upstream https://api.telegram.org/bot" + testTelegramToken + "/sendMessage failed", "status 502"},
		{"api error echoing the escaped path", http.StatusNotFound, `{"ok":false,"error_code":404,"description":"no route for /bot` + testTelegramEscaped + `/sendMessage"}`, "telegram 404: no route for"},
		{"non json reply echoing the escaped url", http.StatusNetworkAuthenticationRequired, `<a href="http://portal/?u=https%3A%2F%2Fapi.telegram.org%2Fbot` + testTelegramEscaped + `%2FsendMessage">`, "status 511"},
	}
	for _, tc := range replies {
		t.Run(tc.name, func(t *testing.T) {
			stubTelegramTransport(t, func(*http.Request) (*http.Response, error) {
				return telegramReply(tc.status, tc.body)
			})
			checkTelegramErr(t, SendTelegram(cfg, "hello", false), testTelegramSecret, tc.wantCause)
		})
	}

	for _, loc := range []string{"http://portal%zz/bot" + testTelegramToken, "http://portal%zz/?u=bot" + testTelegramEscaped} {
		t.Run("redirect to "+loc, func(t *testing.T) {
			stubTelegramTransport(t, telegramRedirect(loc))
			checkTelegramErr(t, SendTelegram(cfg, "hello", false), testTelegramSecret, "failed to parse Location header")
		})
	}

	t.Run("unparseable token", func(t *testing.T) {
		stubTelegramTransport(t, func(*http.Request) (*http.Response, error) {
			t.Error("request sent with an unparseable URL")
			return nil, errors.New("unreachable")
		})
		bad := TelegramConfig{BotToken: "123456:BOT%zzSECRET", ChatID: "1", Enabled: true}
		checkTelegramRequestErr(t, SendTelegram(bad, "hello", false), "SECRET", "invalid URL escape")
	})
}

func TestValidateTelegramErrorOmitsToken(t *testing.T) {
	const getMeOK = `{"ok":true,"result":{"username":"netgrip_bot"}}`

	for _, tc := range telegramTransportFailures {
		t.Run("getMe "+tc.name, func(t *testing.T) {
			stubTelegramTransport(t, func(r *http.Request) (*http.Response, error) {
				return nil, tc.fail(r)
			})
			_, _, err := ValidateTelegram(testTelegramToken, "1")
			checkTelegramRequestErr(t, err, testTelegramSecret, tc.wantCause)
			if !strings.HasPrefix(err.Error(), "getMe: ") {
				t.Errorf("error = %q, want the getMe step named", err.Error())
			}
		})
		t.Run("getChat "+tc.name, func(t *testing.T) {
			stubTelegramTransport(t, func(r *http.Request) (*http.Response, error) {
				if strings.HasSuffix(r.URL.Path, "/getMe") {
					return telegramReply(http.StatusOK, getMeOK)
				}
				return nil, tc.fail(r)
			})
			botName, _, err := ValidateTelegram(testTelegramToken, "1")
			checkTelegramRequestErr(t, err, testTelegramSecret, tc.wantCause)
			if !strings.HasPrefix(err.Error(), "getChat: ") {
				t.Errorf("error = %q, want the getChat step named", err.Error())
			}
			if botName != "netgrip_bot" {
				t.Errorf("botName = %q, want netgrip_bot", botName)
			}
		})
	}

	replies := []struct {
		name      string
		getMe     string
		status    int
		body      string
		wantCause string
	}{
		{"getMe api error", "", http.StatusUnauthorized, `{"ok":false,"error_code":401,"description":"Unauthorized"}`, "getMe: Unauthorized"},
		{"getMe api error echoing the path", "", http.StatusNotFound, `{"ok":false,"description":"no route for /bot` + testTelegramToken + `/getMe"}`, "getMe: no route for"},
		{"getMe non json 5xx", "", http.StatusBadGateway, "upstream https://api.telegram.org/bot" + testTelegramToken + "/getMe failed", "getMe: invalid token"},
		{"getChat api error", getMeOK, http.StatusBadRequest, `{"ok":false,"error_code":400,"description":"Bad Request: chat not found"}`, "getChat: Bad Request: chat not found"},
		{"getChat api error echoing the path", getMeOK, http.StatusNotFound, `{"ok":false,"description":"no route for /bot` + testTelegramToken + `/getChat"}`, "getChat: no route for"},
		{"getMe api error echoing the escaped path", "", http.StatusNotFound, `{"ok":false,"description":"no route for /bot` + testTelegramEscaped + `/getMe"}`, "getMe: no route for"},
		{"getChat api error echoing the escaped path", getMeOK, http.StatusNotFound, `{"ok":false,"description":"no route for /bot` + testTelegramEscaped + `/getChat"}`, "getChat: no route for"},
	}
	for _, tc := range replies {
		t.Run(tc.name, func(t *testing.T) {
			stubTelegramTransport(t, func(r *http.Request) (*http.Response, error) {
				if tc.getMe != "" && strings.HasSuffix(r.URL.Path, "/getMe") {
					return telegramReply(http.StatusOK, tc.getMe)
				}
				return telegramReply(tc.status, tc.body)
			})
			_, _, err := ValidateTelegram(testTelegramToken, "1")
			checkTelegramErr(t, err, testTelegramSecret, tc.wantCause)
		})
	}

	for _, loc := range []string{"http://portal%zz/bot" + testTelegramToken, "http://portal%zz/?u=bot" + testTelegramEscaped} {
		t.Run("redirect to "+loc, func(t *testing.T) {
			stubTelegramTransport(t, telegramRedirect(loc))
			_, _, err := ValidateTelegram(testTelegramToken, "1")
			checkTelegramErr(t, err, testTelegramSecret, "getMe: failed to parse Location header")
		})
	}

	t.Run("unparseable token", func(t *testing.T) {
		stubTelegramTransport(t, func(*http.Request) (*http.Response, error) {
			t.Error("request sent with an unparseable URL")
			return nil, errors.New("unreachable")
		})
		_, _, err := ValidateTelegram("123456:BOT%zzSECRET", "1")
		checkTelegramRequestErr(t, err, "SECRET", "invalid URL escape")
	})
}

func TestRedactTelegramErrMask(t *testing.T) {
	for _, tc := range []struct {
		name, token, in, want string
	}{
		{"literal token", testTelegramToken, "no route for /bot" + testTelegramToken + "/getMe", "no route for /bot123456:***/getMe"},
		{"escaped colon", testTelegramToken, "no route for /bot" + testTelegramEscaped + "/getMe", "no route for /bot123456%3A***/getMe"},
		{"twice escaped colon", testTelegramToken, "u=bot123456%253A" + testTelegramSecret, "u=bot123456%253A***"},
		// A half this short is no real secret, and masking it alone would
		// blank out ordinary words of the message.
		{"short secret half", "123456:e", "telegram 401: Unauthorized", "telegram 401: Unauthorized"},
		{"short secret half echoed", "123456:e", "no route for /bot123456:e/getMe", "no route for /bot***/getMe"},
		{"no colon", "not-a-bot-token", "no route for /botnot-a-bot-token/getMe", "no route for /bot***/getMe"},
		{"empty token", "", "status 502: bad gateway", "status 502: bad gateway"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := redactTelegramErr(errors.New(tc.in), tc.token).Error(); got != tc.want {
				t.Errorf("redactTelegramErr(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}
