package modules

// TrunkSuggestion proposes which port carries the rest of the network, so a
// new VLAN network can pre-select it as the tagged link instead of asking the
// user to guess. It is only a suggestion: the editor lets it be changed.
type TrunkSuggestion struct {
	Port      string `json:"port"`
	Neighbors int    `json:"neighbors"`
	Reason    string `json:"reason,omitempty"`
}

// SuggestTrunkPort counts the learned neighbours per bridge port and picks
// the one that concentrates them, which on a router or AP is the uplink.
func SuggestTrunkPort() TrunkSuggestion {
	probe := ProbeL2Clients()
	if probe == nil || !probe.Applicable {
		return TrunkSuggestion{Reason: "no bridge to look at"}
	}
	counts := map[string]int{}
	for _, c := range probe.Clients {
		if c.Port != "" {
			counts[c.Port]++
		}
	}
	port, n := pickTrunkPort(counts, 3)
	if port == "" {
		return TrunkSuggestion{Neighbors: n, Reason: "no port concentrates the neighbours"}
	}
	return TrunkSuggestion{Port: port, Neighbors: n, Reason: "most learned neighbours"}
}

// pickTrunkPort returns the port with the highest count above min. Ties are
// broken by name so the answer is stable between calls.
func pickTrunkPort(counts map[string]int, min int) (string, int) {
	best, bestN := "", 0
	for port, n := range counts {
		if n > bestN || (n == bestN && (best == "" || port < best)) {
			best, bestN = port, n
		}
	}
	if bestN < min {
		return "", bestN
	}
	return best, bestN
}
