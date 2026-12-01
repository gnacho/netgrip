package modules

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// The push must send the newest copy. ListSnapshots answers newest first, and
// taking the last element pushed the oldest: invisible with one snapshot,
// wrong with several (#945).
func TestPushLatestSnapshotSendsTheNewest(t *testing.T) {
	dir := useTempSnapshotDir(t)
	base := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	writeSnapshot(t, dir, "20261201-090000", base)
	writeSnapshot(t, dir, "20261201-100000", base.Add(time.Hour))

	cfgPath := filepath.Join(t.TempDir(), "push-config.json")
	body, _ := json.Marshal(PushConfig{ServerURL: "placeholder", RouterID: "rt-test", Token: "t"})
	if err := os.WriteFile(cfgPath, body, 0600); err != nil {
		t.Fatal(err)
	}
	oldPath := pushConfigPath
	pushConfigPath = cfgPath
	t.Cleanup(func() { pushConfigPath = oldPath })

	var gotID string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotID = r.Header.Get("X-Snapshot-ID")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	// The URL is only known once the test server exists.
	body, _ = json.Marshal(PushConfig{ServerURL: srv.URL, RouterID: "rt-test", Token: "t"})
	if err := os.WriteFile(cfgPath, body, 0600); err != nil {
		t.Fatal(err)
	}

	result := PushLatestSnapshot()
	if !result.Ok {
		t.Fatalf("push failed: %+v", result)
	}
	if gotID != "20261201-100000" {
		t.Fatalf("pushed snapshot %q, want the newest 20261201-100000", gotID)
	}
	if result.SnapshotID != "20261201-100000" {
		t.Fatalf("result names %q, want the newest", result.SnapshotID)
	}
}
