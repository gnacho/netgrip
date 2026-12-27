package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/gnacho/netgrip/internal/modules"
	"github.com/gnacho/netgrip/internal/ubus"
)

func TestClientRestrictionsHandler(t *testing.T) {
	dir := t.TempDir()
	const mac = "aa:bb:cc:00:00:01"
	parental := filepath.Join(dir, "parental.json")
	if err := os.WriteFile(parental, []byte(`{"`+mac+`":{"enabled":true,"days":[3],"start":"22:00","end":"07:00"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	ubus.SetBackendForTest(t, &fakeWirelessBackend{})
	modules.SetUciExecForTest(t, func(...string) ([]byte, error) { return nil, errors.New("no uci in test") })
	modules.SetGatewaySSHForTest(t, func(string) (string, error) { return "", errors.New("no gateway in test") })
	modules.SetClientsSeamsForTest(t, modules.ClientsSeams{
		LeaseFile:           filepath.Join(dir, "leases"),
		ArpFile:             filepath.Join(dir, "arp"),
		BridgeFdb:           func() map[string][]string { return map[string][]string{"lan1": {mac}} },
		RouterClock:         func() (time.Time, bool) { return time.Date(2026, 10, 7, 12, 0, 0, 0, time.UTC), true },
		ParentalPath:        parental,
		ParentalAppliedPath: filepath.Join(dir, "applied.json"),
		QuotaConfigFile:     filepath.Join(dir, "quota.json"),
		QuotaStateFile:      filepath.Join(dir, "quota-state.json"),
	})
	s := New("http://127.0.0.1/ubus", "test", false, "", 0)

	const path = "/api/clients/restrictions"
	rec := authedRequest(t, s, "GET", path+"?mac="+mac+"&at=2026-10-08T01:00", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	var res modules.ClientRestrictions
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, r := range res.Restrictions {
		found = found || (r.Type == "parental" && r.Until == "2026-10-08T07:00")
	}
	if !found || res.Now {
		t.Errorf("answer = %s", rec.Body.String())
	}

	for _, query := range []string{"", "?mac=nope", "?mac=" + mac + "&at=nope"} {
		if rec := authedRequest(t, s, "GET", path+query, ""); rec.Code != http.StatusBadRequest {
			t.Errorf("%q: status %d, want 400", query, rec.Code)
		}
	}

	anon := httptest.NewRecorder()
	s.mux.ServeHTTP(anon, httptest.NewRequest("GET", path+"?mac="+mac, nil))
	if anon.Code != http.StatusUnauthorized {
		t.Errorf("without a session: status %d, want 401", anon.Code)
	}
}
