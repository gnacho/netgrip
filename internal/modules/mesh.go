package modules

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/gnacho/netgrip/internal/executor"
)

// Mesh (802.11s) says how this router joins a wireless mesh as a node, and
// what it sees of it. It is not usteer: that steers clients between APs of the
// same network, while a mesh exchanges the traffic itself between nodes.
//
// The config lives in one wifi-iface per radio with mode=mesh, all sharing a
// mesh_id. The firewall side is the same network as the AP (lan by default),
// so joining a mesh needs no new zone.

const (
	meshSectionPrefix = "netgrip_mesh"
	meshMaxIdLen      = 32
)

// MeshNodeConfig is a user change to the mesh role on one radio.
type MeshNodeConfig struct {
	Enabled  bool   `json:"enabled"`
	Radio    string `json:"radio"`   // UCI device, e.g. radio1
	MeshID   string `json:"mesh_id"` // shared name of the mesh, 1..32 chars
	Key      string `json:"key"`     // optional SAE key (empty = open mesh)
	Network  string `json:"network"` // UCI network to bridge into, default lan
	Disabled bool   `json:"-"`       // internal: read back from uci
}

// MeshLink is one neighbour as the kernel reports it.
type MeshLink struct {
	MAC      string `json:"mac"`
	Inactive int    `json:"inactive_ms"`
	Signal   int    `json:"signal"`
	RxRate   int    `json:"rx_rate"` // Mbps times 100, /100 for display
	TxRate   int    `json:"tx_rate"`
}

// MeshInterface is one iface running 802.11s.
type MeshInterface struct {
	Ifname string     `json:"ifname"`
	MeshID string     `json:"mesh_id"`
	Links  []MeshLink `json:"links"`
}

// MeshProbe is the whole mesh view.
type MeshProbe struct {
	// Applicable: false on a managed switch, a travelling router or a build
	// whose radios cannot do mesh point. The UI hides the tab when false.
	Applicable bool `json:"applicable"`
	// Supported is what iw says about mesh point, per radio, so the operator
	// knows whether the absence of mesh is a config or a driver thing.
	Supported bool `json:"supported"`
	// Enabled: at least one netgrip mesh iface is up.
	Enabled bool   `json:"enabled"`
	MeshID  string `json:"mesh_id"`
	// Radios listed so the form can offer them.
	Radios     []string        `json:"radios"`
	Interfaces []MeshInterface `json:"interfaces"`
	// Nodes counts distinct neighbours, self excluded.
	Nodes int `json:"nodes"`
	// Note carries the reason when not applicable, already translated-free
	// (the UI maps codes). Empty when fine.
	Note string `json:"note"`
}

// meshSections returns the UCI wifi-iface sections netgrip created for mesh.
func meshSections() []string {
	out, err := deadlineOutput("sh", "-c",
		"uci show wireless 2>/dev/null | grep '=wifi-iface' | cut -d. -f2 | cut -d= -f1 | grep '^"+meshSectionPrefix+"'")
	if err != nil {
		return nil
	}
	return lines(string(out))
}

// meshRadioSupported asks iw whether a radio's phy advertises mesh point. A
// radio whose driver lacks it cannot be in a mesh, and the form must say so
// before the operator saves a change that silently does nothing.
func meshRadioSupported(radio string) bool {
	phy := uciGet("wireless." + radio + ".phy")
	if phy == "" {
		// No explicit phy: ask the first active phy as a coarse fallback.
		out, err := deadlineOutput("sh", "-c", "iw list 2>/dev/null | grep -c 'mesh point'")
		if err != nil {
			return false
		}
		n, _ := strconv.Atoi(strings.TrimSpace(string(out)))
		return n > 0
	}
	out, err := deadlineOutput("iw", "phy", phy, "info")
	if err != nil {
		return false
	}
	return strings.Contains(string(out), "mesh point")
}

