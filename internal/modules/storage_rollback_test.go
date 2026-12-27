package modules

import (
	"errors"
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
			if err == nil || !strings.Contains(err.Error(), "previous ones restored") {
				t.Fatalf("err = %v, want the service reported down", err)
			}
			assertStorageRestored(t, before, committed(), staged())
			if *restarts != 2 {
				t.Errorf("%d restarts, want one per config written", *restarts)
			}
		})
	}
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
