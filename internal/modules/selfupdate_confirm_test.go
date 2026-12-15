package modules

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// withTempUpdateMarkers points both markers at a temporary directory, so a
// test never reads or writes the real /etc/netgrip.
func withTempUpdateMarkers(t *testing.T) (pending, unconfirmed string) {
	t.Helper()
	dir := t.TempDir()
	pending = filepath.Join(dir, "update-pending.json")
	unconfirmed = filepath.Join(dir, "update-unconfirmed.json")

	oldP, oldU := pendingUpdatePath, unconfirmedUpdatePath
	pendingUpdatePath, unconfirmedUpdatePath = pending, unconfirmed
	t.Cleanup(func() { pendingUpdatePath, unconfirmedUpdatePath = oldP, oldU })
	return pending, unconfirmed
}

// The version that came back is the one that was installed: the marker goes
// away and nothing is left to warn about.
func TestConfirmSelfUpdateClearsTheMarkerOnTheExpectedVersion(t *testing.T) {
	pending, unconfirmed := withTempUpdateMarkers(t)

	markUpdatePending(PendingUpdate{From: "1.2.3", To: "v1.2.4", At: 10})
	if _, err := os.Stat(pending); err != nil {
		t.Fatalf("the pending marker was not written: %v", err)
	}

	ConfirmSelfUpdate("1.2.4")

	if _, err := os.Stat(pending); !os.IsNotExist(err) {
		t.Fatalf("the pending marker survived a confirmed update (err=%v)", err)
	}
	if _, err := os.Stat(unconfirmed); !os.IsNotExist(err) {
		t.Fatal("a confirmed update left an unconfirmed record behind")
	}
	if got := GetUnconfirmedUpdate(); got != nil {
		t.Fatalf("GetUnconfirmedUpdate = %+v, want nil", got)
	}
}

// The update installed and the old binary came back: this is the case that
// used to be reported as a successful update.
func TestConfirmSelfUpdateRecordsAVersionThatDidNotTake(t *testing.T) {
	_, unconfirmed := withTempUpdateMarkers(t)

	markUpdatePending(PendingUpdate{From: "1.2.3", To: "v1.2.4", At: 99})
	ConfirmSelfUpdate("1.2.3")

	data, err := os.ReadFile(unconfirmed)
	if err != nil {
		t.Fatalf("no unconfirmed record was written: %v", err)
	}
	var rec UnconfirmedUpdate
	if err := json.Unmarshal(data, &rec); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if rec.Expected != "v1.2.4" || rec.Running != "1.2.3" {
		t.Fatalf("record = %+v, want the installed and the running version", rec)
	}
	if rec.At != 99 {
		t.Fatalf("record keeps the wrong time: %d", rec.At)
	}

	got := GetUnconfirmedUpdate()
	if got == nil || got.Expected != "v1.2.4" {
		t.Fatalf("GetUnconfirmedUpdate = %+v, want the record back", got)
	}
}

// The recovery command has to name a file that exists. Promising a rescue
// copy that a reboot already wiped is worse than saying nothing.
func TestRecoverCommandOnlyNamesARescueCopyThatIsThere(t *testing.T) {
	dir := t.TempDir()
	rescue := filepath.Join(dir, "netgrip.prev")
	binary := filepath.Join(dir, "netgrip")

	if got := recoverCommand(PendingUpdate{Rescue: rescue, Binary: binary}); got != "" {
		t.Fatalf("a missing rescue copy produced a command: %q", got)
	}
	if err := os.WriteFile(rescue, []byte("binary"), 0755); err != nil {
		t.Fatalf("seed: %v", err)
	}
	want := "cp " + rescue + " " + binary + " && /etc/init.d/netgrip restart"
	if got := recoverCommand(PendingUpdate{Rescue: rescue, Binary: binary}); got != want {
		t.Fatalf("command = %q, want %q", got, want)
	}
	if got := recoverCommand(PendingUpdate{Binary: binary}); got != "" {
		t.Fatalf("no rescue path produced a command: %q", got)
	}
}

// The tag carries a leading v and the build string does not: comparing them
// raw would report every successful update as unconfirmed.
func TestVersionsMatchIgnoresTheTagPrefix(t *testing.T) {
	cases := []struct {
		running, target string
		want            bool
	}{
		{"1.2.4", "v1.2.4", true},
		{"v1.2.4", "1.2.4", true},
		{"1.2.4", "1.2.5", false},
		{"", "v1.2.4", false},
		{"1.2.4", "", false},
	}
	for _, c := range cases {
		if got := versionsMatch(c.running, c.target); got != c.want {
			t.Errorf("versionsMatch(%q, %q) = %v, want %v", c.running, c.target, got, c.want)
		}
	}
}

// A normal start, with no update waiting, must not write anything.
func TestConfirmSelfUpdateDoesNothingWithoutAMarker(t *testing.T) {
	pending, unconfirmed := withTempUpdateMarkers(t)

	ConfirmSelfUpdate("1.2.3")

	for _, p := range []string{pending, unconfirmed} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("a plain start wrote %s", p)
		}
	}
}

// A truncated marker must not survive as a permanent unreadable file.
func TestConfirmSelfUpdateRemovesAnUnreadableMarker(t *testing.T) {
	pending, unconfirmed := withTempUpdateMarkers(t)

	if err := os.WriteFile(pending, []byte(`{"to":`), 0644); err != nil {
		t.Fatalf("seed: %v", err)
	}
	ConfirmSelfUpdate("1.2.3")

	if _, err := os.Stat(pending); !os.IsNotExist(err) {
		t.Fatal("the unreadable marker was left in place")
	}
	if _, err := os.Stat(unconfirmed); !os.IsNotExist(err) {
		t.Fatal("an unreadable marker produced a warning with no versions in it")
	}
}

// A later clean update must clear an older warning, or the panel keeps
// showing a problem that is already fixed.
func TestConfirmSelfUpdateClearsAnEarlierWarning(t *testing.T) {
	_, unconfirmed := withTempUpdateMarkers(t)

	markUpdatePending(PendingUpdate{From: "1.2.3", To: "v1.2.4"})
	ConfirmSelfUpdate("1.2.3")
	if _, err := os.Stat(unconfirmed); err != nil {
		t.Fatalf("setup: no warning was recorded: %v", err)
	}

	markUpdatePending(PendingUpdate{From: "1.2.3", To: "v1.2.5"})
	ConfirmSelfUpdate("1.2.5")

	if _, err := os.Stat(unconfirmed); !os.IsNotExist(err) {
		t.Fatal("the old warning survived an update that did come back clean")
	}
}

// The status the panel reads has to carry the warning, which is the whole
// point: before this, it said the update had been applied.
func TestSelfUpdateStatusCarriesTheWarning(t *testing.T) {
	withTempUpdateMarkers(t)

	markUpdatePending(PendingUpdate{From: "1.2.3", To: "v1.2.4"})
	ConfirmSelfUpdate("1.2.3")

	st := GetSelfUpdateStatus()
	if st.Unconfirmed == nil {
		t.Fatal("GetSelfUpdateStatus reports no unconfirmed update")
	}
	if st.Unconfirmed.Expected != "v1.2.4" || st.Unconfirmed.Running != "1.2.3" {
		t.Fatalf("status warning = %+v", st.Unconfirmed)
	}

	ClearUnconfirmedUpdate()
	if GetSelfUpdateStatus().Unconfirmed != nil {
		t.Fatal("the warning survived ClearUnconfirmedUpdate")
	}
}
