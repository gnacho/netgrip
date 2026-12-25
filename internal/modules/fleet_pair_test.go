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

	results, err := PairFleetNodes(nil, "netgrip-mobile", "viewer", false)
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

	if _, err := PairFleetNodes(nil, "mobile", "", false); err != nil {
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

	results, err := PairFleetNodes([]string{"rt3"}, "netgrip-mobile", "viewer", false)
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

	results, err := PairFleetNodes(nil, "", "", false)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(results[0].Error, "login failed") {
		t.Fatalf("error = %q", results[0].Error)
	}
}

// tokenPeer keeps a real token registry: pair rejects a taken name, list and
// delete work like the panel, so the replace path can be checked end to end.
func tokenPeer(t *testing.T, password string, existing map[string]string) (*httptest.Server, map[string]string, *[]string) {
	t.Helper()
	tokens := map[string]string{}
	for k, v := range existing {
		tokens[k] = v
	}
	deleted := &[]string{}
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
	mux.HandleFunc("POST /api/pair", func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Name, Role string }
		_ = json.NewDecoder(r.Body).Decode(&body)
		if _, taken := tokens[body.Name]; taken {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"a token named \"` + body.Name + `\" already exists"}`))
			return
		}
		tokens[body.Name] = body.Role
		_ = json.NewEncoder(w).Encode(map[string]string{"url": "https://peer", "link": "netgrip://pair?u=https://peer&t=x-" + body.Name})
	})
	mux.HandleFunc("GET /api/tokens", func(w http.ResponseWriter, r *http.Request) {
		list := []map[string]string{}
		for n, role := range tokens {
			list = append(list, map[string]string{"name": n, "role": role})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"tokens": list})
	})
	mux.HandleFunc("DELETE /api/tokens/{name}", func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("name")
		*deleted = append(*deleted, name)
		delete(tokens, name)
		w.WriteHeader(http.StatusNoContent)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, tokens, deleted
}

func seedPeer(t *testing.T, peer *httptest.Server) {
	t.Helper()
	seedFleet(t, []FleetNode{{ID: "rt3", Name: "rt3", Address: strings.TrimPrefix(peer.URL, "http://"), Password: "secreta"}})
}

func TestPairFleetNodesReplacesTheCallersOwnToken(t *testing.T) {
	peer, tokens, deleted := tokenPeer(t, "secreta", map[string]string{"netgrip-mobile-ab12": "owner"})
	seedPeer(t, peer)
	results, err := PairFleetNodes([]string{"rt3"}, "netgrip-mobile-ab12", "owner", true)
	if err != nil || results[0].Error != "" {
		t.Fatalf("err=%v result=%+v", err, results)
	}
	if len(tokens) != 1 || tokens["netgrip-mobile-ab12"] != "owner" {
		t.Fatalf("tokens = %v, want only the replaced netgrip-mobile-ab12", tokens)
	}
	if len(*deleted) != 1 || (*deleted)[0] != "netgrip-mobile-ab12" {
		t.Fatalf("deleted = %v", *deleted)
	}
}

func TestPairFleetNodesWithoutReplaceKeepsTheSuffix(t *testing.T) {
	peer, tokens, deleted := tokenPeer(t, "secreta", map[string]string{"mobile": "owner"})
	seedPeer(t, peer)
	if _, err := PairFleetNodes([]string{"rt3"}, "mobile", "owner", false); err != nil {
		t.Fatal(err)
	}
	if _, ok := tokens["mobile-2"]; !ok || len(*deleted) != 0 {
		t.Fatalf("tokens=%v deleted=%v: without replace another phone's token must stay", tokens, *deleted)
	}
}

func TestPairFleetNodesNeverReplacesAnotherRole(t *testing.T) {
	peer, tokens, deleted := tokenPeer(t, "secreta", map[string]string{"netgrip-mobile-ab12": "owner"})
	seedPeer(t, peer)
	if _, err := PairFleetNodes([]string{"rt3"}, "netgrip-mobile-ab12", "viewer", true); err != nil {
		t.Fatal(err)
	}
	if tokens["netgrip-mobile-ab12"] != "owner" || len(*deleted) != 0 {
		t.Fatalf("tokens=%v deleted=%v: a viewer request must not drop an owner token", tokens, *deleted)
	}
	if tokens["netgrip-mobile-ab12-2"] != "viewer" {
		t.Fatalf("tokens = %v, want the suffixed viewer", tokens)
	}
}

func TestPairFleetNodesNeverReplacesTheFleetReadToken(t *testing.T) {
	peer, tokens, deleted := tokenPeer(t, "secreta", map[string]string{fleetReadTokenName: "viewer"})
	seedPeer(t, peer)
	if _, err := PairFleetNodes([]string{"rt3"}, fleetReadTokenName, "viewer", true); err != nil {
		t.Fatal(err)
	}
	if len(*deleted) != 0 || tokens[fleetReadTokenName] != "viewer" {
		t.Fatalf("tokens=%v deleted=%v: fleet-read must survive", tokens, *deleted)
	}
}

func TestPairFleetNodesOnlyPairsTheRequestedIDs(t *testing.T) {
	first, firstTokens, _ := tokenPeer(t, "secreta", nil)
	middle, middleTokens, _ := tokenPeer(t, "secreta", nil)
	last, lastTokens, _ := tokenPeer(t, "secreta", nil)
	addr := func(s *httptest.Server) string { return strings.TrimPrefix(s.URL, "http://") }
	seedFleet(t, []FleetNode{
		{ID: "rt1", Name: "rt1", Address: addr(first), Password: "secreta"},
		{ID: "rt2", Name: "rt2", Address: addr(middle), Password: "secreta"},
		{ID: "rt3", Name: "rt3", Address: addr(last), Password: "secreta"},
	})
	results, err := PairFleetNodes([]string{"rt2"}, "netgrip-mobile", "viewer", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || results[0].ID != "rt2" {
		t.Fatalf("results = %+v, want only rt2", results)
	}
	if len(firstTokens) != 0 || len(lastTokens) != 0 || len(middleTokens) != 1 {
		t.Fatalf("tokens rt1=%v rt2=%v rt3=%v: only rt2 may get one", firstTokens, middleTokens, lastTokens)
	}
}
