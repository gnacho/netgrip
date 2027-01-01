package modules

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gnacho/netgrip/internal/executor"
)

// vlanPlan turns a wanted VLAN membership into UCI ops without cutting the
// LAN off. Every feature that writes bridge-vlan sections goes through it.
//
// The first bridge-vlan section switches the whole bridge to VLAN filtering:
// from then on, a port in no VLAN carries nothing. Creating a single VLAN on
// a plain bridge therefore took the LAN down on every port, router included.
// The plan adds VLAN 1 with the remaining ports and moves the LAN onto it in
// the same change (#956).
type vlanPlan struct {
	bridge   string
	sections map[string]uciSection
	names    map[int]string // existing UCI section of each VLAN
	before   map[int][]VLANPort
	after    map[int][]VLANPort
	lan      int  // VLAN that carries the LAN, 0 when it cannot be told
	convert  bool // the bridge does not filter yet
	guarded  map[int]bool
	admin    string // port the browser making the change comes in through
	removed  map[int]bool
}

const defaultLANVID = 1

func newVLANPlan(sections map[string]uciSection, bridge string) *vlanPlan {
	p := &vlanPlan{
		bridge: bridge, sections: sections,
		names: map[int]string{}, before: map[int][]VLANPort{}, after: map[int][]VLANPort{},
		guarded: protectedVIDs(sections, bridge), removed: map[int]bool{},
	}
	for name, v := range vlanSections(sections, bridge) {
		if old, dup := p.names[v.VID]; dup && old < name {
			continue
		}
		p.names[v.VID] = name
		p.before[v.VID] = v.Ports
		p.after[v.VID] = slices.Clone(v.Ports)
	}
	device := sections["lan"].Option("device")
	if vid, err := strconv.Atoi(strings.TrimPrefix(device, bridge+".")); err == nil {
		p.lan = vid
	} else if device == bridge && len(p.names) == 0 {
		p.convert, p.lan = true, defaultLANVID
		p.guarded[p.lan] = true
		for port := range configuredBridgePorts(sections, bridge) {
			for _, one := range strings.Fields(port) {
				p.after[p.lan] = append(p.after[p.lan], VLANPort{Port: one, PVID: true})
			}
		}
		sort.Slice(p.after[p.lan], func(i, j int) bool { return p.after[p.lan][i].Port < p.after[p.lan][j].Port })
	}
	return p
}

// set replaces the membership of one VLAN. An untagged port leaves the LAN,
// but is refused when another VLAN already has it untagged.
func (p *vlanPlan) set(vid int, ports []VLANPort) error {
	if vid < 1 || vid > 4094 {
		return fmt.Errorf("VLAN ID must be 1-4094")
	}
	if p.guarded[vid] {
		return fmt.Errorf("VLAN %d carries this router's own LAN and cannot be edited here", vid)
	}
	out := make([]VLANPort, 0, len(ports))
	for _, port := range ports {
		if port.Tagged {
			// A tagged member never carries the PVID.
			port.PVID = false
			out = append(out, port)
			continue
		}
		for other, members := range p.after {
			i := slices.IndexFunc(members, func(m VLANPort) bool { return m.Port == port.Port && !m.Tagged })
			if other == vid || i < 0 {
				continue
			}
			// Two untagged VLANs on one port emit indistinguishable frames.
			if other != p.lan {
				return fmt.Errorf("port %s is already untagged in VLAN %d; a port can be untagged in only one VLAN", port.Port, other)
			}
			if port.Port == p.admin {
				return fmt.Errorf("you are connected through port %s: taking it out of the LAN would cut you off, so make this change from another port", port.Port)
			}
			p.after[other] = slices.Delete(slices.Clone(members), i, i+1)
		}
		out = append(out, port)
	}
	p.after[vid] = out
	delete(p.removed, vid)
	return nil
}

func (p *vlanPlan) remove(vid int) error {
	if p.guarded[vid] {
		return fmt.Errorf("VLAN %d carries this router's own LAN and cannot be deleted", vid)
	}
	if _, ok := p.after[vid]; !ok {
		return fmt.Errorf("VLAN %d not found", vid)
	}
	delete(p.after, vid)
	p.removed[vid] = true
	return nil
}

