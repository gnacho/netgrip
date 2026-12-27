// Web Push: the notification channel of the installed app. A subscribed
// browser hands over an endpoint at its vendor's push service and two keys;
// the router encrypts each alert for that browser (RFC 8291) and signs the
// request with its own VAPID key (RFC 8292). Standard library only, to keep
// the binary small.
package modules

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// webPushPath is a var so tests can point it at a temp dir.
var webPushPath = "/etc/netgrip/webpush.json"

const (
	webPushTimeout = 10 * time.Second
	// webPushMaxBody keeps the encrypted record under the 4096 bytes every
	// push service accepts.
	webPushMaxBody = 2000
	// webPushMaxSubs bounds the file and the time one alert takes to fan out.
	webPushMaxSubs = 20
	webPushContact = "https://github.com/gnacho/netgrip"
)

// PushSubscription is what the browser's PushSubscription serialises to.
type PushSubscription struct {
	Endpoint string `json:"endpoint"`
	Keys     struct {
		P256dh string `json:"p256dh"`
		Auth   string `json:"auth"`
	} `json:"keys"`
}

type webPushState struct {
	PrivateKey    string             `json:"privateKey"`
	Subscriptions []PushSubscription `json:"subscriptions"`
}

var (
	webPushMu     sync.Mutex
	webPushClient = &http.Client{
		Timeout: webPushTimeout,
		// A push service answers directly; following a redirect would let an
		// endpoint steer the router elsewhere.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	// The endpoint comes from a client, so the router only posts to the push
	// services browsers actually use.
	webPushHosts = []string{
		"fcm.googleapis.com",
		"web.push.apple.com",
		"updates.push.services.mozilla.com",
		".notify.windows.com",
	}
	b64 = base64.RawURLEncoding
)

func loadWebPush() (webPushState, error) {
	var st webPushState
	data, err := os.ReadFile(webPushPath)
	if errors.Is(err, fs.ErrNotExist) {
		return st, nil
	}
	if err != nil {
		return st, err
	}
	return st, json.Unmarshal(data, &st)
}

func saveWebPush(st webPushState) error {
	data, err := json.Marshal(st)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(webPushPath), 0755); err != nil {
		return err
	}
	// Rename, so a power cut cannot leave half a file: losing the key would
	// silently orphan every subscribed phone.
	tmp := webPushPath + ".tmp"
	if err := os.WriteFile(tmp, data, 0600); err != nil {
		return err
	}
	return os.Rename(tmp, webPushPath)
}

func vapidKey(st webPushState) (*ecdsa.PrivateKey, error) {
	raw, err := b64.DecodeString(st.PrivateKey)
	if err != nil {
		return nil, err
	}
	return ecdsa.ParseRawPrivateKey(elliptic.P256(), raw)
}

// PushPublicKey returns the applicationServerKey browsers subscribe with,
// creating the router's key pair on first use.
func PushPublicKey() (string, error) {
	webPushMu.Lock()
	defer webPushMu.Unlock()
	st, err := loadWebPush()
	if err != nil {
		return "", err
	}
	if st.PrivateKey == "" {
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			return "", err
		}
		raw, err := key.Bytes()
		if err != nil {
			return "", err
		}
		st.PrivateKey = b64.EncodeToString(raw)
		if err := saveWebPush(st); err != nil {
			return "", err
		}
	}
	key, err := vapidKey(st)
	if err != nil {
		return "", err
	}
	pub, err := key.PublicKey.Bytes()
	return b64.EncodeToString(pub), err
}

func validatePushSubscription(s PushSubscription) error {
	u, err := url.Parse(s.Endpoint)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" || len(s.Endpoint) > 1024 {
		return fmt.Errorf("invalid push endpoint")
	}
	host := u.Hostname()
	if !slices.ContainsFunc(webPushHosts, func(h string) bool {
		return host == h || (strings.HasPrefix(h, ".") && strings.HasSuffix(host, h))
	}) {
		return fmt.Errorf("unsupported push service: %s", host)
	}
	pub, err := b64.DecodeString(s.Keys.P256dh)
	if err == nil {
		_, err = ecdh.P256().NewPublicKey(pub)
	}
	if err != nil {
		return fmt.Errorf("invalid p256dh key")
	}
	if auth, err := b64.DecodeString(s.Keys.Auth); err != nil || len(auth) != 16 {
		return fmt.Errorf("invalid auth secret")
	}
	return nil
}

// AddPushSubscription stores a browser, replacing an entry with the same
// endpoint. Past the limit the oldest one goes.
func AddPushSubscription(s PushSubscription) error {
	if err := validatePushSubscription(s); err != nil {
		return err
	}
	webPushMu.Lock()
	defer webPushMu.Unlock()
	st, err := loadWebPush()
	if err != nil {
		return err
	}
	st.Subscriptions = append(withoutEndpoint(st.Subscriptions, s.Endpoint), s)
	if extra := len(st.Subscriptions) - webPushMaxSubs; extra > 0 {
		st.Subscriptions = st.Subscriptions[extra:]
	}
	return saveWebPush(st)
}

// RemovePushSubscription forgets a browser. Unknown endpoints are not an error.
func RemovePushSubscription(endpoint string) error {
	webPushMu.Lock()
	defer webPushMu.Unlock()
	st, err := loadWebPush()
	if err != nil {
		return err
	}
	st.Subscriptions = withoutEndpoint(st.Subscriptions, endpoint)
	return saveWebPush(st)
}

