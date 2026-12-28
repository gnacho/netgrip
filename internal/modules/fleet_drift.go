package modules

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Fleet config drift (#1408): the gateway compares each member's network,
// dhcp and firewall UCI against that member's last snapshot, so a change made
// outside NetGrip (LuCI, CLI) on any node is visible from one place. It is the
// fleet counterpart of the local /api/drift probe.

// Configs the fleet reports. They are the ones where a silent change hurts
// the most and where nothing outside the node warns about it.
var fleetDriftConfigs = []string{"network", "dhcp", "firewall"}

type FleetDriftNode struct {
	ID          string        `json:"id"`
	Name        string        `json:"name"`
	Local       bool          `json:"local"`
	Reachable   bool          `json:"reachable"`
	Error       string        `json:"error,omitempty"`
	HasBaseline bool          `json:"has_baseline"`
	SnapshotID  string        `json:"snapshot_id,omitempty"`
	SnapshotTS  int64         `json:"snapshot_ts,omitempty"`
	Changes     int           `json:"changes"`
	Configs     []DriftConfig `json:"configs"`
}

type FleetDriftReport struct {
	Nodes       []FleetDriftNode `json:"nodes"`
	Drifted     int              `json:"drifted"`
	Unreachable int              `json:"unreachable"`
	NoBaseline  int              `json:"no_baseline"`
}

// Seams for tests: the local probe reads uci, the remote one hits a peer.
var (
	fleetDriftLocalFn  = localFleetDriftNode
	fleetDriftRemoteFn = fetchFleetDriftMember
)

func (n *FleetDriftNode) applyProbe(probe *DriftProbe) {
	n.HasBaseline = probe.HasBaseline
	n.SnapshotID = probe.SnapshotID
	n.SnapshotTS = probe.SnapshotTS
	n.Changes = driftChangeCount(probe.Configs)
	// Here for the members too: one on an earlier version sends the secret
	// values in clear.
	n.Configs = redactDriftConfigs(probe.Configs)
}

func localFleetDriftNode(id, name string) FleetDriftNode {
	n := FleetDriftNode{ID: id, Name: name, Local: true, Reachable: true, Configs: []DriftConfig{}}
	n.applyProbe(probeDriftConfigs(fleetDriftConfigs))
	return n
}

func filterDriftConfigs(configs []DriftConfig) []DriftConfig {
	allowed := map[string]bool{}
	for _, c := range fleetDriftConfigs {
		allowed[c] = true
	}
	out := make([]DriftConfig, 0, len(configs))
	for _, c := range configs {
		if allowed[c.Config] {
			out = append(out, c)
		}
	}
	return out
}

func fetchFleetDriftMember(node FleetNode) FleetDriftNode {
	n := FleetDriftNode{ID: node.ID, Name: node.Name, Configs: []DriftConfig{}}
	client, base, err := fleetPeerClient(node, 6*time.Second)
	if err != nil {
		n.Error = err.Error()
		return n
	}
	resp, err := client.Get(base + "/api/drift")
	if err != nil {
		n.Error = fmt.Sprintf("drift: %v", err)
		return n
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		n.Error = fmt.Sprintf("drift answered HTTP %d", resp.StatusCode)
		return n
	}
	var probe DriftProbe
	if err := json.NewDecoder(io.LimitReader(resp.Body, fleetReplyMaxBytes)).Decode(&probe); err != nil {
		n.Error = "drift decode"
		return n
	}
	// The peer answers for every config it watches; the fleet only reports
	// the three this view is about, so Changes must follow the filter.
	probe.Configs = filterDriftConfigs(probe.Configs)
	n.Reachable = true
	n.applyProbe(&probe)
	return n
}

// FleetDriftReport reads the local drift and every member's in parallel. A
// node that does not answer is unknown, not clean: it is counted apart and
// never hides drift behind an unreachable peer.
func ProbeFleetDrift() FleetDriftReport {
	cfg, err := LoadFleetConfig()
	if err != nil {
		cfg = FleetConfig{}
	}
	localID, ownName := fleetOwnIDFn()
	nodes := make([]FleetDriftNode, 1+len(cfg.Nodes))
	nodes[0] = fleetDriftLocalFn(localID, ownName)
	var wg sync.WaitGroup
	for i, n := range cfg.Nodes {
		wg.Add(1)
		go func(idx int, node FleetNode) {
			defer wg.Done()
			nodes[idx] = fleetDriftRemoteFn(node)
		}(i+1, n)
	}
	wg.Wait()

	report := FleetDriftReport{Nodes: nodes}
	for _, n := range nodes {
		switch {
		case !n.Reachable:
			report.Unreachable++
		case !n.HasBaseline:
			report.NoBaseline++
		case n.Changes > 0:
			report.Drifted++
		}
	}
	return report
}

// AcceptFleetDriftBaseline tells a member node to take a new snapshot, which
// becomes the baseline the next drift check compares against. It needs the
// node's write credential stored on the gateway: the read-only fleet token
// cannot snapshot.
func AcceptFleetDriftBaseline(id string) (FleetDriftNode, error) {
	cfg, err := LoadFleetConfig()
	if err != nil {
		return FleetDriftNode{}, err
	}
	var node *FleetNode
	for i := range cfg.Nodes {
		if cfg.Nodes[i].ID == id {
			node = &cfg.Nodes[i]
			break
		}
	}
	if node == nil {
		return FleetDriftNode{}, errors.New("unknown fleet node")
	}
	if strings.TrimSpace(node.Password) == "" {
		return FleetDriftNode{}, errors.New("this node has no write credential on the gateway; take the baseline from its own Overview")
	}
	session, err := openFleetSession(*node, 10*time.Second)
	if err != nil {
		return FleetDriftNode{}, err
	}
	raw, status, err := fleetPost(session.client, session.base+"/api/config/snapshot", map[string]any{})
	if err != nil {
		return FleetDriftNode{}, err
	}
	if status < 200 || status >= 300 {
		return FleetDriftNode{}, fmt.Errorf("snapshot: %s", nodeMessage(raw, status))
	}
	return fleetDriftRemoteFn(*node), nil
}
