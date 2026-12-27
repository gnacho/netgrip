package modules

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gnacho/netgrip/internal/executor"
)

const rollbackTestID = "20261227-120000"

// writeRollbackSnapshot creates a snapshot holding the given configs and
// returns what each one contains.
func writeRollbackSnapshot(t *testing.T, configs ...string) map[string]string {
	t.Helper()
	dir := filepath.Join(useTempSnapshotDir(t), rollbackTestID)
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	content := map[string]string{}
	for _, c := range configs {
		content[c] = "package " + c + "\n\nconfig marker 'from_" + c + "_snapshot'\n"
		if err := os.WriteFile(filepath.Join(dir, c+".uci"), []byte(content[c]), 0644); err != nil {
			t.Fatal(err)
		}
	}
	return content
}

// fakeUCIRestore puts a uci on PATH that keeps what `uci import` receives, one
// file per config, and fails the calls whose argv matches one of the failing
// shell patterns ("import firewall", "revert *"). It returns a reader for the
// imported content of a config, empty when nothing was imported.
func fakeUCIRestore(t *testing.T, failing ...string) func(config string) string {
	t.Helper()
	bin, imported := t.TempDir(), t.TempDir()
	script := "#!/bin/sh\n"
	if len(failing) > 0 {
		patterns := strings.ReplaceAll(strings.Join(failing, "|"), " ", `\ `)
		script += "case \"$*\" in " + patterns + ") echo 'uci: I/O error' >&2; exit 1;; esac\n"
	}
	script += "[ \"$1\" = import ] && cat > '" + imported + "'/\"$2\"\nexit 0\n"
	if err := os.WriteFile(filepath.Join(bin, "uci"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return func(config string) string {
		b, _ := os.ReadFile(filepath.Join(imported, config))
		return string(b)
	}
}

func reloaded(ops []executor.Op, service string) bool {
	for _, op := range ops {
		if op.Kind == "initd" && len(op.Args) == 2 && op.Args[0] == service {
			return true
		}
	}
	return false
}

// A config that fails to restore must reach the caller by name. The others
// are still restored and reloaded: stopping halfway would leave a worse mix.
func TestRollbackSnapshotReportsTheConfigThatFailed(t *testing.T) {
	for _, failing := range []string{"import firewall", "commit firewall"} {
		t.Run(failing, func(t *testing.T) {
			content := writeRollbackSnapshot(t, "network", "firewall")
			imported := fakeUCIRestore(t, failing)
			ops := stubExec(t)

			err := RollbackSnapshot(rollbackTestID)
			if err == nil {
				t.Fatal("firewall was not restored and RollbackSnapshot returned nil: the API answers {\"status\":\"applied\"}")
			}
			if !strings.Contains(err.Error(), "firewall") {
				t.Errorf("the error must name the config that failed, got %q", err)
			}
			if strings.Contains(err.Error(), "network") {
				t.Errorf("network was restored and must not be reported, got %q", err)
			}
			if strings.Contains(err.Error(), snapshotDir) || strings.Contains(err.Error(), "from_firewall_snapshot") {
				t.Errorf("the error must carry neither paths nor config content, got %q", err)
			}
			if got := imported("network"); got != content["network"] {
				t.Errorf("network must still be restored, uci import got %q", got)
			}
			if !reloaded(*ops, "network") {
				t.Errorf("the reloads must still run after a partial restore, got %v", *ops)
			}
		})
	}
}

func TestRollbackSnapshotRestoresEveryConfig(t *testing.T) {
	content := writeRollbackSnapshot(t, uciConfigs...)
	imported := fakeUCIRestore(t)
	ops := stubExec(t)

	if err := RollbackSnapshot(rollbackTestID); err != nil {
		t.Fatalf("a complete restore must not report an error, got %v", err)
	}
	for _, c := range uciConfigs {
		if got := imported(c); got != content[c] {
			t.Errorf("%s: uci import got %q, want the snapshot content", c, got)
		}
	}
	if !reloaded(*ops, "network") {
		t.Errorf("network must be reloaded after the restore, got %v", *ops)
	}
}

// A snapshot only holds the configs the router had when it was taken; the
// ones it lacks are skipped, not failed.
func TestRollbackSnapshotSkipsAbsentConfigs(t *testing.T) {
	writeRollbackSnapshot(t, "network")
	imported := fakeUCIRestore(t)
	stubExec(t)

	if err := RollbackSnapshot(rollbackTestID); err != nil {
		t.Fatalf("a config absent from the snapshot is not an error, got %v", err)
	}
	if got := imported("firewall"); got != "" {
		t.Errorf("firewall is not in the snapshot and must not be imported, got %q", got)
	}
}

// A file that is in the snapshot but cannot be read is a config left as it
// was, which is different from one the snapshot never had.
func TestRollbackSnapshotReportsAnUnreadableConfig(t *testing.T) {
	writeRollbackSnapshot(t, "network")
	// A directory in place of the file fails the read for root too.
	if err := os.Mkdir(filepath.Join(snapshotDir, rollbackTestID, "firewall.uci"), 0755); err != nil {
		t.Fatal(err)
	}
	fakeUCIRestore(t)
	stubExec(t)

	err := RollbackSnapshot(rollbackTestID)
	if err == nil {
		t.Fatal("firewall could not be read and RollbackSnapshot returned nil")
	}
	if !strings.Contains(err.Error(), "firewall") || strings.Contains(err.Error(), snapshotDir) {
		t.Errorf("the error must name firewall and carry no path, got %q", err)
	}
}

func TestRollbackSnapshotReportsAFailedReload(t *testing.T) {
	content := writeRollbackSnapshot(t, "network")
	imported := fakeUCIRestore(t)
	oldRun := execRun
	execRun = func(op executor.Op) error {
		return errors.New("initd [" + strings.Join(op.Args, " ") + "]: exit status 1 (/etc/init.d/" + op.Args[0] + ": line 12: syntax error)")
	}
	t.Cleanup(func() { execRun = oldRun })

	err := RollbackSnapshot(rollbackTestID)
	if err == nil {
		t.Fatal("the network reload failed and RollbackSnapshot returned nil")
	}
	if !strings.Contains(err.Error(), "network reload failed") {
		t.Errorf("the error must say which reload failed, got %q", err)
	}
	if strings.Contains(err.Error(), "not restored") {
		t.Errorf("network was restored: a failed reload must not read as a failed restore, got %q", err)
	}
	if strings.Contains(err.Error(), "/etc/init.d") {
		t.Errorf("the error must not carry the init script output, got %q", err)
	}
	if got := imported("network"); got != content["network"] {
		t.Errorf("network must be restored, uci import got %q", got)
	}
}

// executor.Restore also returns an error when it did put the config back but
// could not drop the staged changes first. That config is restored.
func TestRollbackSnapshotCountsARestoreWithStagedLeftAsRestored(t *testing.T) {
	content := writeRollbackSnapshot(t, "sqm")
	imported := fakeUCIRestore(t, "revert sqm")
	ops := stubExec(t)

	if err := RollbackSnapshot(rollbackTestID); err != nil {
		t.Fatalf("sqm was imported and committed, got %v", err)
	}
	if got := imported("sqm"); got != content["sqm"] {
		t.Errorf("sqm must be restored, uci import got %q", got)
	}
	if !reloaded(*ops, "network") {
		t.Errorf("a restored config must be followed by the reloads, got %v", *ops)
	}
}

// With nothing restored there is nothing to reload, and every config that
// failed is still named.
func TestRollbackSnapshotNothingRestored(t *testing.T) {
	writeRollbackSnapshot(t, "network", "firewall")
	fakeUCIRestore(t, "import *")
	ops := stubExec(t)

	err := RollbackSnapshot(rollbackTestID)
	if err == nil {
		t.Fatal("no config was restored and RollbackSnapshot returned nil")
	}
	for _, want := range []string{"no configs restored", "network", "firewall"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the error must mention %q, got %q", want, err)
		}
	}
	if len(*ops) != 0 {
		t.Errorf("nothing was restored, so nothing may be reloaded, got %v", *ops)
	}
}