// ProbeMesh reads the current mesh state without changing anything.
func ProbeMesh() *MeshProbe {
	p := &MeshProbe{Radios: []string{}, Interfaces: []MeshInterface{}}
	if !hasUplink() || !executor.ServiceEnabled("firewall") {
		p.Note = "not_a_router"
		return p
	}

	out, err := deadlineOutput("uci", "show", "wireless")
	if err != nil {
		p.Note = "no_wireless"
		return p
	}
	radios := radioDevices(string(out))
	p.Radios = radios
	for _, r := range radios {
		if meshRadioSupported(r) {
			p.Supported = true
			break
		}
	}
	if len(radios) == 0 {
		p.Note = "no_radios"
		return p
	}
	if !p.Supported {
		p.Note = "driver"
		p.Applicable = false
		return p
	}
	p.Applicable = true

	// Read the mesh id from the first enabled netgrip mesh iface.
	for _, sec := range meshSections() {
		if uciGet("wireless."+sec+".disabled") == "1" {
			continue
		}
		p.Enabled = true
		if id := uciGet("wireless." + sec + ".mesh_id"); id != "" {
			p.MeshID = id
			break
		}
	}

	// Live interfaces via iw, then their neighbours via iw ... station dump.
	iwOut, _ := deadlineOutput("sh", "-c", "iw dev 2>/dev/null")
	for _, chunk := range splitInterfaces(string(iwOut)) {
		if !strings.Contains(chunk, "type mesh point") {
			continue
		}
		iface := MeshInterface{Ifname: ifaceName(chunk), Links: []MeshLink{}}
		iface.MeshID = meshIDFromIw(chunk)
		dump, _ := deadlineOutput("sh", "-c", "iw dev "+iface.Ifname+" station dump 2>/dev/null")
		iface.Links = parseStationDump(string(dump))
		p.Interfaces = append(p.Interfaces, iface)
		p.Nodes += len(iface.Links)
	}
	return p
}

// meshOps builds the UCI transaction for a change. Like guest, it fails
// closed on bad input rather than writing a partial config.
func meshOps(cfg MeshNodeConfig) ([]executor.Op, error) {
	if cfg.Radio == "" || !isRadio(cfg.Radio) {
		return nil, fmt.Errorf("pick a radio")
	}
	id := strings.TrimSpace(cfg.MeshID)
	if cfg.Enabled {
		if id == "" {
			return nil, fmt.Errorf("mesh id is required")
		}
		if len(id) > meshMaxIdLen {
			return nil, fmt.Errorf("mesh id must be at most %d characters", meshMaxIdLen)
		}
		if cfg.Key != "" && len(cfg.Key) < 8 {
			return nil, fmt.Errorf("key must be at least 8 characters")
		}
		if !meshRadioSupported(cfg.Radio) {
			return nil, fmt.Errorf("this radio cannot join a mesh (driver has no mesh point)")
		}
	}

	network := cfg.Network
	if network == "" {
		network = "lan"
	}

	var ops []executor.Op
	set := func(key, value string) {
		ops = append(ops, executor.Op{Kind: "uci_set", Args: []string{key, value}})
	}

	section := meshSectionPrefix + "_" + cfg.Radio
	existing := uciSectionExists("wireless." + section)

	if !existing && cfg.Enabled {
		ops = append(ops, executor.Op{Kind: "uci_set", Args: []string{"wireless." + section, "wifi-iface"}})
	}

	if existing || cfg.Enabled {
		set("wireless."+section+".device", cfg.Radio)
		set("wireless."+section+".mode", "mesh")
		set("wireless."+section+".network", network)
		if id != "" {
			set("wireless."+section+".mesh_id", id)
		}
		if cfg.Key != "" {
			set("wireless."+section+".key", cfg.Key)
		}
		if !cfg.Enabled {
			set("wireless."+section+".disabled", "1")
		} else {
			set("wireless."+section+".disabled", "0")
		}
	} else {
		// Nothing to do: no section to flip and not enabling.
		return nil, nil
	}

	ops = append(ops, executor.Op{Kind: "uci_commit", Args: []string{"wireless"}})
	ops = append(ops, executor.Op{Kind: "wifi_reload", Args: []string{cfg.Radio}})
	return ops, nil
}

// SetMesh applies a change. It returns the fresh probe and whether the change
// was rolled back. No healthcheck: a mesh node that fails to start only leaves
// the router without mesh, not without the panel, so there is nothing to
// guard against like there is on a LAN or port change.
func SetMesh(cfg MeshNodeConfig) (*MeshProbe, bool, error) {
	ops, err := meshOps(cfg)
	if err != nil {
		return ProbeMesh(), false, err
	}
	if len(ops) == 0 {
		return ProbeMesh(), false, nil
	}
	if err := executor.Apply(ops, nil); err != nil {
		return ProbeMesh(), true, err
	}
	return ProbeMesh(), false, nil
}

