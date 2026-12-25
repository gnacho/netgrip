package modules

import "fmt"

type RoleProfile struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	VID         int    `json:"vid"`
	Isolated    bool   `json:"isolated"`
}

func ListRoleProfiles() []RoleProfile {
	return []RoleProfile{
		{ID: "trusted", Name: "Trusted", Description: "Your LAN", VID: 1, Isolated: false},
		{ID: "iot", Name: "IoT", Description: "VLAN 10, apart from the LAN", VID: 10, Isolated: true},
		{ID: "guest", Name: "Guest", Description: "VLAN 20, apart from the LAN", VID: 20, Isolated: true},
		{ID: "camera", Name: "Camera", Description: "VLAN 30, apart from the LAN", VID: 30, Isolated: true},
	}
}

type RoleApply struct {
	RoleID string `json:"role_id"`
	Port   string `json:"port"`
}

func ApplyRoleProfile(req RoleApply, from string) error {
	if req.RoleID == "" || req.Port == "" {
		return fmt.Errorf("role_id and port required")
	}

	var role *RoleProfile
	roles := ListRoleProfiles()
	for _, r := range roles {
		if r.ID == req.RoleID {
			r2 := r
			role = &r2
			break
		}
	}
	if role == nil {
		return fmt.Errorf("unknown role: %s", req.RoleID)
	}

	plan, err := currentVLANPlan(from)
	if err != nil {
		return err
	}
	// The VLAN itself is the isolation: it has no network on this device, so
	// nothing is forwarded between it and the LAN.
	plan.leave(req.Port)
	if req.RoleID != "trusted" {
		if err := plan.join(role.VID, VLANPort{Port: req.Port, PVID: true}); err != nil {
			return err
		}
	}
	_, err = plan.commit([]string{"network"}, nil, nil)
	return err
}
