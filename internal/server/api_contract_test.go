package server

import (
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"testing"

	"github.com/gnacho/netgrip/internal/modules"
)

// The JSON keys a read endpoint answers are a contract: the MCP server,
// NetPulse's integration and scripts outside this repo read them. tsgen
// keeps the TypeScript types in step with the Go structs, which means a
// field renamed on both sides regenerates fine and passes every test we
// run, while anything outside the repo breaks (#1285).
//
// This pins the sorted top-level keys each stable read endpoint answers.
// Anything that changes the shape fails here until the golden is
// regenerated on purpose:
//
//	UPDATE_GOLDEN=1 go test ./internal/server/ -run TestAPIResponseKeysMatchTheGolden
var apiContractRoutes = []string{
	"/api/version",
	"/api/history",
	"/api/history?window=7d",
	"/api/clients",
	"/api/capabilities",
	"/api/thermal",
	"/api/fan",
	"/api/tls",
	"/api/acme",
	"/api/wan/usb",
	"/api/repeater",
	"/api/ethports",
	"/api/dns",
	"/api/wan",
	"/api/mode",
	"/api/storage",
	"/api/mesh",
	"/api/update",
	"/api/update/status",
	"/api/selfupdate/status",
}

func TestAPIResponseKeysMatchTheGolden(t *testing.T) {
	s := New("http://127.0.0.1/ubus", "test", false, "", 8090)

	// The golden must not depend on the machine running it: /api/capabilities
	// has `pm` omitempty, so a box with apk-tools answers with the key and a
	// CI runner without either package manager answers without it. Pinning
	// the capabilities probe to a fixed router keeps the shape stable.
	modules.SetCapabilitySeamsForTest(t,
		func(name string) (string, error) {
			if name == "apk" {
				return "/usr/bin/apk", nil
			}
			return "", exec.ErrNotFound
		},
		func(string) (os.FileInfo, error) { return nil, os.ErrNotExist },
	)

	got := map[string][]string{}
	for _, target := range apiContractRoutes {
		rec := authedRequest(t, s, http.MethodGet, target, "")
		if rec.Code != http.StatusOK {
			// A route that stopped answering 200 in the test harness is
			// itself a contract problem for this test: the golden cannot
			// say anything about a body it never saw.
			t.Fatalf("%s: status %d, body %s", target, rec.Code, rec.Body.String())
		}
		var body map[string]json.RawMessage
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("%s: answer is not a JSON object: %v", target, err)
		}
		keys := make([]string, 0, len(body))
		for k := range body {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		got[target] = keys
	}

	goldenPath := filepath.Join("testdata", "api_contract.golden")
	if os.Getenv("UPDATE_GOLDEN") == "1" {
		data, err := json.MarshalIndent(got, "", "  ")
		if err != nil {
			t.Fatalf("marshal golden: %v", err)
		}
		if err := os.WriteFile(goldenPath, append(data, '\n'), 0644); err != nil {
			t.Fatalf("write golden: %v", err)
		}
		t.Logf("golden rewritten with %d endpoints", len(got))
		return
	}

	raw, err := os.ReadFile(goldenPath)
	if err != nil {
		t.Fatalf("read golden: %v (run UPDATE_GOLDEN=1 to create it)", err)
	}
	var want map[string][]string
	if err := json.Unmarshal(raw, &want); err != nil {
		t.Fatalf("golden is not valid JSON: %v", err)
	}

	for _, target := range apiContractRoutes {
		w, ok := want[target]
		if !ok {
			t.Errorf("%s: not in the golden; regenerate it or remove the route from the list", target)
			continue
		}
		if !equalStrings(got[target], w) {
			t.Errorf("%s: keys %v, golden says %v", target, got[target], w)
		}
	}
	// A stale entry is as bad as a missing one: it means the route was
	// dropped from the list without the golden following it.
	for target := range want {
		found := false
		for _, r := range apiContractRoutes {
			if r == target {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("golden has %s, which the test no longer checks", target)
		}
	}
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
