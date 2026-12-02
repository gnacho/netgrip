package modules

import (
	"encoding/json"
	"fmt"
	"log"
	"net"
	"os"
	"sort"
	"sync"
	"time"
)

// Fleet reachability monitor (#962). A fleet is only useful if a node that
// disappears is noticed; check and check-all are snapshots.
//
// The probe is a TCP dial, not a login: cheap, no credentials consumed, and
// it answers the only question the alert asks ("is that panel answering at
// all"). Alerts are edge-triggered and the first observation of a node only
// sets the baseline, so a panel restart does not fire one alert per node.

const fleetMonitorInterval = 5 * time.Minute

var (
	fleetMonitorStatePath = "/etc/netgrip/fleet-monitor.json"

	fleetMonitorMu      sync.Mutex
	fleetMonitorNodes   = map[string]FleetMonitorNode{}
	fleetMonitorChecked int64
	fleetMonitorOnce    sync.Once

	// fleetNotify is notifyAll, replaceable in tests.
	fleetNotify = notifyAll
)

type FleetMonitorNode struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Address string `json:"address"`
	Online  bool   `json:"online"`
	// Since is when the current state was first seen.
	Since int64  `json:"since"`
	Error string `json:"error,omitempty"`
}

type FleetMonitorState struct {
	CheckedAt int64              `json:"checked_at"`
	Nodes     []FleetMonitorNode `json:"nodes"`
}

// StartFleetMonitor runs the loop in the background. The first pass waits a
// minute so a router that just booted is not probed while the panel is still
// settling, and then every interval.
func StartFleetMonitor() {
	fleetMonitorOnce.Do(func() {
		loadFleetMonitorState()
		go func() {
			time.Sleep(time.Minute)
			for {
				CheckFleetReachability()
				time.Sleep(fleetMonitorInterval)
			}
		}()
	})
}

// FleetMonitorSnapshot returns the last known state without probing.
func FleetMonitorSnapshot() FleetMonitorState {
	fleetMonitorMu.Lock()
	defer fleetMonitorMu.Unlock()
	return snapshotLocked()
}

func snapshotLocked() FleetMonitorState {
	nodes := make([]FleetMonitorNode, 0, len(fleetMonitorNodes))
	for _, node := range fleetMonitorNodes {
		nodes = append(nodes, node)
	}
	sort.Slice(nodes, func(i, j int) bool { return nodes[i].Name < nodes[j].Name })
	return FleetMonitorState{CheckedAt: fleetMonitorChecked, Nodes: nodes}
}

// CheckFleetReachability probes every node, updates the state and alerts on
// the transitions. It returns the state it just measured.
func CheckFleetReachability() FleetMonitorState {
	cfg, err := LoadFleetConfig()
	if err != nil {
		log.Printf("[fleet-monitor] load: %v", err)
		return FleetMonitorSnapshot()
	}

	now := time.Now().Unix()
	fleetMonitorMu.Lock()
	var alerts []string
	seen := make(map[string]bool, len(cfg.Nodes))
	for _, node := range cfg.Nodes {
		seen[node.ID] = true
		online, probeErr := probeFleetNode(node.Address)
		previous, known := fleetMonitorNodes[node.ID]
		if !known || previous.Online != online {
			if known {
				if online {
					alerts = append(alerts, fmt.Sprintf("%s (%s) vuelve a responder", node.Name, node.Address))
				} else {
					alerts = append(alerts, fmt.Sprintf("%s (%s) no responde", node.Name, node.Address))
				}
			}
		}
		entry := FleetMonitorNode{
			ID:      node.ID,
			Name:    node.Name,
			Address: node.Address,
			Online:  online,
			Since:   now,
		}
		if known && previous.Online == online {
			entry.Since = previous.Since
		}
		if probeErr != nil {
			entry.Error = probeErr.Error()
		}
		fleetMonitorNodes[node.ID] = entry
	}
	// A node removed from the fleet stops being monitored.
	for id := range fleetMonitorNodes {
		if !seen[id] {
			delete(fleetMonitorNodes, id)
		}
	}
	fleetMonitorChecked = now
	state := snapshotLocked()
	fleetMonitorMu.Unlock()

	saveFleetMonitorState(state)
	for _, text := range alerts {
		fleetNotify("NetGrip", "<b>NetGrip</b>\n"+text, "NetGrip\n"+text, true)
	}
	return state
}

// probeFleetNode dials the panel's port. host:port when the address carries a
// port, otherwise the panel's default 8090.
func probeFleetNode(address string) (bool, error) {
	host := fleetHost(address)
	if host == "" {
		return false, fmt.Errorf("empty address")
	}
	if _, _, err := net.SplitHostPort(host); err != nil {
		host = net.JoinHostPort(host, "8090")
	}
	conn, err := net.DialTimeout("tcp", host, 3*time.Second)
	if err != nil {
		return false, err
	}
	_ = conn.Close()
	return true, nil
}

func loadFleetMonitorState() {
	data, err := os.ReadFile(fleetMonitorStatePath)
	if err != nil {
		return
	}
	var state FleetMonitorState
	if json.Unmarshal(data, &state) != nil {
		return
	}
	fleetMonitorMu.Lock()
	defer fleetMonitorMu.Unlock()
	fleetMonitorChecked = state.CheckedAt
	for _, node := range state.Nodes {
		fleetMonitorNodes[node.ID] = node
	}
}

func saveFleetMonitorState(state FleetMonitorState) {
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return
	}
	if err := os.WriteFile(fleetMonitorStatePath, append(data, '\n'), 0600); err != nil {
		log.Printf("[fleet-monitor] save: %v", err)
	}
}
