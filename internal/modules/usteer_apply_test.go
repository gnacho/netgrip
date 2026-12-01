package modules

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gnacho/netgrip/internal/executor"
)

func intPtr(v int) *int { return &v }

func TestUsteerSettingsValidate(t *testing.T) {
	cases := []struct {
		name string
		in   UsteerSettings
		ok   bool
	}{
		{"empty", UsteerSettings{}, true},
		{"aggressiveness ok", UsteerSettings{Aggressiveness: intPtr(2)}, true},
		{"aggressiveness high", UsteerSettings{Aggressiveness: intPtr(5)}, false},
		{"negative aggression", UsteerSettings{Aggressiveness: intPtr(-1)}, false},
		{"roam scan", UsteerSettings{RoamScanSNR: intPtr(-65)}, true},
		{"roam scan positive", UsteerSettings{RoamScanSNR: intPtr(10)}, false},
		{"mac ok", UsteerSettings{MACList: &[]string{"b0:e9:fe:f4:8c:96,0"}}, true},
		{"mac plain", UsteerSettings{MACList: &[]string{"b0:e9:fe:f4:8c:96"}}, true},
		{"mac bad", UsteerSettings{MACList: &[]string{"nope"}}, false},
		{"mac bad level", UsteerSettings{MACList: &[]string{"b0:e9:fe:f4:8c:96,9"}}, false},
		{"ssid empty", UsteerSettings{SSIDList: &[]string{""}}, false},
		{"ssid ok", UsteerSettings{SSIDList: &[]string{"temiscira", "invitados"}}, true},
	}
	for _, c := range cases {
		err := c.in.validate()
		if c.ok && err != nil {
			t.Fatalf("%s: no deberia fallar: %v", c.name, err)
		}
		if !c.ok && err == nil {
			t.Fatalf("%s: deberia fallar", c.name)
		}
	}
}

func TestUsteerConfigOpsOnlyTouchesWhatIsSet(t *testing.T) {
	ops := usteerConfigOps(UsteerSettings{Aggressiveness: intPtr(2), SSIDList: &[]string{"temiscira"}})

	kinds := []string{}
	for _, op := range ops {
		kinds = append(kinds, op.Kind)
	}
	want := []string{"uci_set", "uci_delete", "uci_add_list", "uci_commit"}
	if strings.Join(kinds, ",") != strings.Join(want, ",") {
		t.Fatalf("kinds = %v, want %v", kinds, want)
	}
	if ops[0].Args[0] != "usteer.@usteer[0].aggressiveness" || ops[0].Args[1] != "2" {
		t.Fatalf("op de aggressiveness mal: %+v", ops[0])
	}
	if ops[3].Args[0] != "usteer" {
		t.Fatalf("commit mal: %+v", ops[3])
	}
}

func TestUsteerConfigOpsLowercasesMACs(t *testing.T) {
	ops := usteerConfigOps(UsteerSettings{MACList: &[]string{"B0:E9:FE:F4:8C:96,0"}})
	found := false
	for _, op := range ops {
		if op.Kind == "uci_add_list" && op.Args[1] == "b0:e9:fe:f4:8c:96,0" {
			found = true
		}
	}
	if !found {
		t.Fatalf("la MAC no se normalizo a minusculas: %+v", ops)
	}
}

func TestUsteerConfigOpsEmptyAddsOnlyCommit(t *testing.T) {
	ops := usteerConfigOps(UsteerSettings{})
	if len(ops) != 1 || ops[0].Kind != "uci_commit" {
		t.Fatalf("esperaba solo el commit: %+v", ops)
	}
}

func TestApplyUsteerOnPeerPostsTheSettings(t *testing.T) {
	var got UsteerSettings
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/login":
			http.SetCookie(w, &http.Cookie{Name: "netgrip_session", Value: "tok", Path: "/"})
			w.WriteHeader(http.StatusNoContent)
		case "/api/usteer/config":
			if c, err := r.Cookie("netgrip_session"); err != nil || c.Value != "tok" {
				http.Error(w, "no cookie", http.StatusUnauthorized)
				return
			}
			_ = json.NewDecoder(r.Body).Decode(&got)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"applied": true, "restarted": true,
				"profile": UsteerProfile{Installed: true, Running: true},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	node := FleetNode{ID: "n1", Name: "rt3", Address: strings.TrimPrefix(srv.URL, "http://"), Password: "x"}
	res := applyUsteerOnPeer(node, UsteerSettings{Aggressiveness: intPtr(2)})
	if !res.OK || !res.Restarted {
		t.Fatalf("no aplico: %+v", res)
	}
	if got.Aggressiveness == nil || *got.Aggressiveness != 2 {
		t.Fatalf("el peer recibio %+v", got)
	}
	if res.Profile == nil || !res.Profile.Running {
		t.Fatalf("perfil mal: %+v", res.Profile)
	}
}

func TestApplyUsteerOnPeerReportsOldPanels(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/login" {
			http.SetCookie(w, &http.Cookie{Name: "netgrip_session", Value: "tok", Path: "/"})
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	node := FleetNode{ID: "n1", Name: "rt3", Address: strings.TrimPrefix(srv.URL, "http://"), Password: "x"}
	res := applyUsteerOnPeer(node, UsteerSettings{Aggressiveness: intPtr(2)})
	if res.OK {
		t.Fatalf("un 404 no puede ser OK: %+v", res)
	}
	if !strings.Contains(res.Error, "update this node first") {
		t.Fatalf("mensaje poco claro: %q", res.Error)
	}
}

// El executor recibe las ops tal cual; este test fija que un Op de uci_set
// generado aqui pasa la validacion de la allowlist.
func TestUsteerConfigOpsPassTheAllowlist(t *testing.T) {
	for _, op := range usteerConfigOps(UsteerSettings{Aggressiveness: intPtr(2), SSIDList: &[]string{"a"}}) {
		if err := executor.Validate(op); err != nil {
			t.Fatalf("%+v rechazada: %v", op, err)
		}
	}
}
