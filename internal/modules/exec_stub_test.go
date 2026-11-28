package modules

import (
	"testing"

	"github.com/gnacho/netgrip/internal/executor"
)

// stubExec replaces the op runner and init.d runner for the test, recording
// every op so the assertions read the plan the module produced.
func stubExec(t *testing.T) *[]executor.Op {
	t.Helper()
	var ops []executor.Op
	oldOps, oldRun := execOps, execRun
	execOps = func(list []executor.Op, _ []executor.Op) error {
		ops = append(ops, list...)
		return nil
	}
	execRun = func(op executor.Op) error {
		ops = append(ops, op)
		return nil
	}
	t.Cleanup(func() { execOps, execRun = oldOps, oldRun })
	return &ops
}
