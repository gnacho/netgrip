package server

import (
	"encoding/json"
	"net/http"
	"testing"
)

// The SNMP write routes are registered by hand; these go through the mux so a
// typo in the route or a handler that does not exist fails here.
func TestSNMPWriteRoutesAnswer(t *testing.T) {
	s := New("http://127.0.0.1/ubus", "test", false, "", 8090)

	// No switch configured: both must refuse with a reason, not 404.
	// The plan is a preview and answers 400 for a bad request; the two
	// writes answer 500 through writeModuleResult. Both shapes must carry
	// the reason.
	for _, target := range []string{"/api/vlans/snmp/confirm", "/api/vlans/snmp/membership", "/api/vlans/snmp/plan"} {
		rec := authedRequest(t, s, http.MethodPost, target, `{"vid":20,"untagged":[],"tagged":[]}`)
		if rec.Code == http.StatusNotFound {
			t.Fatalf("%s is not routed", target)
		}
		if rec.Code != http.StatusInternalServerError && rec.Code != http.StatusBadRequest {
			t.Fatalf("%s = %d, body %s", target, rec.Code, rec.Body.String())
		}
		var body struct {
			Status string `json:"status"`
			Error  string `json:"error"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("%s: %v", target, err)
		}
		if body.Status != "failed" || body.Error == "" {
			t.Fatalf("%s: %+v", target, body)
		}
	}
}
