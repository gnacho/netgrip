package modules

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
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
		{"mac ok", UsteerSettings{MACList: &[]string{"00:00:5e:00:53:a1,0"}}, true},
		{"mac plain", UsteerSettings{MACList: &[]string{"00:00:5e:00:53:a1"}}, true},
		{"mac bad", UsteerSettings{MACList: &[]string{"nope"}}, false},
		{"mac bad level", UsteerSettings{MACList: &[]string{"00:00:5e:00:53:a1,9"}}, false},
		{"ssid empty", UsteerSettings{SSIDList: &[]string{""}}, false},
		{"ssid ok", UsteerSettings{SSIDList: &[]string{"HomeNet", "invitados"}}, true},
		// A network name is named by whoever set it up and every printable
		// character is valid in one, quotes included (#1738).
		{"ssid with quotes", UsteerSettings{SSIDList: &[]string{`Caf"e`, "Caf'e"}}, true},
		{"ssid like a shell", UsteerSettings{SSIDList: &[]string{"Caf; e", "Caf`e"}}, true},
		{"ssid not ASCII", UsteerSettings{SSIDList: &[]string{"Café; `niño`"}}, true},
		{"ssid with a line break", UsteerSettings{SSIDList: &[]string{"Caf\ne"}}, false},
		{"ssid with a carriage return", UsteerSettings{SSIDList: &[]string{"Caf\re"}}, false},
		{"ssid too long", UsteerSettings{SSIDList: &[]string{strings.Repeat("a", 33)}}, false},
		{"ssid of 32", UsteerSettings{SSIDList: &[]string{strings.Repeat("a", 32)}}, true},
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
	ops := usteerConfigOps(UsteerSettings{Aggressiveness: intPtr(2), SSIDList: &[]string{"HomeNet"}})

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
	ops := usteerConfigOps(UsteerSettings{MACList: &[]string{"00:00:5E:00:53:A1,0"}})
	found := false
	for _, op := range ops {
		if op.Kind == "uci_add_list" && op.Args[1] == "00:00:5e:00:53:a1,0" {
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

func TestApplyFleetUsteerPostsTheSettingsAndKeepsTheConfirm(t *testing.T) {
	var got map[string]any
	var kept string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/login":
			http.SetCookie(w, &http.Cookie{Name: "netgrip_session", Value: "tok", Path: "/"})
			w.WriteHeader(http.StatusNoContent)
		case "/api/usteer/profile":
			_ = json.NewEncoder(w).Encode(UsteerProfile{Installed: true, Running: true})
		case "/api/usteer/config":
			if c, err := r.Cookie("netgrip_session"); err != nil || c.Value != "tok" {
				http.Error(w, "no cookie", http.StatusUnauthorized)
				return
			}
			_ = json.NewDecoder(r.Body).Decode(&got)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": "applied", "state": UsteerProfile{Installed: true, Running: true},
				"confirm": map[string]any{"id": "c1", "expires": 1}, "change": "ch1",
			})
		case "/api/config/confirm":
			var body struct {
				ID string `json:"id"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			kept = body.ID
			_, _ = w.Write([]byte(`{"status":"kept"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	seedFleet(t, []FleetNode{{ID: "n1", Name: "rt3", Address: strings.TrimPrefix(srv.URL, "http://"), Password: "x"}})
	report, err := ApplyFleetUsteer([]string{"n1"}, UsteerSettings{Aggressiveness: intPtr(2)}, nil)
	if err != nil {
		t.Fatalf("ApplyFleetUsteer: %v", err)
	}
	if !report.OK || len(report.Results) != 1 || !report.Results[0].OK {
		t.Fatalf("no aplico: %+v", report)
	}
	if got["aggressiveness"] != float64(2) || got["confirm"] != true {
		t.Fatalf("el peer recibio %+v", got)
	}
	if kept != "c1" {
		t.Fatalf("kept = %q, want the armed confirm", kept)
	}
	if report.Results[0].Profile == nil || !report.Results[0].Profile.Running {
		t.Fatalf("perfil mal: %+v", report.Results[0].Profile)
	}
}

func TestApplyFleetUsteerReportsOldPanels(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/login" {
			http.SetCookie(w, &http.Cookie{Name: "netgrip_session", Value: "tok", Path: "/"})
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	seedFleet(t, []FleetNode{{ID: "n1", Name: "rt3", Address: strings.TrimPrefix(srv.URL, "http://"), Password: "x"}})
	report, err := ApplyFleetUsteer([]string{"n1"}, UsteerSettings{Aggressiveness: intPtr(2)}, nil)
	if err != nil {
		t.Fatalf("ApplyFleetUsteer: %v", err)
	}
	if report.OK || report.Results[0].OK {
		t.Fatalf("un 404 no puede ser OK: %+v", report)
	}
	if !strings.Contains(report.Results[0].Error, "update this node first") {
		t.Fatalf("mensaje poco claro: %q", report.Results[0].Error)
	}
}

// El executor recibe las ops tal cual; este test fija que un Op de uci_set
// generado aqui pasa la validacion de la allowlist.
func TestUsteerConfigOpsPassTheAllowlist(t *testing.T) {
	// The names are the ones a neighbour's router would answer with: the list
	// is written one add_list at a time, and that is where the stricter rule
	// was still being applied (#1738).
	names := []string{"a", "Caf; e", "Caf`e", `Caf"e`, "Caf'e", "Café; `niño`"}
	ops := usteerConfigOps(UsteerSettings{Aggressiveness: intPtr(2), SSIDList: &names})
	for _, op := range ops {
		if err := executor.Validate(op); err != nil {
			t.Fatalf("%+v rechazada: %v", op, err)
		}
	}
	// Every name reaches the list, so the test cannot pass by writing fewer.
	var written []string
	for _, op := range ops {
		if op.Kind == "uci_add_list" && op.Args[0] == "usteer.@usteer[0].ssid_list" {
			written = append(written, op.Args[1])
		}
	}
	if !slices.Equal(written, names) {
		t.Fatalf("the list written is %q, want %q", written, names)
	}
}
