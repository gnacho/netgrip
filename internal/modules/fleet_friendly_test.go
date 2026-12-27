package modules

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func withMovedCandidates(t *testing.T, bases ...string) {
	t.Helper()
	old := fleetMovedCandidateBases
	fleetMovedCandidateBases = func(string) []string { return bases }
	t.Cleanup(func() { fleetMovedCandidateBases = old })
}

func closedLocalAddress(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	return addr
}

func TestFleetLoginSuggestsMovedAddress(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/login" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	withMovedCandidates(t, srv.URL)

	old := closedLocalAddress(t)
	st := checkNodeUpdate(FleetNode{ID: "n1", Name: "rt2", Address: old, Password: "secreta"})
	if st.Reachable {
		t.Fatalf("un nodo en un puerto cerrado no es alcanzable: %+v", st)
	}
	if st.Problem != fleetProblemAddressChanged {
		t.Fatalf("problem = %q, want %q (%+v)", st.Problem, fleetProblemAddressChanged, st)
	}
	if st.SuggestedAddress != srv.URL {
		t.Fatalf("suggested = %q, want %q", st.SuggestedAddress, srv.URL)
	}
	if strings.Contains(st.SuggestedAddress, "Post ") {
		t.Fatalf("la pista no debe ser el error crudo: %q", st.SuggestedAddress)
	}
}

func TestFleetLoginMovedWithWrongPasswordStillSuggestsAddress(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "invalid credentials", http.StatusUnauthorized)
	}))
	defer srv.Close()
	withMovedCandidates(t, srv.URL)

	st := checkNodeUpdate(FleetNode{ID: "n1", Name: "rt2", Address: closedLocalAddress(t), Password: "mala"})
	if st.Problem != fleetProblemAddressChanged || st.SuggestedAddress != srv.URL {
		t.Fatalf("esperaba dirección movida con pista, tuve %+v", st)
	}
}

func TestFleetProbeTargetsUseSchemeDefaults(t *testing.T) {
	cases := map[string][]string{
		"https://192.168.8.3":      {"192.168.8.3:443"},
		"https://192.168.8.3:4443": {"192.168.8.3:4443"},
		"http://192.168.8.3":       {"192.168.8.3:8090"},
		"192.168.8.3:8091":         {"192.168.8.3:8091"},
		"192.168.8.3":              {"192.168.8.3:443", "192.168.8.3:8090"},
	}
	for in, want := range cases {
		got, err := fleetProbeTargets(in)
		if err != nil {
			t.Fatalf("%s: %v", in, err)
		}
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Errorf("fleetProbeTargets(%q) = %v, want %v", in, got, want)
		}
	}
}

// Un nodo guardado sin puerto que sirve en 443 sale en linea aunque el 8090
// este cerrado (#1499), y si no responde ninguno el error es el del ultimo.
func TestProbeFleetNodeBareAddressTriesHTTPSFirst(t *testing.T) {
	old := probeFleetDial
	t.Cleanup(func() { probeFleetDial = old })
	var dialed []string
	open := map[string]bool{}
	probeFleetDial = func(target string) error {
		dialed = append(dialed, target)
		if open[target] {
			return nil
		}
		return fmt.Errorf("dial tcp %s: connect: connection refused", target)
	}

	open["192.168.1.3:443"] = true
	if ok, err := probeFleetNode("192.168.1.3"); !ok || err != nil {
		t.Fatalf("esperaba en linea por 443, tuve %v %v", ok, err)
	}
	if strings.Join(dialed, ",") != "192.168.1.3:443" {
		t.Fatalf("con 443 abierto no debe probar 8090: %v", dialed)
	}

	dialed = nil
	open = map[string]bool{"192.168.1.3:8090": true}
	if ok, _ := probeFleetNode("192.168.1.3"); !ok {
		t.Fatal("un panel antiguo en 8090 debe seguir saliendo en linea")
	}

	dialed = nil
	open = map[string]bool{}
	ok, err := probeFleetNode("192.168.1.3")
	if ok || err == nil || !strings.Contains(err.Error(), ":8090") {
		t.Fatalf("esperaba fuera de linea con el error del 8090, tuve %v %v", ok, err)
	}
	if len(dialed) != 2 {
		t.Fatalf("esperaba dos intentos, tuve %v", dialed)
	}

	dialed = nil
	if ok, _ := probeFleetNode("https://192.168.1.3:4443"); ok || strings.Join(dialed, ",") != "192.168.1.3:4443" {
		t.Fatalf("un puerto explicito solo prueba ese: %v", dialed)
	}
}

func TestUpdateFleetNodeAddressPersistsAndClearsCaches(t *testing.T) {
	seedFleet(t, []FleetNode{{ID: "n1", Name: "rt2", Address: "192.168.8.3:8090", Password: "x"}})
	fleetMu.Lock()
	fleetStatuses["n1"] = FleetNodeStatus{ID: "n1", Reachable: false}
	fleetMu.Unlock()
	fleetMonitorMu.Lock()
	fleetMonitorNodes["n1"] = FleetMonitorNode{ID: "n1", Address: "192.168.8.3:8090"}
	fleetMonitorMu.Unlock()
	t.Cleanup(func() {
		fleetMu.Lock()
		delete(fleetStatuses, "n1")
		fleetMu.Unlock()
		fleetMonitorMu.Lock()
		delete(fleetMonitorNodes, "n1")
		fleetMonitorMu.Unlock()
	})

	if err := UpdateFleetNodeAddress("n1", "https://192.168.8.3"); err != nil {
		t.Fatalf("UpdateFleetNodeAddress: %v", err)
	}
	cfg, err := LoadFleetConfig()
	if err != nil {
		t.Fatalf("LoadFleetConfig: %v", err)
	}
	if len(cfg.Nodes) != 1 || cfg.Nodes[0].Address != "https://192.168.8.3" {
		t.Fatalf("dirección no guardada: %+v", cfg.Nodes)
	}
	fleetMu.RLock()
	_, statusCached := fleetStatuses["n1"]
	fleetMu.RUnlock()
	if statusCached {
		t.Fatal("el estado cacheado debía borrarse al cambiar la dirección")
	}
	fleetMonitorMu.Lock()
	_, monitorCached := fleetMonitorNodes["n1"]
	fleetMonitorMu.Unlock()
	if monitorCached {
		t.Fatal("la línea base del vigilante debía borrarse al cambiar la dirección")
	}
}

