package modules

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// fakePairPeer answers login and pair. The first pair call rejects the name
// the way a peer with an existing token does, so the suffix path is covered.
func fakePairPeer(t *testing.T, password string, rejectFirst bool) (*httptest.Server, *[]string) {
	t.Helper()
	calls := 0
	roles := &[]string{}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/login", func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Password string }
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body.Password != password {
			http.Error(w, "bad password", http.StatusUnauthorized)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/api/pair", func(w http.ResponseWriter, r *http.Request) {
		calls++
		var body struct{ Name, Role string }
		_ = json.NewDecoder(r.Body).Decode(&body)
		*roles = append(*roles, body.Role)
		if rejectFirst && calls == 1 {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"a token named "` + body.Name + `" already exists"}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{
			"url":          "https://" + r.Host,
			"external_url": "https://rt3.example.com",
			"link":         "netgrip://pair?u=https%3A%2F%2F" + r.Host + "&t=ngt_test&n=rt3",
		})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, roles
}

func TestPairFleetNodesMintsATokenPerPeer(t *testing.T) {
	peer, _ := fakePairPeer(t, "secreta", false)
	seedFleet(t, []FleetNode{{
		ID:       "rt3",
		Name:     "rt3",
		Address:  strings.TrimPrefix(peer.URL, "http://"),
		Password: "secreta",
	}})

	results, err := PairFleetNodes(nil, "netgrip-mobile", "viewer")
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 {
		t.Fatalf("results = %+v", results)
	}
	got := results[0]
	if got.Error != "" {
		t.Fatalf("unexpected error: %s", got.Error)
	}
	if !strings.Contains(got.Link, "netgrip://pair?") || got.URL == "" {
		t.Fatalf("result = %+v", got)
	}
	if got.ExternalURL != "https://rt3.example.com" {
		t.Fatalf("external = %q", got.ExternalURL)
	}
}

func TestPairFleetNodesDefaultsToOwner(t *testing.T) {
	peer, roles := fakePairPeer(t, "secreta", false)
	seedFleet(t, []FleetNode{{
		ID:       "rt3",
		Name:     "rt3",
		Address:  strings.TrimPrefix(peer.URL, "http://"),
		Password: "secreta",
	}})

	if _, err := PairFleetNodes(nil, "mobile", ""); err != nil {
		t.Fatal(err)
	}
	if len(*roles) != 1 || (*roles)[0] != "owner" {
		t.Fatalf("roles = %v, want one owner token", *roles)
	}
}

func TestPairFleetNodesRetriesWhenTheNameIsTaken(t *testing.T) {
	peer, _ := fakePairPeer(t, "secreta", true)
	seedFleet(t, []FleetNode{{
		ID:       "rt3",
		Name:     "rt3",
		Address:  strings.TrimPrefix(peer.URL, "http://"),
		Password: "secreta",
	}})

	results, err := PairFleetNodes([]string{"rt3"}, "netgrip-mobile", "viewer")
	if err != nil {
		t.Fatal(err)
	}
	if results[0].Error != "" || results[0].Link == "" {
		t.Fatalf("result = %+v", results[0])
	}
}

func TestPairFleetNodesReportsARejectedPassword(t *testing.T) {
	peer, _ := fakePairPeer(t, "secreta", false)
	seedFleet(t, []FleetNode{{
		ID:       "rt3",
		Name:     "rt3",
		Address:  strings.TrimPrefix(peer.URL, "http://"),
		Password: "otra",
	}})

	results, err := PairFleetNodes(nil, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(results[0].Error, "login failed") {
		t.Fatalf("error = %q", results[0].Error)
	}
}
