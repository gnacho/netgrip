package modules

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

// Fleet Wi-Fi parity (#1307): compares the main SSIDs and their keys across
// the whole fleet so the Fleet page can warn when nodes do not broadcast the
// same network. Keys never leave this process: only their SHA-256 is compared.
type FleetWifiDrift struct {
	Equal        bool              `json:"equal"`
	SSIDMismatch bool              `json:"ssid_mismatch"`
	KeyMismatch  bool              `json:"key_mismatch"`
	KeysCompared bool              `json:"keys_compared"`
	Unreachable  int               `json:"unreachable"`
	Members      []FleetWifiMember `json:"members"`
}

type FleetWifiMember struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Local     bool     `json:"local"`
	Reachable bool     `json:"reachable"`
	Error     string   `json:"error,omitempty"`
	SSIDs     []string `json:"ssids"`
}

type fleetWifiNet struct {
	SSID       string
	Encryption string
	Hidden     bool
	KeyHash    string
	HasKey     bool
	KeyKnown   bool
}

type fleetWifiGroup struct {
	ID        string
	Name      string
	Local     bool
	Reachable bool
	Error     string
	Nets      []fleetWifiNet
}

// Seam for tests: the real probe reads ubus and UCI on this router.
var fleetLocalWifiFn = localFleetWifiNets

func isFleetMainWifiSection(section string) bool {
	if section == "" {
		return false
	}
	if strings.HasPrefix(section, guestSection) || strings.HasPrefix(section, iotSection) {
		return false
	}
	return true
}

func keyHash(key string) string {
	if key == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

func localFleetWifiNets() ([]fleetWifiNet, error) {
	ui, err := ProbeWifiUI()
	if err != nil {
		return nil, err
	}
	out := []fleetWifiNet{}
	for _, u := range ui {
		if u.Disabled || !isFleetMainWifiSection(u.Section) {
			continue
		}
		key := WifiKey(u.Section)
		out = append(out, fleetWifiNet{
			SSID:       u.SSID,
			Encryption: u.Encryption,
			Hidden:     u.Hidden,
			KeyHash:    keyHash(key),
			HasKey:     key != "",
			KeyKnown:   true,
		})
	}
	return out, nil
}

func fetchFleetWifiMember(node FleetNode) fleetWifiGroup {
	g := fleetWifiGroup{ID: node.ID, Name: node.Name}
	client, base, err := fleetPeerClient(node, 6*time.Second)
	if err != nil {
		g.Error = err.Error()
		return g
	}
	resp, err := client.Get(base + "/api/wifi")
	if err != nil {
		g.Error = fmt.Sprintf("wifi: %v", err)
		return g
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		g.Error = fmt.Sprintf("wifi answered HTTP %d", resp.StatusCode)
		return g
	}
	var probe struct {
		Interfaces []struct {
			Section    string `json:"section"`
			SSID       string `json:"ssid"`
			Encryption string `json:"encryption"`
			HasKey     bool   `json:"has_key"`
			Hidden     bool   `json:"hidden"`
			Disabled   bool   `json:"disabled"`
		} `json:"interfaces"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, fleetReplyMaxBytes)).Decode(&probe); err != nil {
		g.Error = "wifi decode"
		return g
	}
	for _, iface := range probe.Interfaces {
		if iface.Disabled || !isFleetMainWifiSection(iface.Section) {
			continue
		}
		n := fleetWifiNet{
			SSID:       iface.SSID,
			Encryption: iface.Encryption,
			Hidden:     iface.Hidden,
			HasKey:     iface.HasKey,
			KeyKnown:   !iface.HasKey,
		}
		if iface.HasKey {
			kr, err := client.Get(base + "/api/wifi/key?section=" + url.QueryEscape(iface.Section))
			if err == nil {
				var k struct {
					Key string `json:"key"`
				}
				if kr.StatusCode == 200 && json.NewDecoder(io.LimitReader(kr.Body, fleetReplyMaxBytes)).Decode(&k) == nil {
					n.KeyKnown = true
					n.KeyHash = keyHash(k.Key)
				}
				kr.Body.Close()
			}
		}
		g.Nets = append(g.Nets, n)
	}
	g.Reachable = true
	return g
}

func boolTag(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

func sortedSignedSet(set map[string]bool) string {
	keys := make([]string, 0, len(set))
	for k := range set {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return strings.Join(keys, "\n")
}

func evaluateFleetWifiDrift(groups []fleetWifiGroup) FleetWifiDrift {
	report := FleetWifiDrift{
		Equal:   true,
		Members: make([]FleetWifiMember, 0, len(groups)),
	}
	keysCompared := true
	firstBase, firstFull := "", ""
	haveFirst := false
	for _, g := range groups {
		m := FleetWifiMember{
			ID: g.ID, Name: g.Name, Local: g.Local, Reachable: g.Reachable, Error: g.Error, SSIDs: []string{},
		}
		if !g.Reachable {
			report.Unreachable++
			report.Members = append(report.Members, m)
			continue
		}
		baseSet := map[string]bool{}
		fullSet := map[string]bool{}
		ssidSet := map[string]bool{}
		for _, n := range g.Nets {
			baseKey := n.SSID + "\x00" + n.Encryption + "\x00" + boolTag(n.Hidden)
			baseSet[baseKey] = true
			if n.SSID != "" {
				ssidSet[n.SSID] = true
			}
			if n.HasKey && !n.KeyKnown {
				keysCompared = false
			}
			kh := n.KeyHash
			if !n.KeyKnown {
				kh = "?"
			}
			fullSet[baseKey+"\x00"+kh] = true
		}
		base := sortedSignedSet(baseSet)
		full := sortedSignedSet(fullSet)
		ssids := make([]string, 0, len(ssidSet))
		for s := range ssidSet {
			ssids = append(ssids, s)
		}
		sort.Strings(ssids)
		m.SSIDs = ssids
		report.Members = append(report.Members, m)
		if !haveFirst {
			firstBase, firstFull, haveFirst = base, full, true
			continue
		}
		if base != firstBase {
			report.SSIDMismatch = true
		} else if full != firstFull {
			// Only compare keys when the SSIDs and security already match:
			// a different set of networks is not a password mismatch.
			report.KeyMismatch = true
		}
	}
	report.KeysCompared = keysCompared
	if !keysCompared {
		// Without key hashes from every member, a difference in the full
		// signature says nothing reliable about passwords.
		report.KeyMismatch = false
	}
	report.Equal = !report.SSIDMismatch && !report.KeyMismatch && report.Unreachable == 0
	return report
}

// FleetWifiDriftReport reads every fleet member's main Wi-Fi and compares the
// SSIDs, security and key hashes. Local node first, peers in parallel.
func FleetWifiDriftReport() FleetWifiDrift {
	cfg, err := LoadFleetConfig()
	if err != nil {
		cfg = FleetConfig{}
	}
	localID, ownName := fleetOwnIDFn()
	groups := make([]fleetWifiGroup, 1+len(cfg.Nodes))
	local := fleetWifiGroup{ID: localID, Name: ownName, Local: true}
	if nets, err := fleetLocalWifiFn(); err != nil {
		local.Error = err.Error()
	} else {
		local.Reachable = true
		local.Nets = nets
	}
	groups[0] = local
	var wg sync.WaitGroup
	for i, n := range cfg.Nodes {
		wg.Add(1)
		go func(idx int, node FleetNode) {
			defer wg.Done()
			groups[idx] = fetchFleetWifiMember(node)
		}(i+1, n)
	}
	wg.Wait()
	return evaluateFleetWifiDrift(groups)
}
