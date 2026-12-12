package modules

import (
	"fmt"
	"strings"

	"github.com/gnacho/netgrip/internal/executor"
)

// LED editing (#led-config) on top of the read-only inventory in leds.go. The
// point of writing a LED is the trigger and its state, never the sysfs
// brightness directly: writing brightness drops the trigger (netdev on the
// port LEDs, heartbeat on the status one) and the indication with it. So
// every change here goes through UCI and a reload of the LED service, which is
// what procd reads on boot. That keeps the new setting after a reboot, which
// sysfs writes do not.

const (
	ledMaxIdLen   = 40
	ledHiddenPref = "netgrip_led_"
)

// LEDPatch is a partial change to one LED section. Only the fields set are
// written. Trigger "" means "none". A patch with no trigger and only Default
// changes the on/off of a LED that keeps its trigger, which is what the
// "turn LEDs off" switch needs.
type LEDPatch struct {
	Section  string  `json:"section"`
	Trigger  *string `json:"trigger,omitempty"`
	Default  *string `json:"default,omitempty"`
	Dev      *string `json:"dev,omitempty"`
	Mode     *string `json:"mode,omitempty"`
	DelayOn  *int    `json:"delay_on,omitempty"`
	DelayOff *int    `json:"delay_off,omitempty"`
}

// LEDEditProbe extends the inventory with what the editor needs: the triggers
// a LED advertises (so the form does not offer one the driver lacks) and the
// ports that a netdev trigger can watch.
type LEDEditProbe struct {
	Applicable bool        `json:"applicable"`
	LEDs       []DeviceLED `json:"leds"`
	// Triggers per sysfs name, read from /sys/class/leds/<sysfs>/trigger.
	Triggers map[string][]string `json:"triggers"`
	// Devices are netdev names a trigger may follow (lan1, wan, ...).
	Devices []string `json:"devices"`
}

// ProbeLEDEdit returns the editable view. It reuses ProbeLEDs so read-only
// callers keep the same shape.
func ProbeLEDEdit() *LEDEditProbe {
	base := ProbeLEDs()
	p := &LEDEditProbe{Applicable: base.Applicable, LEDs: base.LEDs, Triggers: map[string][]string{}, Devices: []string{}}

	if out, _ := deadlineOutput("sh", "-c", "ls /sys/class/net 2>/dev/null"); len(out) > 0 {
		for _, d := range lines(string(out)) {
			// lo is never a port worth watching; everything else (lan1, wan,
			// br-lan) is.
			if d == "lo" {
				continue
			}
			p.Devices = append(p.Devices, d)
		}
	}

	// The inventory only knows the sections UCI has. Board LEDs with no
	// section (blue:_1, yellow:_1 on some boards) live only in sysfs, and
	// "turn all LEDs off" has to reach them too, so complete the list.
	unknown := sysfsLEDsMissing(sectionSet())
	for _, name := range unknown {
		p.LEDs = append(p.LEDs, DeviceLED{
			Section:    name,
			Name:       name,
			Sysfs:      name,
			Trigger:    "",
			Brightness: -1,
		})
	}
	if len(p.LEDs) > 0 {
		p.Applicable = true
	}

	for _, l := range p.LEDs {
		out, err := deadlineOutput("sh", "-c", "cat /sys/class/leds/"+l.Sysfs+"/trigger 2>/dev/null")
		if err != nil {
			continue
		}
		var trig []string
		for _, t := range strings.Fields(string(out)) {
			t = strings.ReplaceAll(t, "[", "")
			t = strings.ReplaceAll(t, "]", "")
			if t != "" && t != "none" {
				trig = append(trig, t)
			}
		}
		p.Triggers[l.Sysfs] = append([]string{"none"}, trig...)
	}
	return p
}