// leave takes a port out of every VLAN but the LAN.
func (p *vlanPlan) leave(port string) {
	for vid, members := range p.after {
		if !p.guarded[vid] {
			p.after[vid] = slices.DeleteFunc(slices.Clone(members), func(m VLANPort) bool { return m.Port == port })
		}
	}
}

// join adds one port to a VLAN, creating the VLAN when needed.
func (p *vlanPlan) join(vid int, port VLANPort) error {
	if vid == p.lan && !port.Tagged {
		return nil // ops gives the LAN back any port left without a VLAN
	}
	members := slices.DeleteFunc(slices.Clone(p.after[vid]), func(m VLANPort) bool { return m.Port == port.Port })
	return p.set(vid, append(members, port))
}

func untaggedSomewhere(vlans map[int][]VLANPort, port string) bool {
	for _, members := range vlans {
		if slices.ContainsFunc(members, func(m VLANPort) bool { return m.Port == port && !m.Tagged }) {
			return true
		}
	}
	return false
}

// ops returns the UCI changes, not committed. No changes means no ops.
func (p *vlanPlan) ops() ([]executor.Op, error) {
	if p.lan != 0 && !p.convert {
		p.returnPortsToLAN()
	}
	if p.lan != 0 {
		had := p.convert || slices.ContainsFunc(p.before[p.lan], func(m VLANPort) bool { return !m.Tagged })
		if had && !slices.ContainsFunc(p.after[p.lan], func(m VLANPort) bool { return !m.Tagged }) {
			return nil, fmt.Errorf("leave at least one port in the LAN, or there is no way back into this device")
		}
	}

	var ops []executor.Op
	set := func(key, value string) {
		ops = append(ops, executor.Op{Kind: "uci_set", Args: []string{"network." + key, value}})
	}
	vids := make([]int, 0, len(p.after))
	for vid := range p.after {
		vids = append(vids, vid)
	}
	sort.Ints(vids)
	if p.convert && len(vids) == 1 {
		return nil, nil // nothing but the LAN: the bridge stays as it is
	}
	for _, vid := range vids {
		ports, section := p.after[vid], p.names[vid]
		if section != "" && slices.Equal(ports, p.before[vid]) {
			continue
		}
		if err := checkNotStranding(vid, ports, p.sections, p.bridge); err != nil {
			return nil, err
		}
		if section == "" {
			section = fmt.Sprintf("netgrip_vlan_%d", vid)
			set(section, "bridge-vlan")
			set(section+".device", p.bridge)
			set(section+".vlan", strconv.Itoa(vid))
		}
		ops = append(ops, vlanPortOps(section, ports, len(p.sections[section].Options["ports"]) > 0)...)
	}
	var gone []string
	for vid := range p.removed {
		if section := p.names[vid]; section != "" {
			gone = append(gone, section)
		}
	}
	for _, section := range lastSectionFirst(gone) {
		ops = append(ops, executor.Op{Kind: "uci_delete", Args: []string{"network." + section}})
	}
	if p.convert {
		// Whatever sat on the bridge itself now sits on the LAN VLAN.
		names := make([]string, 0, len(p.sections))
		for name := range p.sections {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			s := p.sections[name]
			switch {
			case s.Type == "interface" && s.Option("device") == p.bridge:
				set(name+".device", p.lanDevice())
			case s.Type == "device" && s.Option("ifname") == p.bridge && s.Option("type") != "8021q":
				set(name+".ifname", p.lanDevice())
			case s.Type == "device" && s.Option("name") == p.bridge && s.Option("vlan_filtering") == "0":
				set(name+".vlan_filtering", "1")
			}
		}
	}
	return ops, nil
}

// lastSectionFirst orders sections for deletion. Deleting @type[1] renames
// @type[2] to @type[1], so the highest index has to go first.
func lastSectionFirst(names []string) []string {
	index := func(name string) int {
		_, rest, _ := strings.Cut(name, "[")
		n, _ := strconv.Atoi(strings.TrimSuffix(rest, "]"))
		return n
	}
	sort.Slice(names, func(i, j int) bool {
		if a, b := index(names[i]), index(names[j]); a != b {
			return a > b
		}
		return names[i] < names[j]
	})
	return names
}

func (p *vlanPlan) lanDevice() string { return fmt.Sprintf("%s.%d", p.bridge, p.lan) }