func TestFleetMonitorAlertMentionsSuggestedAddress(t *testing.T) {
	alerts := resetFleetMonitor(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := ln.Addr().String()
	seedFleet(t, []FleetNode{{ID: "a", Name: "rt1", Address: addr, Password: "secreta"}})

	CheckFleetReachability() // baseline online
	_ = ln.Close()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	withMovedCandidates(t, srv.URL)

	state := CheckFleetReachability()
	if len(*alerts) != 1 {
		t.Fatalf("alerts = %v", *alerts)
	}
	text := (*alerts)[0]
	if !strings.Contains(text, "no responde") || !strings.Contains(text, "su panel está en "+srv.URL) {
		t.Fatalf("el aviso debe decir dónde está el panel: %q", text)
	}
	if len(state.Nodes) != 1 || state.Nodes[0].SuggestedAddress != srv.URL {
		t.Fatalf("estado sin sugerencia: %+v", state.Nodes)
	}
}

func TestFetchUsteerPeerReadsRoleFromMode(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/login":
			http.SetCookie(w, &http.Cookie{Name: "netgrip_session", Value: "tok", Path: "/"})
			w.WriteHeader(http.StatusNoContent)
		case "/api/usteer/profile":
			// Older peer: profile has no role field.
			_ = json.NewEncoder(w).Encode(map[string]any{"installed": false})
		case "/api/mode":
			_ = json.NewEncoder(w).Encode(map[string]any{"role": "switch", "hardware_class": "switch"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	got := fetchUsteerPeer(FleetNode{
		ID: "sw1", Name: "switch",
		Address:  strings.TrimPrefix(srv.URL, "http://"),
		Password: "secreta",
	})
	if !got.Reachable || got.Profile == nil || got.Profile.Role != "switch" {
		t.Fatalf("esperaba rol switch leído de /api/mode: %+v", got)
	}
}

func TestEvaluateSkipsSwitchInRoamingChecks(t *testing.T) {
	local := profileFor("OfficeNet", "2025", true, true, true)
	local.Role = "router"
	local.RemoteHosts = []string{"192.168.8.2"}
	ap := profileFor("OfficeNet", "2025", true, true, true)
	ap.Role = "ap"
	ap.RemoteHosts = []string{"192.168.8.1"}
	sw := &UsteerProfile{Role: "switch", Installed: false, RemoteHosts: []string{}}

	nodes := []UsteerFleetNode{
		{ID: "local", Name: "gw", Address: "192.168.8.1", Local: true, Reachable: true, Profile: local},
		{ID: "n2", Name: "ap", Address: "192.168.8.2", Reachable: true, Profile: ap},
		{ID: "sw1", Name: "switch", Address: "192.168.8.3", Reachable: true, Profile: sw},
	}
	issues := evaluateUsteerFleet(nodes, "192.168.8.1")
	if len(issues) != 0 {
		t.Fatalf("un switch no debe generar avisos de roaming: %+v", issues)
	}
}

func TestFleetRoamingCheckIgnoresSwitchOnlyFleet(t *testing.T) {
	keepUsteerFleetCacheQuiet(t)
	local := UsteerFleetNode{ID: "local", Name: "gw", Local: true, Reachable: true,
		Profile: &UsteerProfile{Role: "router", Installed: true, Running: true}}
	sw := UsteerFleetNode{ID: "sw1", Name: "switch", Reachable: true,
		Profile: &UsteerProfile{Role: "switch"}}
	fleetPreflightCache.store(UsteerFleetReport{Nodes: []UsteerFleetNode{local, sw}})
	if _, ok := fleetRoamingCheck(); ok {
		t.Fatal("una flota con solo switches no debe emitir chequeo de roaming")
	}
}

func TestUnreachableDetailSuggestsMovedAddress(t *testing.T) {
	nodes := []UsteerFleetNode{
		{ID: "local", Name: "gw", Local: true, Reachable: true, Profile: profileFor("OfficeNet", "2025", true, true, true)},
		{
			ID: "n2", Name: "rt2", Address: "192.168.8.2:8090", Reachable: false,
			Problem: fleetProblemAddressChanged, SuggestedAddress: "https://192.168.8.2",
			Error: `Post "http://192.168.8.2:8090/api/login": dial tcp: connection refused`,
		},
	}
	issues := evaluateUsteerFleet(nodes, "192.168.8.1")
	if len(issues) != 1 || issues[0].Code != "node-unreachable" {
		t.Fatalf("issues = %+v", issues)
	}
	detail := issues[0].Detail
	if !strings.Contains(detail, "https://192.168.8.2") || strings.Contains(detail, `Post "`) {
		t.Fatalf("detalle poco amigable: %q", detail)
	}
}
