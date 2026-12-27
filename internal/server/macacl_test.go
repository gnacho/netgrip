package server

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gnacho/netgrip/internal/modules"
)

// The panel opens its warning on a 409 and on nothing else.
func TestMACACLStatus(t *testing.T) {
	for want, err := range map[int]error{
		http.StatusBadRequest:          &modules.MACACLInputError{},
		http.StatusConflict:            &modules.MACACLLockoutError{MAC: "aa:bb:cc:dd:ee:01", Port: "lan1"},
		http.StatusInternalServerError: errors.New("nft"),
	} {
		if got := macACLStatus(err); got != want {
			t.Errorf("%T: %d, want %d", err, got, want)
		}
	}
}

func TestMACACLSetRejectsAPortThatIsNotOne(t *testing.T) {
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/api/mac-acl",
		strings.NewReader(`{"port":"lan1\" }","mode":"deny","macs":["aa:bb:cc:dd:ee:01"]}`))
	(&Server{}).handleMACACLSet(w, r)
	if w.Code != http.StatusBadRequest {
		t.Errorf("status %d: %s", w.Code, w.Body)
	}
}
