package modules

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/gnacho/netgrip/internal/executor"
)

type PortTemplateVLAN struct {
	VID    int  `json:"vid"`
	Tagged bool `json:"tagged"`
}

type PortTemplate struct {
	Name        string             `json:"name"`
	Description string             `json:"description"`
	VLANs       []PortTemplateVLAN `json:"vlans"`
	AdminUp     bool               `json:"admin_up"`
	SpeedMbps   int                `json:"speed_mbps"`
}

func ListPortTemplates() []PortTemplate {
	out, err := deadlineOutput("uci", "show", "netgrip")
	if err != nil {
		return []PortTemplate{}
	}
	return listPortTemplatesFrom(string(out))
}

// listPortTemplatesFrom parses `uci show netgrip` output for port_template
// sections ("netgrip.<section>=port_template"). Never returns nil.
func listPortTemplatesFrom(out string) []PortTemplate {
	templates := map[string]*PortTemplate{}
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "netgrip.") {
			continue
		}
		parts := strings.SplitN(line, "=", 2)
		if len(parts) != 2 {
			continue
		}
		key := parts[0]
		val := strings.Trim(parts[1], "'")

		rel := strings.TrimPrefix(key, "netgrip.")
		if !strings.Contains(rel, ".") {
			// section header: netgrip.<section>=port_template
			if val == "port_template" {
				templates[rel] = &PortTemplate{Name: rel}
			}
			continue
		}
		sec, opt, _ := strings.Cut(rel, ".")
		t, ok := templates[sec]
		if !ok {
			continue
		}
		switch opt {
		case "description":
			t.Description = val
		case "admin_up":
			t.AdminUp = val == "1"
		case "speed_mbps":
			if v, err := parseInt(val); err == nil {
				t.SpeedMbps = v
			}
		case "vlans_json":
			json.Unmarshal([]byte(val), &t.VLANs)
		}
	}
	result := make([]PortTemplate, 0, len(templates))
	for _, t := range templates {
		result = append(result, *t)
	}
	return result
}

func parseInt(s string) (int, error) {
	var v int
	_, err := fmt.Sscanf(s, "%d", &v)
	return v, err
}

type PortTemplateSave struct {
	Name        string             `json:"name"`
	Description string             `json:"description"`
	VLANs       []PortTemplateVLAN `json:"vlans"`
	AdminUp     bool               `json:"admin_up"`
	SpeedMbps   int                `json:"speed_mbps"`
}

func SavePortTemplate(tpl PortTemplateSave) error {
	if tpl.Name == "" {
		return fmt.Errorf("name required")
	}
	secName := sanitizeUCIKey(tpl.Name)
	_ = EnsureNetgripSection("port_templates", "port_templates")
	if !uciSectionExists("netgrip." + secName) {
		_, _ = deadlineStdin(deadlineAction, "config port_template '"+secName+"'\n", "uci", "-m", "import", "netgrip")
	}

	vlansJSON, _ := json.Marshal(tpl.VLANs)
	adminUp := "0"
	if tpl.AdminUp {
		adminUp = "1"
	}

	ops := []executor.Op{
		{Kind: "uci_set", Args: []string{"netgrip." + secName + ".description", tpl.Description}},
		{Kind: "uci_set", Args: []string{"netgrip." + secName + ".admin_up", adminUp}},
		{Kind: "uci_set", Args: []string{"netgrip." + secName + ".speed_mbps", fmt.Sprintf("%d", tpl.SpeedMbps)}},
		{Kind: "uci_set", Args: []string{"netgrip." + secName + ".vlans_json", string(vlansJSON)}},
		{Kind: "uci_commit", Args: []string{"netgrip"}},
	}
	return executor.Apply(ops, nil)
}

func DeletePortTemplate(name string) error {
	secName := sanitizeUCIKey(name)
	if !uciSectionExists("netgrip." + secName) {
		return fmt.Errorf("template not found: %s", name)
	}
	ops := []executor.Op{
		{Kind: "uci_delete", Args: []string{"netgrip." + secName}},
		{Kind: "uci_commit", Args: []string{"netgrip"}},
	}
	return executor.Apply(ops, nil)
}

type PortTemplateApply struct {
	Template string   `json:"template"`
	Ports    []string `json:"ports"`
}

func ApplyPortTemplate(req PortTemplateApply, from string) error {
	templates := ListPortTemplates()
	var tpl *PortTemplate
	for _, t := range templates {
		if sanitizeUCIKey(t.Name) == sanitizeUCIKey(req.Template) {
			tpl = &t
			break
		}
	}
	if tpl == nil {
		return fmt.Errorf("template not found: %s", req.Template)
	}

	plan, err := currentVLANPlan(from)
	if err != nil {
		return err
	}
	for _, port := range req.Ports {
		if len(tpl.VLANs) > 0 {
			plan.leave(port)
		}
		for _, vlan := range tpl.VLANs {
			if err := plan.join(vlan.VID, VLANPort{Port: port, Tagged: vlan.Tagged, PVID: !vlan.Tagged}); err != nil {
				return err
			}
		}
	}
	if _, err := plan.commit([]string{"network"}, nil, nil); err != nil {
		return err
	}

	for _, port := range req.Ports {
		if tpl.SpeedMbps > 0 {
			SetSwitchPort(SwitchPortEdit{Name: port, SpeedMbps: &tpl.SpeedMbps})
		}
		if tpl.AdminUp {
			executor.Run(executor.Op{Kind: "ip_link", Args: []string{port, "up"}})
		}
	}
	return nil
}