func withoutEndpoint(subs []PushSubscription, endpoint string) []PushSubscription {
	return slices.DeleteFunc(subs, func(s PushSubscription) bool { return s.Endpoint == endpoint })
}

func hasPushSubscriptions() bool {
	webPushMu.Lock()
	defer webPushMu.Unlock()
	st, err := loadWebPush()
	return err == nil && len(st.Subscriptions) > 0
}

// SendPush delivers one alert to every subscribed browser. Subscriptions the
// push service reports as gone are dropped.
func SendPush(title, body string, urgent bool) error {
	webPushMu.Lock()
	st, err := loadWebPush()
	webPushMu.Unlock()
	if err != nil || len(st.Subscriptions) == 0 {
		return err
	}
	key, err := vapidKey(st)
	if err != nil {
		return err
	}
	if len(body) > webPushMaxBody {
		body = truncateUTF8(body, webPushMaxBody-3) + "..."
	}
	payload, err := json.Marshal(map[string]string{"title": title, "body": body})
	if err != nil {
		return err
	}

	// In parallel: one slow push service must not hold back the others.
	errs := make([]error, len(st.Subscriptions))
	var wg sync.WaitGroup
	for i, sub := range st.Subscriptions {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = postPush(key, sub, payload, urgent)
		}()
	}
	wg.Wait()
	return errors.Join(errs...)
}

func postPush(key *ecdsa.PrivateKey, sub PushSubscription, payload []byte, urgent bool) error {
	body, err := encryptPush(sub, payload)
	if err != nil {
		return err
	}
	u, err := url.Parse(sub.Endpoint)
	if err != nil {
		return fmt.Errorf("invalid push endpoint")
	}
	auth, err := vapidAuthorization(key, u.Scheme+"://"+u.Host, time.Now())
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), webPushTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, sub.Endpoint, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("push request for %s", u.Host)
	}
	req.Header.Set("Authorization", auth)
	req.Header.Set("Content-Encoding", "aes128gcm")
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("TTL", "86400")
	if urgent {
		req.Header.Set("Urgency", "high")
	}
	resp, err := webPushClient.Do(req)
	if err != nil {
		// The endpoint is a capability URL and must not reach the log.
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return fmt.Errorf("push to %s: %w", u.Host, err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 2048))
	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		return nil
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone:
		return RemovePushSubscription(sub.Endpoint)
	}
	return fmt.Errorf("push to %s: status %d", u.Host, resp.StatusCode)
}

// vapidAuthorization builds the RFC 8292 header: an ES256 token for one push
// service origin, plus the public key it verifies with.
func vapidAuthorization(key *ecdsa.PrivateKey, audience string, now time.Time) (string, error) {
	claims, err := json.Marshal(map[string]any{
		"aud": audience,
		"exp": now.Add(12 * time.Hour).Unix(),
		"sub": webPushContact,
	})
	if err != nil {
		return "", err
	}
	signed := b64.EncodeToString([]byte(`{"typ":"JWT","alg":"ES256"}`)) + "." + b64.EncodeToString(claims)
	digest := sha256.Sum256([]byte(signed))
	r, s, err := ecdsa.Sign(rand.Reader, key, digest[:])
	if err != nil {
		return "", err
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	pub, err := key.PublicKey.Bytes()
	if err != nil {
		return "", err
	}
	return "vapid t=" + signed + "." + b64.EncodeToString(sig) + ", k=" + b64.EncodeToString(pub), nil
}

// encryptPush encrypts payload for one subscription with a fresh key and salt.
func encryptPush(sub PushSubscription, payload []byte) ([]byte, error) {
	ephemeral, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	return sealPush(sub, payload, ephemeral, salt)
}

// sealPush is the deterministic half of encryptPush (RFC 8291 §3, RFC 8188):
// one aes128gcm record, preceded by salt, record size and the sender's key.
func sealPush(sub PushSubscription, payload []byte, sender *ecdh.PrivateKey, salt []byte) ([]byte, error) {
	uaRaw, err := b64.DecodeString(sub.Keys.P256dh)
	if err != nil {
		return nil, err
	}
	auth, err := b64.DecodeString(sub.Keys.Auth)
	if err != nil {
		return nil, err
	}
	ua, err := ecdh.P256().NewPublicKey(uaRaw)
	if err != nil {
		return nil, err
	}
	shared, err := sender.ECDH(ua)
	if err != nil {
		return nil, err
	}
	senderPub := sender.PublicKey().Bytes()
	info := "WebPush: info\x00" + string(uaRaw) + string(senderPub)
	ikm, err := hkdf.Key(sha256.New, shared, auth, info, 32)
	if err != nil {
		return nil, err
	}
	cek, err := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: aes128gcm\x00", 16)
	if err != nil {
		return nil, err
	}
	nonce, err := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: nonce\x00", 12)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(cek)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	out := append([]byte{}, salt...)
	out = binary.BigEndian.AppendUint32(out, 4096)
	out = append(out, byte(len(senderPub)))
	out = append(out, senderPub...)
	// 0x02 marks the last (here the only) record.
	return gcm.Seal(out, nonce, append(append([]byte{}, payload...), 2), nil), nil
}
