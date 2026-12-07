package modules

import (
	"context"
	"os/exec"
	"time"
)

// Deadlines for the OpenVPN probes and for easyrsa / the service restart
// (#1046). easyrsa generates keys and takes seconds on a router, so it gets
// its own budget; the probes (pgrep, ubus, ip) must answer quickly or not at
// all. Vars so tests can shorten them.
var (
	ovpnProbeTimeout  = 8 * time.Second
	ovpnActionTimeout = 90 * time.Second
)

// ovpnOutput is for probes whose stdout is parsed: stderr stays out.
func ovpnOutput(name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), ovpnProbeTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = 5 * time.Second
	return cmd.Output()
}

// ovpnCombined is for actions that need their error text (easyrsa prints why
// it refused) and for commands that run in a fixed directory with extra
// environment (EASYRSA_PKI).
func ovpnCombined(timeout time.Duration, dir string, env []string, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = 5 * time.Second
	if dir != "" {
		cmd.Dir = dir
	}
	if len(env) > 0 {
		cmd.Env = env
	}
	return cmd.CombinedOutput()
}
