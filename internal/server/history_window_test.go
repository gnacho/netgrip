package server

import (
	"encoding/json"
	"net/http"
	"testing"
)

// The history endpoint is what the traffic card reads, and it now answers
// several windows (#1283). What must not change is the default: a client
// with no window gets the same payload it always got, and the extra keys
// travel beside it instead of replacing anything.
func TestHistoryEndpointKeepsTheDefaultPayloadAndAnswersWindows(t *testing.T) {
	s := New("http://127.0.0.1/ubus", "test", false, "", 8090)

	cases := []struct {
		target string
		window string
		step   int64
	}{
		// No window: the fine ring, 24h, five minute step.
		{"/api/history", "24h", 300},
		{"/api/history?window=24h", "24h", 300},
		{"/api/history?window=1h", "1h", 300},
		{"/api/history?window=7d", "7d", 3600},
		{"/api/history?window=30d", "30d", 21600},
		// An unknown window is not an error and not an invented ring.
		{"/api/history?window=90d", "24h", 300},
	}

	for _, c := range cases {
		rec := authedRequest(t, s, http.MethodGet, c.target, "")
		if rec.Code != http.StatusOK {
			t.Errorf("%s: status %d, body %s", c.target, rec.Code, rec.Body.String())
			continue
		}
		var body struct {
			Window      string            `json:"window"`
			StepSeconds int64             `json:"step_seconds"`
			Entries     []json.RawMessage `json:"entries"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Errorf("%s: not a JSON object: %v", c.target, err)
			continue
		}
		if body.Window != c.window {
			t.Errorf("%s: window = %q, want %q", c.target, body.Window, c.window)
		}
		if body.StepSeconds != c.step {
			t.Errorf("%s: step_seconds = %d, want %d", c.target, body.StepSeconds, c.step)
		}
		// entries is always present, even empty: the card distinguishes
		// "no history yet" from a failed request.
		if body.Entries == nil {
			t.Errorf("%s: entries is null, want a list", c.target)
		}
	}
}
