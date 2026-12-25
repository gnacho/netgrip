package modules

import (
	"fmt"
)

type SwitchMode struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

func ListSwitchModes() []SwitchMode {
	return []SwitchMode{
		{
			ID:          "extender",
			Name:        "Extender (flat bridge)",
			Description: "Every port back in the LAN, no VLAN segmentation",
		},
		{
			ID:          "segmented-home",
			Name:        "Segmented home",
			Description: "Ports 1-2 stay in the LAN, port 3 goes to VLAN 10 (IoT) and port 4 to VLAN 20 (guests). The uplink carries both VLANs tagged. The router has to serve those networks",
		},
	}
}

func ApplySwitchMode(id, uplinkPort, from string) error {
	switch id {
	case "extender":
		return applyExtender()
	case "segmented-home":
		return applySegmentedHome(uplinkPort, from)
	default:
		return fmt.Errorf("unknown switch mode: %s", id)
	}
}

// applyExtender puts every port back in the LAN.
func applyExtender() error {
	plan, err := currentVLANPlan("")
	if err != nil {
		return err
	}
	for vid := range plan.before {
		if plan.guarded[vid] {
			continue
		}
		if iface := VLANInterfaceSection(plan.sections, plan.bridge, vid); iface != "" {
			return fmt.Errorf("VLAN %d still carries the %q network; delete that network first", vid, iface)
		}
		if err := plan.remove(vid); err != nil {
			return err
		}
	}
	_, err = plan.commit([]string{"network"}, nil, nil)
	return err
}

// applySegmentedHome keeps the first two ports in the LAN, puts the third in
// VLAN 10 (IoT) and the fourth in VLAN 20 (guests). The uplink carries both
// tagged and stays in the LAN untagged, which is how it was already working.
func applySegmentedHome(uplink, from string) error {
	if uplink == "" {
		return fmt.Errorf("uplink port required")
	}
	var access []string
	for _, p := range bridgePortList() {
		if p != uplink {
			access = append(access, p)
		}
	}
	plan, err := currentVLANPlan(from)
	if err != nil {
		return err
	}
	for i, vid := range []int{10, 20} {
		members := []VLANPort{{Port: uplink, Tagged: true}}
		if port := i + 2; port < len(access) {
			plan.leave(access[port])
			members = append(members, VLANPort{Port: access[port], PVID: true})
		}
		if err := plan.set(vid, members); err != nil {
			return err
		}
	}
	_, err = plan.commit([]string{"network"}, nil, nil)
	return err
}
