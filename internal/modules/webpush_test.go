package modules

import (
	"crypto/ecdh"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
)

func testSubscription(endpoint string) PushSubscription {
	// Receiver keys of RFC 8291 appendix A.
	s := PushSubscription{Endpoint: endpoint}
	s.Keys.P256dh = "BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcxaOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4"
	s.Keys.Auth = "BTBZMqHH6r4Tts7J_aSIgg"
	return s
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// The whole of RFC 8291 appendix A, byte for byte.
func TestSealPushMatchesRFC8291(t *testing.T) {
	d, _ := b64.DecodeString("yfWPiYE-n46HLnH0KqZOF1fJJU3MYrct3AELtAQ-oRw")
	sender, err := ecdh.P256().NewPrivateKey(d)
	if err != nil {
		t.Fatal(err)
	}
	salt, _ := b64.DecodeString("DGv6ra1nlYgDCS1FRnbzlw")
	got, err := sealPush(testSubscription(""), []byte("When I grow up, I want to be a watermelon"), sender, salt)
	if err != nil {
		t.Fatal(err)
	}
	want := "DGv6ra1nlYgDCS1FRnbzlwAAEABBBP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27mlmlMoZIIgDll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A_yl95bQpu6cVPTpK4Mqgkf1CXztLVBSt2Ks3oZwbuwXPXLWyouBWLVWGNWQexSgSxsj_Qulcy4a-fN"
	if b64.EncodeToString(got) != want {
		t.Fatalf("got %s", b64.EncodeToString(got))
	}
}

func TestPushSubscriptionRefusesOtherHosts(t *testing.T) {
	webPushPath = filepath.Join(t.TempDir(), "webpush.json")
	for _, endpoint := range []string{
		"http://web.push.apple.com/x",
		"https://192.168.1.1/x",
		"https://web.push.apple.com.evil.example/x",
		"https://web.push.apple.com:8443/x",
		"https://evil.example/x",
	} {
		if err := AddPushSubscription(testSubscription(endpoint)); err == nil {
			t.Errorf("accepted %s", endpoint)
		}
	}
}

func TestSendPushDropsGoneSubscriptions(t *testing.T) {
	old := webPushPath
	webPushPath = filepath.Join(t.TempDir(), "webpush.json")
	oldTransport := webPushClient.Transport
	t.Cleanup(func() { webPushPath, webPushClient.Transport = old, oldTransport })

	if _, err := PushPublicKey(); err != nil {
		t.Fatal(err)
	}
	for _, e := range []string{"https://web.push.apple.com/live", "https://fcm.googleapis.com/gone"} {
		if err := AddPushSubscription(testSubscription(e)); err != nil {
			t.Fatal(err)
		}
	}
	webPushClient.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		if !strings.HasPrefix(r.Header.Get("Authorization"), "vapid t=") {
			t.Error("missing VAPID header")
		}
		status := http.StatusCreated
		if r.URL.Path == "/gone" {
			status = http.StatusGone
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(""))}, nil
	})
	if err := SendPush("NetGrip", "hello", false); err != nil {
		t.Fatal(err)
	}
	st, err := loadWebPush()
	if err != nil || len(st.Subscriptions) != 1 || !strings.HasSuffix(st.Subscriptions[0].Endpoint, "/live") {
		t.Fatalf("subscriptions = %+v, %v", st.Subscriptions, err)
	}
}