// --- parsing helpers -------------------------------------------------------

// lines splits command output into trimmed non-empty lines.
func lines(s string) []string {
	if s == "" {
		return nil
	}
	out := strings.Split(strings.TrimRight(s, "\n"), "\n")
	for i := range out {
		out[i] = strings.TrimSpace(out[i])
	}
	return out
}

func radioDevices(uciShowWireless string) []string {
	var out []string
	for _, line := range lines(uciShowWireless) {
		// wireless.radio0=wifi-device
		if !strings.HasSuffix(line, "=wifi-device") {
			continue
		}
		key := strings.TrimPrefix(line[:strings.IndexByte(line, '=')], "wireless.")
		if isRadio(key) {
			out = append(out, key)
		}
	}
	return out
}

func isRadio(name string) bool {
	if !strings.HasPrefix(name, "radio") {
		return false
	}
	_, err := strconv.Atoi(strings.TrimPrefix(name, "radio"))
	return err == nil
}

// splitInterfaces cuts `iw dev` output into one chunk per "phy#N" block.
func splitInterfaces(out string) []string {
	var chunks []string
	var cur strings.Builder
	for _, line := range lines(out) {
		if strings.HasPrefix(line, "phy#") && cur.Len() > 0 {
			chunks = append(chunks, cur.String())
			cur.Reset()
		}
		cur.WriteString(line)
		cur.WriteByte('\n')
	}
	if cur.Len() > 0 {
		chunks = append(chunks, cur.String())
	}
	return chunks
}

func ifaceName(chunk string) string {
	for _, line := range lines(chunk) {
		if i := strings.Index(line, "Interface "); i >= 0 {
			return strings.TrimSpace(line[i+len("Interface "):])
		}
	}
	return ""
}

func meshIDFromIw(chunk string) string {
	for _, line := range lines(chunk) {
		if i := strings.Index(line, "mesh id "); i >= 0 {
			return strings.TrimSpace(line[i+len("mesh id "):])
		}
	}
	return ""
}

// parseStationDump reads `iw dev <if> station dump`: one block per neighbour,
// fields "Station <mac>", "inactive time:", "signal:", "rx bitrate:".
func parseStationDump(dump string) []MeshLink {
	var links []MeshLink
	var cur *MeshLink
	flush := func() {
		if cur != nil && cur.MAC != "" {
			links = append(links, *cur)
		}
		cur = nil
	}
	for _, line := range lines(dump) {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "Station ") {
			flush()
			fields := strings.Fields(t)
			if len(fields) >= 2 {
				cur = &MeshLink{MAC: strings.ToUpper(fields[1])}
			}
			continue
		}
		if cur == nil || !strings.Contains(t, ":") {
			continue
		}
		k, v, _ := strings.Cut(t, ":")
		v = strings.TrimSpace(v)
		switch strings.TrimSpace(k) {
		case "inactive time":
			cur.Inactive = leadingInt(v)
		case "signal":
			cur.Signal = leadingIntSigned(v)
		case "rx bitrate":
			cur.RxRate = rateToCenti(v)
		case "tx bitrate":
			cur.TxRate = rateToCenti(v)
		}
	}
	flush()
	return links
}

func leadingInt(s string) int {
	f := strings.Fields(s)
	if len(f) == 0 {
		return 0
	}
	n, _ := strconv.Atoi(f[0])
	return n
}

func leadingIntSigned(s string) int {
	f := strings.Fields(s)
	if len(f) == 0 {
		return 0
	}
	n, _ := strconv.Atoi(f[0])
	return n
}

// rateToCenti turns "130.0 MBit/s" into 13000 so the JSON stays integral.
func rateToCenti(s string) int {
	f := strings.Fields(s)
	if len(f) == 0 {
		return 0
	}
	v, err := strconv.ParseFloat(f[0], 64)
	if err != nil {
		return 0
	}
	return int(v * 100)
}
