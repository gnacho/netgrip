package modules

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func stubFleetDriftSeams(t *testing.T, local FleetDriftNode, remote func(FleetNode) FleetDriftNode) {
	t.Helper()
	oldLocal, oldRemote := fleetDriftLocalFn, fleetDriftRemoteFn
	fleetDriftLocalFn = func(string, string) FleetDriftNode { return local }
	fleetDriftRemoteFn = remote
	t.Cleanup(func() { fleetDriftLocalFn, fleetDriftRemoteFn = oldLocal, oldRemote })
	SetFleetRosterSeamsForTest(t, func() (string, string) { return "gw", "Gateway" }, nil, nil)
}

func TestFilterDriftConfigsKeepsOnlyFleetScope(t *testing.T) {
	out := filterDriftConfigs([]DriftConfig{
		{Config: "wireless"},
		{Config: "network"},
		{Config: "system"},
		{Config: "dhcp"},
		{Config: "firewall"},
	})
	if len(out) != 3 {
		t.Fatalf("filtered = %+v, want network, dhcp and firewall", out)
	}
	for i, want := range []string{"network", "dhcp", "firewall"} {
		if out[i].Config != want {
			t.Fatalf("filtered[%d] = %s, want %s", i, out[i].Config, want)
		}
	}
}

func TestFleetDriftReportSeparatesUnreachableFromClean(t *testing.T) {
	seedFleet(t, []FleetNode{
		{ID: "ap1", Name: "AP 1", Address: "10.0.0.2"},
		{ID: "ap2", Name: "AP 2", Address: "10.0.0.3"},
		{ID: "ap3", Name: "AP 3", Address: "10.0.0.4"},
	})
	stubFleetDriftSeams(t,
		FleetDriftNode{ID: "gw", Name: "Gateway", Local: true, Reachable: true, HasBaseline: true, Changes: 0, Configs: []DriftConfig{}},
		func(node FleetNode) FleetDriftNode {
			switch node.ID {
			case "ap1":
				return FleetDriftNode{ID: "ap1", Name: "AP 1", Reachable: true, HasBaseline: true, Changes: 1,
					Configs: []DriftConfig{{Config: "dhcp", Lines: []DriftLine{{Kind: "added", Text: "option dns '1.1.1.1'"}}}}}
			case "ap2":
				return FleetDriftNode{ID: "ap2", Name: "AP 2", Reachable: false, Error: "timeout", Configs: []DriftConfig{}}
			default:
				return FleetDriftNode{ID: "ap3", Name: "AP 3", Reachable: true, HasBaseline: false, Configs: []DriftConfig{}}
			}
		},
	)

	r := ProbeFleetDrift()
	if len(r.Nodes) != 4 {
		t.Fatalf("nodes = %d, want 4", len(r.Nodes))
	}
	if r.Drifted != 1 || r.Unreachable != 1 || r.NoBaseline != 1 {
		t.Fatalf("counts = drifted:%d unreachable:%d no_baseline:%d, want 1/1/1", r.Drifted, r.Unreachable, r.NoBaseline)
	}
	for _, n := range r.Nodes {
		if n.ID == "ap2" && (n.Reachable || n.Error == "") {
			t.Fatalf("unreachable node looks clean: %+v", n)
		}
	}
}

func TestFetchFleetDriftMemberFiltersPeerConfigs(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/login", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Password string `json:"password"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body.Password != "good" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		http.SetCookie(w, &http.Cookie{Name: "netgrip_http_session", Value: "ok", Path: "/"})
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/api/drift", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(DriftProbe{
			HasBaseline: true,
			SnapshotID:  "20261221-120000",
			SnapshotTS:  100,
			Changes:     2,
			Configs: []DriftConfig{
				{Config: "wireless", Lines: []DriftLine{{Kind: "added", Text: "option key 'secret'"}}},
				{Config: "firewall", Lines: []DriftLine{{Kind: "removed", Text: "option name 'old'"}}},
			},
		})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	n := fetchFleetDriftMember(FleetNode{ID: "ap1", Name: "AP 1", Address: srv.URL, Password: "good"})
	if !n.Reachable || !n.HasBaseline || n.Error != "" {
		t.Fatalf("node = %+v, want reachable with baseline", n)
	}
	if n.Changes != 1 || len(n.Configs) != 1 || n.Configs[0].Config != "firewall" {
		t.Fatalf("node configs = %+v (changes=%d), want only firewall", n.Configs, n.Changes)
	}
}

func TestFetchFleetDriftMemberReportsHTTPErrorAsUnknown(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/login", func(w http.ResponseWriter, _ *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "netgrip_http_session", Value: "ok", Path: "/"})
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/api/drift", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	n := fetchFleetDriftMember(FleetNode{ID: "ap1", Name: "AP 1", Address: srv.URL, Password: "good"})
	if n.Reachable || n.Error == "" {
		t.Fatalf("node = %+v, want unreachable with error", n)
	}
}

func TestAcceptFleetDriftBaselinePostsSnapshotToPeer(t *testing.T) {
	var snapshots atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("/api/login", func(w http.ResponseWriter, _ *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "netgrip_http_session", Value: "ok", Path: "/"})
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/api/config/snapshot", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		snapshots.Add(1)
		_ = json.NewEncoder(w).Encode(ConfigSnapshot{ID: "20261221-130000", Timestamp: 200, Configs: 10})
	})
	mux.HandleFunc("/api/drift", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(DriftProbe{HasBaseline: true, SnapshotID: "20261221-130000", SnapshotTS: 200, Changes: 0, Configs: []DriftConfig{}})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	seedFleet(t, []FleetNode{{ID: "ap1", Name: "AP 1", Address: srv.URL, Password: "good"}})

	node, err := AcceptFleetDriftBaseline("ap1")
	if err != nil {
		t.Fatalf("AcceptFleetDriftBaseline: %v", err)
	}
	if snapshots.Load() != 1 {
		t.Fatalf("snapshot calls = %d, want 1", snapshots.Load())
	}
	if !node.HasBaseline || node.Changes != 0 || node.SnapshotID != "20261221-130000" {
		t.Fatalf("node after baseline = %+v", node)
	}
}

func TestAcceptFleetDriftBaselineNeedsWriteCredential(t *testing.T) {
	seedFleet(t, []FleetNode{{ID: "ap1", Name: "AP 1", Address: "10.0.0.2", FleetToken: "viewer"}})
	if _, err := AcceptFleetDriftBaseline("ap1"); err == nil || !strings.Contains(err.Error(), "write credential") {
		t.Fatalf("err = %v, want write credential error", err)
	}
	if _, err := AcceptFleetDriftBaseline("nope"); err == nil {
		t.Fatal("unknown node must fail")
	}
}
