package modules

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const testUsteerShow = `usteer.@usteer[0]=usteer
usteer.@usteer[0].network='lan'
usteer.@usteer[0].syslog='1'
usteer.@usteer[0].local_mode='0'
usteer.@usteer[0].aggressiveness='2'
usteer.@usteer[0].ssid_list='temiscira' 'invitados'
usteer.@usteer[0].aggressiveness_mac_list='b0:e9:fe:f4:8c:96' 'e4:65:b8:ca:40:84'
`

const testWirelessShow = `wireless.radio0=wifi-device
wireless.radio0.band='5g'
wireless.radio0.random_bssid='0'
wireless.radio1=wifi-device
wireless.radio1.band='2g'
wireless.radio1.random_bssid='1'
wireless.default_radio0=wifi-iface
wireless.default_radio0.device='radio0'
wireless.default_radio0.mode='ap'
wireless.default_radio0.ssid='temiscira'
wireless.default_radio0.network='lan'
wireless.default_radio0.encryption='sae-mixed'
wireless.default_radio0.ieee80211k='1'
wireless.default_radio0.ieee80211v='1'
wireless.default_radio0.ieee80211r='1'
wireless.default_radio0.mobility_domain='2025'
wireless.default_radio1=wifi-iface
wireless.default_radio1.device='radio1'
wireless.default_radio1.mode='ap'
wireless.default_radio1.ssid='temiscira'
wireless.default_radio1.network='lan'
wireless.default_radio1.ieee80211k='1'
wireless.default_radio1.ieee80211v='0'
wireless.default_radio1.ieee80211r='1'
wireless.default_radio1.mobility_domain='2025'
wireless.guest_radio0=wifi-iface
wireless.guest_radio0.device='radio0'
wireless.guest_radio0.mode='ap'
wireless.guest_radio0.ssid='invitados'
wireless.guest_radio0.network='lan'
wireless.guest_radio0.disabled='1'
wireless.sta_radio1=wifi-iface
wireless.sta_radio1.device='radio1'
wireless.sta_radio1.mode='sta'
wireless.sta_radio1.ssid='uplink'
`

func TestParseUsteerProfile(t *testing.T) {
	p := parseUsteerProfile(testUsteerShow, testWirelessShow, true, true, []string{"192.168.1.2"})

	if !p.Installed || !p.Running {
		t.Fatalf("installed/running mal: %+v", p)
	}
	if len(p.Network) != 1 || p.Network[0] != "lan" {
		t.Fatalf("network mal: %v", p.Network)
	}
	if p.Aggressiveness != 2 {
		t.Fatalf("aggressiveness mal: %d", p.Aggressiveness)
	}
	if len(p.SSIDList) != 2 || p.SSIDList[1] != "invitados" {
		t.Fatalf("ssid_list mal: %v", p.SSIDList)
	}
	if len(p.MACList) != 2 {
		t.Fatalf("mac list mal: %v", p.MACList)
	}
	if len(p.RemoteHosts) != 1 {
		t.Fatalf("remote hosts mal: %v", p.RemoteHosts)
	}

	// Disabled and non-AP interfaces are dropped: they cannot steer anyone.
	if len(p.Ifaces) != 2 {
		t.Fatalf("esperaba 2 ifaces AP activas, hay %d: %+v", len(p.Ifaces), p.Ifaces)
	}
	if !p.Ifaces[0].K || !p.Ifaces[0].V || !p.Ifaces[0].R || p.Ifaces[0].MobilityDomain != "2025" {
		t.Fatalf("iface radio0 mal: %+v", p.Ifaces[0])
	}
	if p.Ifaces[1].V {
		t.Fatalf("radio1 deberia tener 802.11v apagado: %+v", p.Ifaces[1])
	}
	if !p.Ifaces[1].RandomBSSID {
		t.Fatalf("radio1 tiene random_bssid=1 y no se marco: %+v", p.Ifaces[1])
	}
	if p.Ifaces[0].RandomBSSID {
		t.Fatalf("radio0 no tiene random_bssid y se marco: %+v", p.Ifaces[0])
	}
}

func profileFor(ssid, domain string, k, v, r bool) *UsteerProfile {
	return &UsteerProfile{
		Installed: true,
		Running:   true,
		Network:   []string{"lan"},
		Ifaces: []UsteerIface{{
			Section: "default_radio0", Device: "radio0", Network: "lan", SSID: ssid,
			K: k, V: v, R: r, MobilityDomain: domain,
		}},
		RemoteHosts: []string{},
	}
}

func issueCodes(issues []UsteerFleetIssue) []string {
	out := []string{}
	for _, is := range issues {
		out = append(out, is.Code)
	}
	return out
}

func hasCode(issues []UsteerFleetIssue, code string) bool {
	for _, is := range issues {
		if is.Code == code {
			return true
		}
	}
	return false
}