// SetLEDs applies patches and, if turnOff is set, switches every LED in the
// inventory to default=0 in the same transaction. It returns the fresh
// inventory and whether the change was undone. Persisting goes through UCI and
// the led service; no sysfs write.
func SetLEDs(patches []LEDPatch, turnOff *bool) (*LEDEditProbe, bool, error) {
	var ops []executor.Op
	set := func(section, key, value string) {
		ops = append(ops, executor.Op{Kind: "uci_set", Args: []string{"system." + section + "." + key, value}})
	}

	for _, patch := range patches {
		section, err := resolveLEDSection(patch.Section)
		if err != nil {
			return ProbeLEDEdit(), false, err
		}
		if patch.Trigger != nil {
			trig := strings.TrimSpace(*patch.Trigger)
			if trig != "" && !validLEDTrigger(section, trig) {
				return ProbeLEDEdit(), false, fmt.Errorf("this LED cannot use trigger %q", trig)
			}
			if trig == "" {
				trig = "none"
			}
			set(section, "trigger", trig)
			// none, default-on, heartbeat and the phy* ones take no dev/mode;
			// remove stale values so the section reads like a fresh one. uci
			// set with an empty value leaves the option there, so delete.
			if trig == "none" || trig == "default-on" || trig == "heartbeat" || strings.HasPrefix(trig, "phy") {
				for _, opt := range []string{"dev", "mode"} {
					if uciSectionExists("system." + section + "." + opt) {
						ops = append(ops, executor.Op{Kind: "uci_delete", Args: []string{"system." + section + "." + opt}})
					}
				}
			}
		}
		if patch.Default != nil {
			v := strings.TrimSpace(*patch.Default)
			if v != "0" && v != "1" {
				return ProbeLEDEdit(), false, fmt.Errorf("default must be 0 or 1")
			}
			set(section, "default", v)
		}
		if patch.Dev != nil {
			set(section, "dev", strings.TrimSpace(*patch.Dev))
		}
		if patch.Mode != nil {
			set(section, "mode", strings.TrimSpace(*patch.Mode))
		}
		if patch.DelayOn != nil {
			if *patch.DelayOn < 0 {
				return ProbeLEDEdit(), false, fmt.Errorf("delay_on must be >= 0")
			}
			set(section, "delayon", fmt.Sprint(*patch.DelayOn))
		}
		if patch.DelayOff != nil {
			if *patch.DelayOff < 0 {
				return ProbeLEDEdit(), false, fmt.Errorf("delay_off must be >= 0")
			}
			set(section, "delayoff", fmt.Sprint(*patch.DelayOff))
		}
	}

	if turnOff != nil && *turnOff {
		// Off keeps the trigger (the hardware keeps reporting) but the LED
		// stays dark: default=0 leaves the LED able to come back on a later
		// on, without losing the section.
		zero := "0"
		for _, l := range ProbeLEDs().LEDs {
			section, err := resolveLEDSection(l.Section)
			if err != nil {
				continue
			}
			if patch := findPatch(patches, l.Section); patch != nil && patch.Default != nil {
				// An explicit patch wins over the global switch.
				continue
			}
			set(section, "default", zero)
		}
	}

	if len(ops) == 0 {
		return ProbeLEDEdit(), false, nil
	}
	ops = append(ops, executor.Op{Kind: "uci_commit", Args: []string{"system"}})
	// The led service re-reads /etc/config/system and re-applies every LED
	// with its trigger, which is exactly what a reboot does. No service =
	// nothing to reload.
	ops = append(ops, executor.Op{Kind: "service", Args: []string{"led", "reload"}})
	if err := executor.Apply(ops, nil); err != nil {
		return ProbeLEDEdit(), true, err
	}
	return ProbeLEDEdit(), false, nil
}

// resolveLEDSection accepts either a section name (led_wan_port_link) or a
// sysfs name (90000.mdio-1:18:green:wan) and returns the section to write.
func resolveLEDSection(sel string) (string, error) {
	sel = strings.TrimSpace(sel)
	if sel == "" {
		return "", fmt.Errorf("led is required")
	}
	// Already a section name.
	if strings.HasPrefix(sel, "led_") || uciSectionExists("system."+sel) {
		return sel, nil
	}
	// A sysfs path: find the section that points at it.
	for _, l := range ProbeLEDs().LEDs {
		if l.Sysfs == sel {
			return l.Section, nil
		}
	}
	// A LED in sysfs with no section of its own: create one named after it,
	// so the change survives a reboot instead of living only in sysfs.
	name := ledHiddenPref + sanitizeLED(sel)
	if len(name) > 0 {
		return name, nil
	}
	return "", fmt.Errorf("unknown led %q", sel)
}

