package modules

import (
	"encoding/json"
	"fmt"
	"log"
	"net"
	"os"
	"sort"
	"strings"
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
	Since            int64  `json:"since"`
	Error            string `json:"error,omitempty"`
	SuggestedAddress string `json:"suggested_address,omitempty"`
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
		suggested := ""
		if !online && node.Password != "" {
			suggested = detectMovedFleetAddress(node.Address, node.cert(), 2*time.Second)
		}
		previous, known := fleetMonitorNodes[node.ID]
		node.Name = fleetNodeLabel(node)
		if !known || previous.Online != online {
			if known {
				if online {
					alerts = append(alerts, fmt.Sprintf("%s (%s) vuelve a responder", node.Name, node.Address))
				} else if suggested != "" {
					alerts = append(alerts, fmt.Sprintf("%s (%s) no responde; su panel está en %s. Actualiza su dirección en Flota.", node.Name, node.Address, suggested))
				} else {
					alerts = append(alerts, fmt.Sprintf("%s (%s) no responde", node.Name, node.Address))
				}
			}
		}
		entry := FleetMonitorNode{
			ID:               node.ID,
			Name:             node.Name,
			Address:          node.Address,
			Online:           online,
			Since:            now,
			SuggestedAddress: suggested,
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
	retryPendingFleetRevocations()
	for _, text := range alerts {
		fleetNotify("NetGrip", "<b>NetGrip</b>\n"+text, "NetGrip\n"+text, true)
	}
	return state
}

// fleetProbeTargets turns the stored address into the host:port list to dial.
// An explicit port always wins, and an explicit scheme picks its default port
// (https 443, http 8090). A bare address, which is how older panels stored
// nodes, tries 443 and then 8090: the same order every other fleet call uses
// (fleetMovedCandidates), so a node serving HTTPS is not reported offline
// while the rest of the fleet reaches it (#1499).
func fleetProbeTargets(address string) ([]string, error) {
	raw := strings.TrimSpace(address)
	scheme := ""
	switch {
	case strings.HasPrefix(raw, "https://"):
		scheme = "https"
		raw = strings.TrimPrefix(raw, "https://")
	case strings.HasPrefix(raw, "http://"):
		scheme = "http"
		raw = strings.TrimPrefix(raw, "http://")
	}
	host := strings.TrimSuffix(raw, "/")
	if host == "" {
		return nil, fmt.Errorf("empty address")
	}
	if _, _, err := net.SplitHostPort(host); err == nil {
		return []string{host}, nil
	}
	switch scheme {
	case "https":
		return []string{net.JoinHostPort(host, "443")}, nil
	case "http":
		return []string{net.JoinHostPort(host, "8090")}, nil
	}
	return []string{net.JoinHostPort(host, "443"), net.JoinHostPort(host, "8090")}, nil
}

// probeFleetDial is replaceable in tests, where binding 443 is not an option.
var probeFleetDial = func(target string) error {
	conn, err := net.DialTimeout("tcp", target, 3*time.Second)
	if err != nil {
		return err
	}
	return conn.Close()
}

// probeFleetNode dials the panel's port candidates in order and reports the
// node online as soon as one answers. The error is the last one seen.
func probeFleetNode(address string) (bool, error) {
	targets, err := fleetProbeTargets(address)
	if err != nil {
		return false, err
	}
	var lastErr error
	for _, target := range targets {
		if lastErr = probeFleetDial(target); lastErr == nil {
			return true, nil
		}
	}
	return false, lastErr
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
