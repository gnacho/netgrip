package server

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// A caller that gives up while its change waits for the gate must not see it
// applied later (#1677). It needs a real connection: that is what net/http
// only watches once the body has been read.
func TestAChangeAbandonedAtTheGateIsNotApplied(t *testing.T) {
	s := New("http://127.0.0.1/ubus", "test", false, "", 8090)
	ran := make(chan string, 2)
	arrived, left := make(chan struct{}, 2), make(chan struct{}, 2)
	gated := s.oneApplyAtATime(func(_ http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		ran <- string(body)
	})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		arrived <- struct{}{}
		gated(w, r)
		left <- struct{}{}
	}))
	defer srv.Close()

	letGo := holdApplyGate(t, s)
	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, srv.URL, strings.NewReader(`{"a":1}`))
	go func() {
		if res, err := srv.Client().Do(req); err == nil {
			res.Body.Close()
		}
	}()
	<-arrived
	cancel()
	select {
	case <-left:
	case <-time.After(5 * time.Second):
		t.Error("the request is still waiting after its caller left")
	}
	letGo()
	if len(ran) != 0 {
		t.Fatal("the abandoned change was applied")
	}

	res, err := srv.Client().Post(srv.URL, "application/json", strings.NewReader(`{"b":2}`))
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if got := <-ran; got != `{"b":2}` {
		t.Errorf("the handler read %q", got)
	}
}

func TestBufferBodyKeepsALongBodyWhole(t *testing.T) {
	want := strings.Repeat("x", maxBufferedBody+4096)
	r := httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(want))
	bufferBody(r)
	if got, err := io.ReadAll(r.Body); err != nil || string(got) != want {
		t.Errorf("read %d bytes, %v", len(got), err)
	}
}

// Another tab, or the router itself, may have kept the window first. Only a
// window that was not kept answers 404.
func TestKeepingAWindowTwice(t *testing.T) {
	s := newTokenServer(t)
	keep := func(id string) int {
		return doAs(t, s, http.MethodPost, "/api/config/confirm", `{"id":"`+id+`"}`, "").Code
	}
	id, _ := s.armConfirm(func() error { return nil }, time.Minute)
	if a, b := keep(id), keep(id); a != http.StatusOK || b != http.StatusOK {
		t.Errorf("keep = %d, again = %d", a, b)
	}
	id, _ = s.armConfirm(func() error { return nil }, time.Minute)
	s.expireConfirm(id)
	if got := keep(id); got != http.StatusNotFound {
		t.Errorf("keep after the time ran out = %d", got)
	}
}