func validLEDTrigger(section, trig string) bool {
	// A section that has not been created yet (a sysfs LED) has no trigger
	// list to check; accept anything non-empty and let the reload fail loudly.
	sysfs := ""
	for _, l := range ProbeLEDs().LEDs {
		if l.Section == section {
			sysfs = l.Sysfs
		}
	}
	if sysfs == "" {
		return true
	}
	out, err := deadlineOutput("sh", "-c", "cat /sys/class/leds/"+sysfs+"/trigger 2>/dev/null")
	if err != nil {
		return true
	}
	for _, t := range strings.Fields(string(out)) {
		if strings.Trim(t, "[]") == trig {
			return true
		}
	}
	return false
}

func findPatch(patches []LEDPatch, section string) *LEDPatch {
	for i := range patches {
		if patches[i].Section == section {
			return &patches[i]
		}
	}
	return nil
}

func sectionSet() map[string]bool {
	out := map[string]bool{}
	for _, l := range ProbeLEDs().LEDs {
		out[l.Sysfs] = true
	}
	return out
}

func sysfsLEDsMissing(known map[string]bool) []string {
	out, err := deadlineOutput("sh", "-c", "ls /sys/class/leds 2>/dev/null")
	if err != nil {
		return nil
	}
	var missing []string
	for _, name := range lines(string(out)) {
		if known[name] {
			continue
		}
		missing = append(missing, name)
	}
	return missing
}

func sanitizeLED(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	out := b.String()
	if len(out) > ledMaxIdLen {
		out = out[:ledMaxIdLen]
	}
	return out
}

// AddLED creates a system.led section for a physical LED (a sysfs name) and
// sets its trigger, then reloads the led service. The earlier flow only edited
// existing sections plus the bare sysfs LEDs; a new rule is one UCI section,
// the same shape `uci show system` already reads back.
func AddLED(name, sysfs, trigger string) (*LEDEditProbe, error) {
	sysfs = strings.TrimSpace(sysfs)
	if sysfs == "" {
		return ProbeLEDEdit(), fmt.Errorf("a LED (sysfs) is required")
	}
	trig := strings.TrimSpace(trigger)
	if trig == "" {
		trig = "none"
	}
	// The sysfs must exist: a section pointing at a LED the board does not
	// have is a typo that fails silently at reload.
	if out, err := deadlineOutput("sh", "-c", "test -e /sys/class/leds/"+sanitizeLED(sysfs)+" && echo ok"); err != nil || strings.TrimSpace(string(out)) != "ok" {
		return ProbeLEDEdit(), fmt.Errorf("there is no LED named %q on this device", sysfs)
	}

	section := "led_" + sanitizeLED(strings.ReplaceAll(sysfs, ":", "_"))
	if uciSectionExists("system." + section) {
		// Already has a section: fall back to a suffixed one instead of
		// clobbering what is there.
		section = section + "_ng"
	}

	ops := []executor.Op{
		{Kind: "uci_set", Args: []string{"system." + section, "led"}},
		{Kind: "uci_set", Args: []string{"system." + section + ".name", strings.TrimSpace(name)}},
		{Kind: "uci_set", Args: []string{"system." + section + ".sysfs", sysfs}},
		{Kind: "uci_set", Args: []string{"system." + section + ".trigger", trig}},
		{Kind: "uci_set", Args: []string{"system." + section + ".default", "1"}},
		{Kind: "uci_commit", Args: []string{"system"}},
		{Kind: "service", Args: []string{"led", "reload"}},
	}
	if err := executor.Apply(ops, nil); err != nil {
		return ProbeLEDEdit(), err
	}
	return ProbeLEDEdit(), nil
}

// DeleteLED removes a system.led section and reloads. A bare sysfs LED with no
// section (blue:_1 on some boards) has nothing to delete: its existence is
// hardware, and it is turned off with the global switch instead.
func DeleteLED(section string) (*LEDEditProbe, error) {
	section = strings.TrimSpace(section)
	if section == "" {
		return ProbeLEDEdit(), fmt.Errorf("led section is required")
	}
	if !uciSectionExists("system." + section) {
		return ProbeLEDEdit(), fmt.Errorf("%s has no configuration to delete; turn the LED off with the global switch", section)
	}
	ops := []executor.Op{
		{Kind: "uci_delete", Args: []string{"system." + section}},
		{Kind: "uci_commit", Args: []string{"system"}},
		{Kind: "service", Args: []string{"led", "reload"}},
	}
	if err := executor.Apply(ops, nil); err != nil {
		return ProbeLEDEdit(), err
	}
	return ProbeLEDEdit(), nil
}
