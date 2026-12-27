package modules

import (
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
	"time"
)

// Fleet-wide topology map (#1230): hang every fleet member and its clients
// off one view, with cabling and wireless uplinks (split by band) as
// distinct link types, and wireless clients grouped by the kind of network
// they are on (main LAN, guest, IoT). Same fetch pattern as the usteer
// preflight (usteer_fleet.go): one HTTP call per configured FleetNode, in
// parallel, merged afterwards. It never guesses about a peer it has not
// asked: a node that fails to answer is reported unreachable, not silently
// dropped or filled in from a neighbor.

// TopologyFleetNode is one fleet member's own topology, tagged with who it
// is. Local is this router/AP; every other entry was fetched over HTTP the
// same way the usteer preflight fetches a peer's profile.
type TopologyFleetNode struct {
	ID               string        `json:"id"`
	Name             string        `json:"name"`
	Address          string        `json:"address,omitempty"`
	Local            bool          `json:"local"`
	Reachable        bool          `json:"reachable"`
	Error            string        `json:"error,omitempty"`
	Problem          string        `json:"problem,omitempty"`
	SuggestedAddress string        `json:"suggested_address,omitempty"`
	Node             *TopologyNode `json:"node,omitempty"`
}

// FleetTopologyReport is the whole map, one entry per fleet member.
type FleetTopologyReport struct {
	Nodes []TopologyFleetNode `json:"nodes"`
}

// FleetTopology merges this router's own topology with every configured
// peer's.
func FleetTopology() (FleetTopologyReport, error) {
	cfg, err := LoadFleetConfig()
	if err != nil {
		return FleetTopologyReport{}, err
	}

	local := TopologyFleetNode{
		ID:        "local",
		Name:      fleetDiscoveryHostname(),
		Local:     true,
		Reachable: true,
	}
	node := ProbeTopology()
	local.Node = &node

	nodes := make([]TopologyFleetNode, 0, len(cfg.Nodes)+1)
	nodes = append(nodes, local)

	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, n := range cfg.Nodes {
		wg.Add(1)
		go func(fn FleetNode) {
			defer wg.Done()
			res := fetchTopologyPeer(fn)
			mu.Lock()
			nodes = append(nodes, res)
			mu.Unlock()
		}(n)
	}
	wg.Wait()

	// Stable order: local first, then by name, same as the usteer preflight.
	sort.SliceStable(nodes, func(i, j int) bool {
		if nodes[i].Local != nodes[j].Local {
			return nodes[i].Local
		}
		return strings.ToLower(nodes[i].Name) < strings.ToLower(nodes[j].Name)
	})

	nameUnnamedClients(nodes)
	dropGhostWiredClients(nodes)

	return FleetTopologyReport{Nodes: nodes}, nil
}

// nameUnnamedClients fills in the names a peer could not resolve (#1425).
//
// A dumb AP has no dnsmasq and no lease file, so every client of that node
// arrives with an empty name and the map falls back to drawing its MAC.
// This report is assembled on the gateway, which is exactly the node that
// holds every lease and every user-assigned name, so the pass that already
// walks the merged result can answer what the peer could not. No SSH, no
// key on each AP, and the outcome does not depend on whether a given peer
// could reach the gateway when it was probed.
//
// Only empty names are filled: a peer that did resolve a name knows its own
// clients better than a lease file read here.
func nameUnnamedClients(nodes []TopologyFleetNode) {
	known := topologyIdentities()
	if len(known) == 0 {
		return
	}
	for i := range nodes {
		if nodes[i].Node == nil {
			continue
		}
		for pi := range nodes[i].Node.Ports {
			for di := range nodes[i].Node.Ports[pi].Devices {
				d := &nodes[i].Node.Ports[pi].Devices[di]
				id, ok := known[strings.ToLower(d.MAC)]
				if !ok {
					continue
				}
				if d.Name == "" {
					d.Name = id.name
				}
				if d.IP == "" {
					d.IP = id.ip
				}
				if d.Kind == "" {
					d.Kind = id.kind
				}
			}
		}
		for wi := range nodes[i].Node.Wifi {
			for ci := range nodes[i].Node.Wifi[wi].Clients {
				c := &nodes[i].Node.Wifi[wi].Clients[ci]
				id, ok := known[strings.ToLower(c.MAC)]
				if !ok {
					continue
				}
				if c.Name == "" {
					c.Name = id.name
				}
				if c.IP == "" {
					c.IP = id.ip
				}
				if c.Kind == "" {
					c.Kind = id.kind
				}
			}
		}
	}
}

// dropGhostWiredClients removes a wired-port entry that is really a
// wireless client of another fleet member seen through an uplink, not a
// device plugged into that port.
//
// A client associated to an AP's radio is also learned by the bridge FDB of
// anything upstream of that AP (the gateway's own uplink port included),
// because the bridge forwards by MAC, not by how the frame first arrived.
// Left alone, that one device would render twice: a real wifi chip under
// its AP, and a ghost wired chip under the gateway's uplink port. Every MAC
// already known as a wireless client somewhere in this report is dropped
// from every node's wired-port list (same ghost class NetPulse fixed in
// #2347/#2348, here solved exactly instead of by heuristic: the fleet
// already knows, per node, who is really a wifi client).
func dropGhostWiredClients(nodes []TopologyFleetNode) {
	wifiMACs := map[string]bool{}
	for _, n := range nodes {
		if n.Node == nil {
			continue
		}
		for _, w := range n.Node.Wifi {
			for _, c := range w.Clients {
				wifiMACs[c.MAC] = true
			}
		}
	}
	if len(wifiMACs) == 0 {
		return
	}
	for i := range nodes {
		if nodes[i].Node == nil {
			continue
		}
		for pi, port := range nodes[i].Node.Ports {
			kept := make([]TopologyPortDevice, 0, len(port.Devices))
			for _, d := range port.Devices {
				if wifiMACs[d.MAC] {
					continue
				}
				kept = append(kept, d)
			}
			nodes[i].Node.Ports[pi].Devices = kept
		}
	}
}

// fetchTopologyPeer reads /api/topology from a peer panel, same login and
// error handling as fetchUsteerPeer. A 404 means an older panel that
// predates the endpoint, which is a finding in itself: that node's slice of
// the map cannot be built until it is updated.
func fetchTopologyPeer(n FleetNode) TopologyFleetNode {
	status := TopologyFleetNode{ID: n.ID, Name: n.Name, Address: n.Address}
	client, base, err := fleetPeerClient(n, 6*time.Second)
	if err != nil {
		status.Problem, status.SuggestedAddress = fleetErrorDetails(err)
		status.Error = err.Error()
		return status
	}
	resp, err := client.Get(base + "/api/topology")
	if err != nil {
		status.Problem = fleetProblemUnreachable
		status.Error = fmt.Sprintf("topology: %v", err)
		return status
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case 200:
	case 404:
		status.Problem = fleetProblemOldPanel
		status.Error = "panel does not expose /api/topology (update this node first)"
		return status
	default:
		status.Problem = fleetProblemHTTP
		status.Error = fmt.Sprintf("topology answered HTTP %d", resp.StatusCode)
		return status
	}
	var node TopologyNode
	if err := json.NewDecoder(io.LimitReader(resp.Body, fleetReplyMaxBytes)).Decode(&node); err != nil {
		status.Problem = fleetProblemHTTP
		status.Error = "topology decode"
		return status
	}
	status.Reachable = true
	status.Node = &node
	return status
}