// returnPortsToLAN gives the LAN back the ports that lost their untagged
// VLAN. Without one they would be dead, with no way to fix it from the panel.
func (p *vlanPlan) returnPortsToLAN() {
	var lost []string
	for vid, members := range p.before {
		for _, m := range members {
			if vid == p.lan || m.Tagged || untaggedSomewhere(p.after, m.Port) || slices.Contains(lost, m.Port) ||
				slices.ContainsFunc(p.after[p.lan], func(l VLANPort) bool { return l.Port == m.Port }) {
				continue
			}
			lost = append(lost, m.Port)
		}
	}
	sort.Strings(lost)
	for _, port := range lost {
		p.after[p.lan] = append(p.after[p.lan], VLANPort{Port: port, PVID: true})
	}
}

// commit applies the plan together with extra ops on the given configs, and
// puts all of them back when an op fails, the LAN does not return or check
// is not happy. It reports whether it rolled back.
func (p *vlanPlan) commit(configs []string, extra []executor.Op, check func() error) (rolledBack bool, err error) {
	var undo undoLog
	defer undo.report(&rolledBack, &err)
	ops, err := p.ops()
	if err != nil {
		return false, err
	}
	ops = append(ops, extra...)
	if len(ops) == 0 {
		return false, nil
	}
	if slices.Contains(configs, "netgrip") {
		if err := ensureNetgripPackage(); err != nil {
			return false, err
		}
	}
	saved := make([]string, len(configs))
	for i, c := range configs {
		if saved[i], err = executor.Snapshot(c); err != nil {
			return false, err
		}
		ops = append(ops, executor.Op{Kind: "uci_commit", Args: []string{c}})
	}
	reload := func() error {
		if slices.Contains(configs, "firewall") {
			return reloadNetworkStack()
		}
		return executor.Run(executor.Op{Kind: "initd", Args: []string{"network", "reload"}})
	}
	restore := func() {
		for i, c := range configs {
			undo.restore(c, saved[i])
		}
		undo.reloaded(reload())
	}

	lanDevice := p.sections["lan"].Option("device")
	lanWasUp := lanDevice != "" && interfaceUpOn("lan", lanDevice)
	if p.convert {
		lanDevice = p.lanDevice()
	}
	if err := executor.Apply(ops, nil); err != nil {
		restore()
		return true, err
	}
	_ = reload()
	if lanWasUp && !waitInterfaceUpOn("lan", lanDevice) {
		restore()
		return true, fmt.Errorf("the LAN did not come back; previous configuration restored")
	}
	if check != nil {
		if err := check(); err != nil {
			restore()
			return true, err
		}
	}
	return false, nil
}

// interfaceUpOn asks netifd whether an interface is up, on the given device
// unless that is empty.
func interfaceUpOn(iface, device string) bool {
	out, err := deadlineOutput("ubus", "call", "network.interface."+iface, "status")
	if err != nil {
		return false
	}
	var st struct {
		Up     bool   `json:"up"`
		Device string `json:"l3_device"`
	}
	return json.Unmarshal(out, &st) == nil && st.Up && (device == "" || st.Device == device)
}

func waitInterfaceUp(iface string) bool { return waitInterfaceUpOn(iface, "") }

func waitInterfaceUpOn(iface, device string) bool {
	for i := 0; i < 16; i++ {
		if interfaceUpOn(iface, device) {
			return true
		}
		time.Sleep(500 * time.Millisecond)
	}
	return false
}

// currentVLANPlan starts a plan from the live configuration. from is the
// address of the browser asking for it, empty when that does not matter.
func currentVLANPlan(from string) (*vlanPlan, error) {
	show, err := uciShowNetwork()
	if err != nil {
		return nil, fmt.Errorf("read network config: %w", err)
	}
	plan := newVLANPlan(parseUCIShow(show, "network"), LANBridge())
	plan.admin = portOfAddress(from)
	return plan, nil
}

// portOfAddress finds the switch port a LAN address was learned on, or ""
// when it is not on this switch.
func portOfAddress(ip string) string {
	if ip == "" {
		return ""
	}
	arp, err := os.ReadFile(arpFilePath)
	if err != nil {
		return ""
	}
	mac := arpMACForIP(string(arp), ip)
	if mac == "" {
		return ""
	}
	for port, macs := range bridgeFdb() {
		if slices.ContainsFunc(macs, func(m string) bool { return strings.EqualFold(m, mac) }) {
			return port
		}
	}
	return ""
}