func TestEvaluateFlagsMobilityDomainMismatch(t *testing.T) {
	local := profileFor("temiscira", "2025", true, true, true)
	local.RemoteHosts = []string{"192.168.1.2"}
	peer := profileFor("temiscira", "9999", true, true, true)
	peer.RemoteHosts = []string{"192.168.1.1"}

	nodes := []UsteerFleetNode{
		{ID: "local", Name: "ax9000", Address: "192.168.1.1", Local: true, Reachable: true, Profile: local},
		{ID: "n2", Name: "rt2", Address: "192.168.1.2:8090", Reachable: true, Profile: peer},
	}
	issues := evaluateUsteerFleet(nodes, "192.168.1.1")
	if !hasCode(issues, "mobility-domain-mismatch") {
		t.Fatalf("falta mobility-domain-mismatch: %v", issueCodes(issues))
	}
	if hasCode(issues, "not-seen") {
		t.Fatalf("los dos nodos se ven, no deberia haber not-seen: %v", issueCodes(issues))
	}
}

func TestEvaluateFlagsSteeringFlags(t *testing.T) {
	nodes := []UsteerFleetNode{
		{ID: "local", Name: "ax9000", Address: "192.168.1.1", Local: true, Reachable: true,
			Profile: profileFor("temiscira", "2025", true, false, true)},
	}
	issues := evaluateUsteerFleet(nodes, "192.168.1.1")
	if !hasCode(issues, "steering-disabled") {
		t.Fatalf("falta steering-disabled: %v", issueCodes(issues))
	}
}

func TestEvaluateFlagsNodeNotSeen(t *testing.T) {
	local := profileFor("temiscira", "2025", true, true, true)
	local.RemoteHosts = []string{"192.168.1.2"}
	peer := profileFor("temiscira", "2025", true, true, true)
	peer.RemoteHosts = []string{"192.168.1.1"}

	nodes := []UsteerFleetNode{
		{ID: "local", Name: "ax9000", Address: "192.168.1.1", Local: true, Reachable: true, Profile: local},
		{ID: "n2", Name: "rt2", Address: "192.168.1.2", Reachable: true, Profile: peer},
		{ID: "n3", Name: "rt3", Address: "192.168.1.3", Reachable: true, Profile: profileFor("temiscira", "2025", true, true, true)},
	}
	issues := evaluateUsteerFleet(nodes, "192.168.1.1")
	if !hasCode(issues, "not-seen") {
		t.Fatalf("falta not-seen: %v", issueCodes(issues))
	}
	found := false
	for _, is := range issues {
		if is.Code == "not-seen" && is.NodeID == "local" && strings.Contains(is.Detail, "192.168.1.3") {
			found = true
		}
	}
	if !found {
		t.Fatalf("esperaba que el nodo local no viera a 192.168.1.3: %+v", issues)
	}
}

func TestEvaluateSkipsUnreachablePeers(t *testing.T) {
	local := profileFor("temiscira", "2025", true, true, true)
	local.RemoteHosts = []string{}
	nodes := []UsteerFleetNode{
		{ID: "local", Name: "ax9000", Address: "192.168.1.1", Local: true, Reachable: true, Profile: local},
		{ID: "n2", Name: "rt2", Address: "192.168.1.2", Reachable: false, Error: "unreachable"},
	}
	issues := evaluateUsteerFleet(nodes, "192.168.1.1")
	if !hasCode(issues, "node-unreachable") {
		t.Fatalf("falta node-unreachable: %v", issueCodes(issues))
	}
	if hasCode(issues, "not-seen") {
		t.Fatalf("no deberia exigir ver a un nodo caido: %v", issueCodes(issues))
	}
}

func TestEvaluateFlagsStoppedUsteer(t *testing.T) {
	p := profileFor("temiscira", "2025", true, true, true)
	p.Running = false
	nodes := []UsteerFleetNode{
		{ID: "local", Name: "ax9000", Address: "192.168.1.1", Local: true, Reachable: true, Profile: p},
	}
	issues := evaluateUsteerFleet(nodes, "192.168.1.1")
	if !hasCode(issues, "usteer-stopped") {
		t.Fatalf("falta usteer-stopped: %v", issueCodes(issues))
	}
}

