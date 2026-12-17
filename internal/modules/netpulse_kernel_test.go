package modules

import (
	"context"
	"testing"
	"time"

	"github.com/gnacho/netpulse/agent/probe"
)

type kernelTestRunner func(ctx context.Context, cmd string, timeout time.Duration) (string, error)

func (f kernelTestRunner) Run(ctx context.Context, cmd string, timeout time.Duration) (string, error) {
	return f(ctx, cmd, timeout)
}

// #1305: the embedded agent must report the running kernel, which is what
// NetPulse uses to flag kernel CVE advisories on NetGrip-managed routers.
func TestEmbeddedAgentReportsKernel(t *testing.T) {
	run := kernelTestRunner(func(_ context.Context, cmd string, _ time.Duration) (string, error) {
		switch cmd {
		case probe.CmdKernel:
			return "6.12.112\n", nil
		case probe.CmdProcUptime:
			return "1234.56 8765.43\n", nil
		}
		return "", nil
	})
	pl := probe.NewProber(run, probe.Options{}).Build(context.Background(), "rt", "0.91.0")
	if pl.Data.System == nil || pl.Data.System.SysInfo == nil {
		t.Fatalf("system.sysinfo missing: %+v", pl.Data)
	}
	if pl.Data.System.SysInfo.Kernel != "6.12.112" {
		t.Fatalf("kernel = %q, want 6.12.112", pl.Data.System.SysInfo.Kernel)
	}
}
