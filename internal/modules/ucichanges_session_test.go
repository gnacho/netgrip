package modules

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// fakeUCIChanges makes `uci changes` answer with the given delta lines and
// every other read answer empty, which is enough for the value lookups the
// probe does afterwards.
func fakeUCIChanges(t *testing.T, out string) {
	t.Helper()
	SetUciExecForTest(t, func(args ...string) ([]byte, error) {
		if len(args) > 0 && args[0] == "changes" {
			return []byte(out), nil
		}
		return nil, fmt.Errorf("uci: Entry not found")
	})
}

// fakeUCIFailing makes every uci read fail, the way a broken config does.
func fakeUCIFailing(t *testing.T) {
	t.Helper()
	SetUciExecForTest(t, func(args ...string) ([]byte, error) {
		return nil, fmt.Errorf("uci: Parse error (insufficient arguments) at line 2, byte 9")
	})
}

// stagedByASession writes what a web session leaves behind: one directory per
// session id, one file per config, in the same text `uci changes` prints.
// Measured on OpenWrt 25.12.5, where staging network.lan.mtu through an rpcd
// session produced /var/run/rpcd/uci-<sid>/network containing
// network.lan.mtu='1400'.
func stagedByASession(t *testing.T, sid string, files map[string]string) {
	t.Helper()
	if rpcdSavedirs == "/var/run/rpcd" {
		dir := t.TempDir()
		old := rpcdSavedirs
		rpcdSavedirs = dir
		t.Cleanup(func() { rpcdSavedirs = old })
	}
	dir := filepath.Join(rpcdSavedirs, "uci-"+sid)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// TestAWebSessionsStagedChangesAreSeen is #1331. `uci changes` reads the CLI
// savedir and nothing else, so a change staged by LuCI was invisible to the
// banner - which named LuCI as a possible author of changes it could not have
// seen.
func TestAWebSessionsStagedChangesAreSeen(t *testing.T) {
	stagedByASession(t, "9aea9fd4743c141d02c5594c1f9e4096", map[string]string{
		"network": "network.lan.mtu='1400'\n",
	})

	changes := sessionStagedChanges()
	if len(changes) != 1 {
		t.Fatalf("session changes = %d, want 1: %+v", len(changes), changes)
	}
	c := changes[0]
	if c.Config != "network" || c.Section != "lan" || c.Option != "mtu" || c.Staged != "1400" {
		t.Fatalf("parsed as %+v", c)
	}
	if c.Source != "session" {
		t.Fatalf("source = %q, want session: a shell's delta and a session's behave differently", c.Source)
	}
}

// More than one session, more than one config, and the forms uci itself
// emits.
func TestEverySessionAndConfigIsRead(t *testing.T) {
	stagedByASession(t, "aaaa", map[string]string{
		"network":  "network.lan.mtu='1400'\n-network.lan.dns\n",
		"firewall": "firewall.@zone[0].input='DROP'\n",
	})
	stagedByASession(t, "bbbb", map[string]string{
		"dhcp": "dhcp.lan.start='50'\n",
	})

	changes := sessionStagedChanges()
	if len(changes) != 4 {
		t.Fatalf("changes = %d, want 4: %+v", len(changes), changes)
	}
	seen := map[string]string{}
	for _, c := range changes {
		seen[c.Config+"."+c.Section+"."+c.Option] = c.Action
		if c.Source != "session" {
			t.Fatalf("%+v is not marked as a session change", c)
		}
	}
	if seen["network.lan.dns"] != "delete" {
		t.Fatalf("a staged delete was not read as one: %v", seen)
	}
	if seen["firewall.@zone[0].input"] != "set" {
		t.Fatalf("an anonymous section was not read: %v", seen)
	}
	if seen["dhcp.lan.start"] != "set" {
		t.Fatalf("the second session was not read: %v", seen)
	}
}

// A device with no web interface has no such directories, which is not an
// error: the probe finds nothing and the banner is unchanged.
func TestNoSessionDirectoriesIsNotAnError(t *testing.T) {
	old := rpcdSavedirs
	rpcdSavedirs = filepath.Join(t.TempDir(), "not-there")
	t.Cleanup(func() { rpcdSavedirs = old })

	if changes := sessionStagedChanges(); len(changes) != 0 {
		t.Fatalf("changes = %+v, want none", changes)
	}

	// And an empty /var/run/rpcd, which is what a router with rpcd but no
	// open web session looks like.
	rpcdSavedirs = t.TempDir()
	if changes := sessionStagedChanges(); len(changes) != 0 {
		t.Fatalf("changes = %+v, want none", changes)
	}
}

// Anything in there that is not a session directory is left alone: rpcd keeps
// other state under the same root.
func TestOnlySessionDirectoriesAreRead(t *testing.T) {
	dir := t.TempDir()
	old := rpcdSavedirs
	rpcdSavedirs = dir
	t.Cleanup(func() { rpcdSavedirs = old })

	if err := os.MkdirAll(filepath.Join(dir, "something-else"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "something-else", "network"),
		[]byte("network.lan.mtu='9000'\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a-file"), []byte("network.lan.mtu='9000'\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if changes := sessionStagedChanges(); len(changes) != 0 {
		t.Fatalf("read something that is not a session: %+v", changes)
	}
}

// The probe puts both sources in one list and says which is which, because
// what happens next differs: a shell's delta travels along NetGrip's next
// commit of that config, a session's does not.
func TestTheProbeReportsBothSourcesApart(t *testing.T) {
	stagedByASession(t, "cccc", map[string]string{"network": "network.lan.mtu='1400'\n"})
	fakeUCIChanges(t, "network.lan.metric='5'\n")

	probe := ProbeUCIChanges()
	bySource := map[string]int{}
	for _, c := range probe.Changes {
		bySource[c.Source]++
	}
	if bySource["cli"] != 1 || bySource["session"] != 1 {
		t.Fatalf("sources = %v, want one of each: %+v", bySource, probe.Changes)
	}
	if len(probe.Configs) != 1 || probe.Configs[0] != "network" {
		t.Fatalf("configs = %v", probe.Configs)
	}
}

// A failed `uci changes` says nothing about the sessions, so those are still
// reported instead of being hidden behind the error.
func TestASessionsChangesSurviveAFailedUciChanges(t *testing.T) {
	stagedByASession(t, "dddd", map[string]string{"network": "network.lan.mtu='1400'\n"})
	fakeUCIFailing(t)

	probe := ProbeUCIChanges()
	if probe.ReadError == "" {
		t.Fatal("a failed uci changes was not reported")
	}
	if len(probe.Changes) != 1 || probe.Changes[0].Source != "session" {
		t.Fatalf("changes = %+v, want the session's one", probe.Changes)
	}
}