func TestFetchUsteerPeerReadsTheProfileEndpoint(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/login":
			http.SetCookie(w, &http.Cookie{Name: "netgrip_session", Value: "tok", Path: "/"})
			w.WriteHeader(http.StatusNoContent)
		case "/api/usteer/profile":
			c, err := r.Cookie("netgrip_session")
			if err != nil || c.Value != "tok" {
				http.Error(w, "no cookie", http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(UsteerProfile{
				Installed: true, Running: true, Network: []string{"lan"},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	node := FleetNode{
		ID: "n1", Name: "rt2",
		Address:  strings.TrimPrefix(srv.URL, "http://"),
		Password: "secreta",
	}
	got := fetchUsteerPeer(node)
	if !got.Reachable || got.Profile == nil {
		t.Fatalf("no leyo el perfil: %+v", got)
	}
	if !got.Profile.Running {
		t.Fatalf("perfil inesperado: %+v", got.Profile)
	}
}

func TestFetchUsteerPeerReportsOldPanels(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/login":
			http.SetCookie(w, &http.Cookie{Name: "netgrip_session", Value: "tok", Path: "/"})
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	node := FleetNode{
		ID: "n1", Name: "rt2",
		Address:  strings.TrimPrefix(srv.URL, "http://"),
		Password: "secreta",
	}
	got := fetchUsteerPeer(node)
	if got.Reachable {
		t.Fatalf("un 404 no es alcanzable para el preflight: %+v", got)
	}
	if !strings.Contains(got.Error, "update this node first") {
		t.Fatalf("mensaje poco claro: %q", got.Error)
	}
}

func TestUsteerDrift(t *testing.T) {
	ref := &UsteerProfile{
		Aggressiveness:      2,
		BandSteeringMinSNR:  -55,
		RoamScanSNR:         -65,
		SignalDiffThreshold: 8,
		SSIDList:            []string{"temiscira", "invitados"},
	}
	same := &UsteerProfile{
		Aggressiveness:      2,
		BandSteeringMinSNR:  -55,
		RoamScanSNR:         -65,
		SignalDiffThreshold: 8,
		SSIDList:            []string{"invitados", "temiscira"},
	}
	if got := usteerDrift(ref, same); len(got) != 0 {
		t.Fatalf("same setup should not drift (list order is not a change): %v", got)
	}

	other := *same
	other.RoamScanSNR = -75
	other.Aggressiveness = 1
	other.SSIDList = []string{"temiscira"}
	got := usteerDrift(ref, &other)
	want := []string{"aggressiveness", "roam_scan_snr", "ssid_list"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("drift = %v, want %v", got, want)
	}
}

// keepUsteerFleetCacheQuiet is for any test that calls RunSelfTest or
// fleetRoamingCheck without caring about the fleet: a nil or stale cache
// starts a real background refresh (real LoadFleetConfig, real network),
// which can outlive the test and race with every other test in this package
// that pokes fleetConfigPath. Storing an empty, fresh report keeps the cache
// from ever doing that during the call.
func keepUsteerFleetCacheQuiet(t *testing.T) {
	t.Helper()
	fleetPreflightCache.store(UsteerFleetReport{Nodes: []UsteerFleetNode{{ID: "local", Local: true, Reachable: true}}})
	t.Cleanup(resetUsteerPreflightCache)
}

func TestFleetRoamingCheckNeedsAFleet(t *testing.T) {
	keepUsteerFleetCacheQuiet(t)

	// Only this node: no row at all, there is nothing to steer between.
	if _, ok := fleetRoamingCheck(); ok {
		t.Fatal("a single node must not emit a roaming check")
	}
}

func TestFleetRoamingCheckReportsDriftAsInfo(t *testing.T) {
	resetUsteerPreflightCache()
	defer resetUsteerPreflightCache()

	local := UsteerFleetNode{ID: "local", Name: "casa", Local: true, Reachable: true}
	peer := UsteerFleetNode{
		ID: "n2", Name: "AP salón", Address: "192.168.8.2",
		Reachable: true,
		Drift:     []string{"aggressiveness", "roam_scan_snr"},
	}
	fleetPreflightCache.store(UsteerFleetReport{Nodes: []UsteerFleetNode{local, peer}, OK: true})

	check, ok := fleetRoamingCheck()
	if !ok {
		t.Fatal("expected a check for a fleet with a second node")
	}
	if check.OK || !check.Info {
		t.Fatalf("drift is a warning, not an error: %+v", check)
	}
	if !strings.Contains(check.Detail, "AP salón") || !strings.Contains(check.Detail, "roaming threshold") {
		t.Fatalf("detail should name the node and the field: %q", check.Detail)
	}
}

func TestFleetRoamingCheckTreatsAnErrorAsFault(t *testing.T) {
	resetUsteerPreflightCache()
	defer resetUsteerPreflightCache()

	local := UsteerFleetNode{ID: "local", Name: "casa", Local: true, Reachable: true}
	peer := UsteerFleetNode{ID: "n2", Name: "AP salón", Address: "192.168.8.2"}
	fleetPreflightCache.store(UsteerFleetReport{
		Nodes:  []UsteerFleetNode{local, peer},
		Issues: []UsteerFleetIssue{{Code: "node-unreachable", Severity: "error", NodeID: "n2", Detail: "AP salón: dial tcp: i/o timeout"}},
	})

	check, ok := fleetRoamingCheck()
	if !ok {
		t.Fatal("expected a check")
	}
	if check.OK || check.Info {
		t.Fatalf("an unreachable node is a fault, not a warning: %+v", check)
	}
}

func TestUsteerPreflightCacheServesWhileRefreshing(t *testing.T) {
	var calls int32
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	c := &usteerPreflightCache{
		ttl: time.Minute,
		run: func() (UsteerFleetReport, error) {
			atomic.AddInt32(&calls, 1)
			select {
			case started <- struct{}{}:
			default:
			}
			<-release
			return UsteerFleetReport{Nodes: []UsteerFleetNode{{ID: "fresh", Local: true, Reachable: true}}}, nil
		},
	}

	// A fresh cache answers with what it has and does not touch the network.
	c.store(UsteerFleetReport{Nodes: []UsteerFleetNode{{ID: "cached", Local: true, Reachable: true}}})
	if got := c.get(); got == nil || got.Nodes[0].ID != "cached" {
		t.Fatalf("fresh cache should serve itself, got %+v", got)
	}
	if n := atomic.LoadInt32(&calls); n != 0 {
		t.Fatalf("fresh cache started %d refreshes, want 0", n)
	}

	// A stale cache still answers immediately, with the old data, and starts
	// exactly one refresh even if asked several times while it is in flight.
	c.mu.Lock()
	c.at = time.Now().Add(-2 * time.Minute)
	c.mu.Unlock()
	if got := c.get(); got == nil || got.Nodes[0].ID != "cached" {
		t.Fatalf("stale cache should answer with what it has, got %+v", got)
	}
	<-started
	c.get()
	c.get()
	if n := atomic.LoadInt32(&calls); n != 1 {
		t.Fatalf("refresh ran %d times, want 1", n)
	}

	close(release)
	deadline := time.Now().Add(2 * time.Second)
	for {
		got := c.get()
		if got != nil && got.Nodes[0].ID == "fresh" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("refresh never populated the cache: %+v", got)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestUsteerPreflightCacheIgnoresARefreshStartedBeforeAReset(t *testing.T) {
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	c := &usteerPreflightCache{
		ttl: time.Minute,
		run: func() (UsteerFleetReport, error) {
			select {
			case started <- struct{}{}:
			default:
			}
			<-release
			return UsteerFleetReport{Nodes: []UsteerFleetNode{{ID: "old", Local: true, Reachable: true}}}, nil
		},
	}

	c.store(UsteerFleetReport{Nodes: []UsteerFleetNode{{ID: "old", Local: true, Reachable: true}}})
	c.mu.Lock()
	c.at = time.Now().Add(-2 * time.Minute)
	c.mu.Unlock()
	c.get()
	<-started

	// The fleet changed while the refresh was running: the answer belongs to
	// the old fleet and must not overwrite the new one.
	c.reset()
	c.store(UsteerFleetReport{Nodes: []UsteerFleetNode{{ID: "new", Local: true, Reachable: true}}})
	close(release)
	time.Sleep(50 * time.Millisecond)

	if got := c.get(); got == nil || got.Nodes[0].ID != "new" {
		t.Fatalf("an in-flight refresh overwrote a newer answer: %+v", got)
	}
}

func TestUsteerFleetMonitorTickSkipsWithoutAFleet(t *testing.T) {
	old := fleetConfigPath
	dir := t.TempDir()
	fleetConfigPath = dir + "/fleet.json"
	t.Cleanup(func() { fleetConfigPath = old })
	t.Cleanup(resetUsteerPreflightCache)

	var ran int32
	prevRun := fleetPreflightCache.swapRun(func() (UsteerFleetReport, error) {
		atomic.StoreInt32(&ran, 1)
		return UsteerFleetReport{}, nil
	})
	t.Cleanup(func() { fleetPreflightCache.swapRun(prevRun) })

	// No fleet.json at all: nothing to compare against, so the tick must not
	// even read the local steering setup.
	usteerFleetMonitorTick()
	if atomic.LoadInt32(&ran) != 0 {
		t.Fatal("tick ran the preflight with no fleet configured")
	}

	data, err := json.Marshal(FleetConfig{Nodes: []FleetNode{{ID: "n2", Name: "AP salón", Address: "192.168.8.2"}}})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if err := SaveFleetConfigFromBytes(data); err != nil {
		t.Fatalf("SaveFleetConfigFromBytes: %v", err)
	}
	atomic.StoreInt32(&ran, 0)
	usteerFleetMonitorTick()
	if atomic.LoadInt32(&ran) == 0 {
		t.Fatal("tick did not run the preflight with a fleet configured")
	}
}
