package modules

import (
	"fmt"
	"strings"

	"github.com/gnacho/netgrip/internal/executor"
)

// The remote batch path (/api/executor/apply) authenticates with a shared
// token instead of a session, and until now anything executor.Validate
// accepted went through: `uci set dropbear.*`, `service netgrip stop`,
// `service network stop`. A token meant for orchestrating Wi-Fi and SQM could
// take the router off the network and close the door behind it, with no
// session, no audit entry and nothing in the change journal (#1329).
//
// What this does NOT do is keep a list of what NetPulse is allowed to touch.
// Measured against the orchestrator as it stands, that list would be eight
// configs (wireless, network, firewall, dhcp, sqm, ddns, usteer, dawn) and
// eight packages, and every new scenario on that side would fail here with an
// obscure error until somebody updated this file. The configs worth refusing
// are the few that decide whether anybody can still reach the device: those
// are stable, and refusing them costs the orchestrator nothing, because it
// never writes them.

// remoteProtectedConfigs are the configs the remote path may not write. They
// are not "sensitive" in the abstract: each one decides whether a way in
// still exists after the batch.
var remoteProtectedConfigs = map[string]string{
	"dropbear": "it is the ssh server, the way back in when the panel is gone",
	"rpcd":     "it is what the panel authenticates against",
	"uhttpd":   "it serves the panel on this device",
	"netgrip":  "it is the panel's own configuration, including its port and TLS",
}

// remoteProtectedServices may not be stopped or disabled remotely. Starting,
// restarting and reloading them stays allowed: the orchestrator reloads
// network and firewall on almost every plan, and that is the point of it.
var remoteProtectedServices = map[string]string{
	"dropbear": "stopping ssh remotely leaves no way back in",
	"rpcd":     "the panel cannot authenticate anyone without it",
	"netgrip":  "the panel cannot be asked to undo this afterwards",
	"network":  "a router with the network down answers nothing",
	"firewall": "disabling the firewall exposes the LAN, and nothing remote needs to",
	"uhttpd":   "it serves the panel on this device",
}

// configOfUCIArg takes the config name out of a uci target: "wireless" from
// "wireless.radio0.channel", and from a bare "wireless" as uci_commit uses.
func configOfUCIArg(arg string) string {
	config, _, _ := strings.Cut(arg, ".")
	return config
}

// checkRemoteOpPolicy judges one already-translated op from the remote path.
// It runs over the internal op rather than the request, so a new remote kind
// that maps onto uci or initd is covered the day it is added.
func checkRemoteOpPolicy(op executor.Op) error {
	switch op.Kind {
	case "uci_set", "uci_add_list", "uci_del_list", "uci_delete", "uci_commit":
		if len(op.Args) == 0 {
			return nil // executor.Validate has the shape complaints
		}
		config := configOfUCIArg(op.Args[0])
		if why, blocked := remoteProtectedConfigs[config]; blocked {
			return fmt.Errorf("the remote path cannot write the %s config: %s", config, why)
		}
	case "initd":
		if len(op.Args) < 2 {
			return nil
		}
		service, action := op.Args[0], op.Args[1]
		if action != "stop" && action != "disable" {
			return nil
		}
		if why, blocked := remoteProtectedServices[service]; blocked {
			return fmt.Errorf("the remote path cannot %s %s: %s", action, service, why)
		}
	}
	return nil
}

// riskyRemoteConfigs are the configs whose restore needs a service reload for
// the undo to take effect. Same set revertSnapshots knows about, named here
// because the journal entry records the reloads with the snapshot.
var riskyRemoteConfigs = map[string]bool{
	"network": true, "wireless": true, "firewall": true, "dhcp": true,
}

// snapshotRemoteBatch exports the configs a batch is about to write, so the
// operator has something to undo it with. Best effort: a config that cannot
// be read is left out rather than failing a batch over it.
func snapshotRemoteBatch(configs []string) map[string]string {
	out := map[string]string{}
	for _, c := range configs {
		if v, err := executor.Snapshot(c); err == nil {
			out[c] = v
		}
	}
	return out
}

// reloadsForRemoteBatch is the subset of configs that feed a running service.
func reloadsForRemoteBatch(configs []string) []string {
	var out []string
	for _, c := range configs {
		if riskyRemoteConfigs[c] {
			out = append(out, c)
		}
	}
	return out
}
