package modules

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gnacho/netgrip/internal/executor"
)

var storageRollbackConfigs = map[string]string{
	"minidlna": "minidlna.config=minidlna\nminidlna.config.enabled='1'\nminidlna.config.media_dir='/mnt/old'\n",
	"samba4": "samba4.byhand=sambashare\nsamba4.byhand.path='/mnt/hand'\n" +
		"samba4.netgrip_old=sambashare\nsamba4.netgrip_old.name='old'\nsamba4.netgrip_old.path='/mnt/old'\n",
}

// The restart runs after the commit, so a restart that fails finds the new
// folders already saved. The rollback has to put the old config back and leave
// nothing staged for the next commit to pick up.
func TestStoragePathsRollbackAfterFailedRestart(t *testing.T) {
	for name, before := range storageRollbackConfigs {
		t.Run(name, func(t *testing.T) {
			committed, staged := fakeStorageUCI(t, name, before)
			restarts := stubStorageRestart(t, errors.New("restart failed"))

			err := applyStoragePaths(name, []string{"/mnt/new"})
			if err == nil || !strings.Contains(err.Error(), "restart failed") {
				t.Fatalf("err = %v, want the restart failure", err)
			}
			if strings.Contains(err.Error(), "rollback incomplete") {
				t.Errorf("the config was restored, but err = %v", err)
			}
			assertStorageRestored(t, before, committed(), staged())
			if *restarts != 2 {
				t.Errorf("%d restarts, want the failed one and the one after the restore", *restarts)
			}
		})
	}
}

// Same end state when the restart works but the service is not there after it.
func TestStoragePathsRollbackWhenServiceStaysDown(t *testing.T) {
	for name, before := range storageRollbackConfigs {
		t.Run(name, func(t *testing.T) {
			committed, staged := fakeStorageUCI(t, name, before)
			restarts := stubStorageRestart(t, nil)

			err := applyStoragePaths(name, []string{"/mnt/new"})
			if err == nil || !strings.Contains(err.Error(), "previous settings restored") {
				t.Fatalf("err = %v, want the service reported down", err)
			}
			assertStorageRestored(t, before, committed(), staged())
			if *restarts != 2 {
				t.Errorf("%d restarts, want one per config written", *restarts)
			}
		})
	}
}

// When the snapshot cannot be put back the new folders are still there, and the
// error has to say so instead of promising the previous ones.
func TestStoragePathsReportsFailedRestore(t *testing.T) {
	for name, before := range storageRollbackConfigs {
		for cause, restartErr := range map[string]error{
			"restart fails":      errors.New("restart failed"),
			"service stays down": nil,
		} {
			t.Run(name+"/"+cause, func(t *testing.T) {
				committed, _ := fakeStorageUCI(t, name, before)
				stubStorageRestart(t, restartErr)
				failUCIImport(t)

				err := applyStoragePaths(name, []string{"/mnt/new"})
				if err == nil || !strings.Contains(err.Error(), "rollback incomplete") {
					t.Fatalf("err = %v, want the failed restore in it", err)
				}
				if strings.Contains(err.Error(), "previous settings restored") {
					t.Errorf("nothing was restored, but err = %v", err)
				}
				if !strings.Contains(committed(), "/mnt/new") {
					t.Errorf("the restore was meant to fail:\n%s", committed())
				}
			})
		}
	}
}

func failUCIImport(t *testing.T) { t.Helper(); failUCI(t, "import") }

// failUCI makes one uci command fail and leaves the rest to the uci on PATH.
func failUCI(t *testing.T, command string) {
	t.Helper()
	uci, err := exec.LookPath("uci")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	script := "#!/bin/sh\n[ \"$1\" = " + command + " ] && { echo 'uci: I/O error' >&2; exit 1; }\nexec '" + uci + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(dir, "uci"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func assertStorageRestored(t *testing.T, before, committed, staged string) {
	t.Helper()
	if committed != before {
		t.Errorf("committed config:\n%s\nwant:\n%s", committed, before)
	}
	if staged != "" {
		t.Errorf("left staged:\n%s", staged)
	}
}

// stubStorageRestart keeps the real executor for uci and takes the init script
// out of it: the first restart answers firstErr, the next ones work. Rollback
// ops run the way executor.Apply runs them, last to first.
func stubStorageRestart(t *testing.T, firstErr error) *int {
	t.Helper()
	restarts := 0
	run := func(op executor.Op) error {
		if op.Kind != "initd" {
			return executor.Run(op)
		}
		restarts++
		if restarts == 1 {
			return firstErr
		}
		return nil
	}
	oldOps, oldRun, oldSettle := execOps, execRun, storageSettle
	execRun, storageSettle = run, 0
	execOps = func(ops, rollback []executor.Op) error {
		for _, op := range ops {
			if err := run(op); err != nil {
				_ = executor.RevertStaged(strings.SplitN(ops[0].Args[0], ".", 2)[0])
				for _, rb := range slices.Backward(rollback) {
					_ = run(rb)
				}
				return err
			}
		}
		return nil
	}
	t.Cleanup(func() { execOps, execRun, storageSettle = oldOps, oldRun, oldSettle })
	return &restarts
}

// The old folders are back in the config, but nobody is serving them: that is
// not "restored".
func TestStoragePathsReportsAServiceThatStaysDownAfterTheRestore(t *testing.T) {
	for name, before := range storageRollbackConfigs {
		t.Run(name+"/restart fails", func(t *testing.T) {
			committed, staged := fakeStorageUCI(t, name, before)
			stubStorageRestart(t, nil)
			run, restarts := execRun, 0
			execRun = func(op executor.Op) error {
				if op.Kind == "initd" {
					if restarts++; restarts == 1 {
						return errors.New("second restart failed")
					}
				}
				return run(op)
			}
			assertServiceDown(t, applyStoragePaths(name, []string{"/mnt/new"}), "second restart failed")
			assertStorageRestored(t, before, committed(), staged())
		})
		t.Run(name+"/restart answers but nothing runs", func(t *testing.T) {
			committed, staged := fakeStorageUCI(t, name, before)
			stubStorageRestart(t, nil)
			// Running before the save and never again.
			mark := filepath.Join(t.TempDir(), "seen")
			script := "#!/bin/sh\n[ -e '" + mark + "' ] && exit 1\n: > '" + mark + "'\necho 123\n"
			uci, _ := exec.LookPath("uci")
			if err := os.WriteFile(filepath.Join(filepath.Dir(uci), "pidof"), []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}
			assertServiceDown(t, applyStoragePaths(name, []string{"/mnt/new"}), "did not start again")
			assertStorageRestored(t, before, committed(), staged())
		})
	}
}

func assertServiceDown(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), "rollback incomplete") || !strings.Contains(err.Error(), want) {
		t.Errorf("err = %v, want it to say %q", err, want)
	}
}

// A read that fails is not a config without shares.
func TestStoragePathsKeepsSharesItCannotRead(t *testing.T) {
	before := storageRollbackConfigs["samba4"]
	committed, staged := fakeStorageUCI(t, "samba4", before)
	restarts := stubStorageRestart(t, nil)
	failUCI(t, "show")
	err := applyStoragePaths("samba4", []string{"/mnt/old", "/mnt/new"})
	if err == nil || !strings.Contains(err.Error(), "nothing was changed") {
		t.Fatalf("err = %v, want a refusal", err)
	}
	assertStorageRestored(t, before, committed(), staged())
	if *restarts != 0 {
		t.Errorf("%d restarts, want none", *restarts)
	}
}
