package modules

import (
	"fmt"
	"log"
	"os"
	"regexp"
	"strings"
	"unicode"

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
	// ledMaxDelayMs bounds the on and off times of the timer trigger: an hour.
	ledMaxDelayMs   = 3600000
	ledMaxModeWords = 16
	ledMaxLabelLen  = 64
)

// Everything a request can put in a LED section is a plain name or a small
// number, checked here before any op is built. The executor checks that a
// value can be handed to uci; what a LED option may hold is decided here.
var (
	// A LED section is a named one or an anonymous @led[N].
	reLEDSection = regexp.MustCompile(`^(@led\[\d+\]|[A-Za-z0-9_]+)$`)
	// Kernel trigger names: timer, default-on, phy0tpt, stmmac-0:00:link.
	reLEDTrigger = regexp.MustCompile(`^[A-Za-z0-9_.:@-]{1,64}$`)
	// The flags of the netdev trigger: link, tx, rx, link_1000.
	reLEDModeWord = regexp.MustCompile(`^[a-z0-9_]{1,32}$`)
)

// ledSysfsDir is where the kernel lists the LEDs. A var so tests can point it
// at a temp dir.
var ledSysfsDir = "/sys/class/leds"

// LEDPatch is a partial change to one LED section. Only the fields set are
// written. Trigger "" means "none". A patch with no trigger and only Default
// changes the on/off of a LED that keeps its trigger.
type LEDPatch struct {
	Section  string  `json:"section"`
	Name     *string `json:"name,omitempty"`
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
	// AllOff says the lights were turned off with the switch for all of them.
	AllOff bool `json:"all_off"`
}

// ProbeLEDEdit returns the editable view. It reuses ProbeLEDs so read-only
// callers keep the same shape.
func ProbeLEDEdit() *LEDEditProbe {
	base := ProbeLEDs()
	p := &LEDEditProbe{Applicable: base.Applicable, LEDs: base.LEDs, Triggers: map[string][]string{}, Devices: []string{}, AllOff: base.AllOff}

	devs, _ := os.ReadDir(sysClassNet)
	for _, d := range devs {
		// lo is never a port worth watching; everything else (lan1, wan,
		// br-lan) is.
		if d.Name() == "lo" {
			continue
		}
		p.Devices = append(p.Devices, d.Name())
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
		out := readLEDFile(l.Sysfs, "trigger")
		if out == "" {
			continue
		}
		var trig []string
		for _, t := range strings.Fields(out) {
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

// SetLEDs applies patches. It returns the fresh inventory and whether the
// change was undone. Persisting goes through UCI and the led service; no sysfs
// write.
//
// turnOff is the one switch for every light, see switchLEDs. It goes alone: a
// patch in the same request could ask for the opposite.
func SetLEDs(patches []LEDPatch, turnOff *bool) (*LEDEditProbe, bool, error) {
	ledsMu.Lock()
	defer ledsMu.Unlock()
	if turnOff != nil {
		if len(patches) > 0 {
			return ProbeLEDEdit(), false, fmt.Errorf("turn all the lights off or on, or change one of them, not both at once")
		}
		rolledBack, err := switchLEDs(*turnOff)
		return ProbeLEDEdit(), rolledBack, err
	}
	var ops []executor.Op
	// A board LED with no section yet: section name -> sysfs name. uci
	// refuses an option on a section nobody declared, and the led service
	// skips a section that does not say which LED it is, so both go in right
	// before the first option, once. A patch that writes nothing creates
	// nothing.
	creating := map[string]string{}
	declared := map[string]bool{}
	set := func(section, key, value string) {
		if sysfs, ok := creating[section]; ok && !declared[section] {
			declared[section] = true
			ops = append(ops,
				executor.Op{Kind: "uci_set", Args: []string{"system." + section, "led"}},
				executor.Op{Kind: "uci_set", Args: []string{"system." + section + ".sysfs", sysfs}},
			)
		}
		ops = append(ops, executor.Op{Kind: "uci_set", Args: []string{"system." + section + "." + key, value}})
	}

	for _, patch := range patches {
		section, sysfs, err := resolveLEDSection(patch.Section, creating)
		if err != nil {
			return ProbeLEDEdit(), false, err
		}
		if sysfs != "" {
			creating[section] = sysfs
		}
		if patch.Name != nil {
			name := strings.TrimSpace(*patch.Name)
			if !validLEDLabel(name) {
				return ProbeLEDEdit(), false, fmt.Errorf("the name of a LED takes up to %d letters, digits, spaces and -_.:()", ledMaxLabelLen)
			}
			if name != "" {
				set(section, "name", name)
			} else if uciSectionExists("system." + section + ".name") {
				ops = append(ops, executor.Op{Kind: "uci_delete", Args: []string{"system." + section + ".name"}})
			}
		}
		if patch.Trigger != nil {
			trig := strings.TrimSpace(*patch.Trigger)
			if trig != "" && (!validLEDTriggerName(trig) || !validLEDTrigger(section, trig)) {
				return ProbeLEDEdit(), false, fmt.Errorf("this LED cannot use trigger %q", trig)
			}
			if trig == "" {
				trig = "none"
			}
			set(section, "trigger", trig)
			// none, default-on, heartbeat and the phy* ones take no dev/mode;
			// remove stale values so the section reads like a fresh one. uci
			// set with an empty value leaves the option there, so delete. Not
			// while all the lights are off: the card then sends none for a LED
			// that gets its netdev trigger back, and needs its port with it.
			if !ledsAllOff() && (trig == "none" || trig == "default-on" || trig == "heartbeat" || strings.HasPrefix(trig, "phy")) {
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
			dev := strings.TrimSpace(*patch.Dev)
			if dev != "" && !validNetdevName(dev) {
				return ProbeLEDEdit(), false, fmt.Errorf("%q is not the name of a network device", dev)
			}
			set(section, "dev", dev)
		}
		if patch.Mode != nil {
			mode, ok := ledMode(*patch.Mode)
			if !ok {
				return ProbeLEDEdit(), false, fmt.Errorf("mode takes words such as link, tx and rx")
			}
			set(section, "mode", mode)
		}
		if patch.DelayOn != nil {
			if !validLEDDelay(*patch.DelayOn) {
				return ProbeLEDEdit(), false, fmt.Errorf("delay_on must be between 0 and %d ms", ledMaxDelayMs)
			}
			set(section, "delayon", fmt.Sprint(*patch.DelayOn))
		}
		if patch.DelayOff != nil {
			if !validLEDDelay(*patch.DelayOff) {
				return ProbeLEDEdit(), false, fmt.Errorf("delay_off must be between 0 and %d ms", ledMaxDelayMs)
			}
			set(section, "delayoff", fmt.Sprint(*patch.DelayOff))
		}
	}

	if len(ops) == 0 {
		return ProbeLEDEdit(), false, nil
	}
	// A batch that fails does so before its commit, and the executor reverts
	// what it had staged.
	if err := saveLEDs(ops); err != nil {
		return ProbeLEDEdit(), true, err
	}
	return ProbeLEDEdit(), false, nil
}

// saveLEDs commits the staged ops and then has the led service apply them.
// The service re-reads /etc/config/system and sets every LED up with its
// trigger, which is exactly what a reboot does.
//
// The reload is not part of the batch. Its exit status is that of the last
// LED the script walked, and a netdev LED with no port yet or a timer with no
// delays leaves it at 1 with every LED set up. By then the commit is done, so
// a non-zero reload is logged and the save stands.
func saveLEDs(ops []executor.Op) error {
	ops = append(ops, executor.Op{Kind: "uci_commit", Args: []string{"system"}})
	err := execOps(ops, nil)
	// The inventory the caller answers with reads `uci show system` through
	// a cache that the request itself may have filled before writing.
	InvalidateKey("ucishow|system")
	if err != nil {
		return err
	}
	if err := execRun(executor.Op{Kind: "initd", Args: []string{"led", "reload"}}); err != nil {
		log.Printf("leds: saved, but reloading the led service reported: %v", err)
	}
	return nil
}

// resolveLEDSection accepts either a section name (led_wan_port_link) or a
// sysfs name (90000.mdio-1:18:green:wan) and returns the section to write,
// which is always one of type led. sysfs is only set when that section does
// not exist yet: it is the LED the caller has to declare the section for.
// creating holds the sections the request is already going to create, by
// name, with the LED each one is for.
func resolveLEDSection(sel string, creating map[string]string) (section, sysfs string, err error) {
	sel = strings.TrimSpace(sel)
	if sel == "" {
		return "", "", fmt.Errorf("led is required")
	}
	// Already a section name.
	if isLEDSection(sel) {
		return sel, "", nil
	}
	// A sysfs path: find the section that points at it.
	for _, l := range ProbeLEDs().LEDs {
		if l.Sysfs == sel {
			return l.Section, "", nil
		}
	}
	// A LED in sysfs with no section of its own: create one named after it,
	// so the change survives a reboot instead of living only in sysfs. The
	// name goes into the sysfs option of that section, so it has to be a LED
	// the board really has.
	if !sysfsLEDExists(sel) {
		return "", "", fmt.Errorf("unknown led %q", sel)
	}
	return bareLEDSection(sel, creating)
}

// bareLEDSection returns the section for a LED of sysfs that no section points
// at. sysfs and creating are those of resolveLEDSection.
func bareLEDSection(sel string, creating map[string]string) (section, sysfs string, err error) {
	// Two sysfs names can give the same section name (blue:status and
	// blue_status). A section is this LED's only when its sysfs says so;
	// any other one with the name is somebody else's and stays untouched.
	for _, name := range ledSectionNames(ledHiddenPref + sanitizeLED(sel)) {
		if owner, ok := creating[name]; ok {
			if owner == sel {
				return name, sel, nil
			}
			continue
		}
		if !uciSectionExists("system." + name) {
			return name, sel, nil
		}
		if isLEDSection(name) && uciGet("system."+name+".sysfs") == sel {
			return name, "", nil
		}
	}
	return "", "", fmt.Errorf("no section name is free for led %q", sel)
}

// ledSectionNames lists the names the section of a LED may take: the plain
// one and, for when another section already has it, a few suffixed ones.
func ledSectionNames(base string) []string {
	names := []string{base, base + "_ng"}
	for i := 2; i <= 9; i++ {
		names = append(names, fmt.Sprintf("%s_ng%d", base, i))
	}
	return names
}

// isLEDSection reports whether name is a section of type led in the system
// config, the only kind these writers edit or delete.
func isLEDSection(name string) bool {
	return reLEDSection.MatchString(name) && uciGet("system."+name) == "led"
}

// validLEDTriggerName reports whether trig can be the name of a trigger.
// validLEDTrigger then checks it against the ones the LED advertises.
func validLEDTriggerName(trig string) bool {
	return validLEDName(trig) && reLEDTrigger.MatchString(trig)
}

// ledMode returns mode as it is written: its words, one space apart.
func ledMode(mode string) (string, bool) {
	var words []string
	for _, w := range strings.Split(mode, " ") {
		if w == "" {
			continue
		}
		if !reLEDModeWord.MatchString(w) {
			return "", false
		}
		words = append(words, w)
	}
	return strings.Join(words, " "), len(words) <= ledMaxModeWords
}

func validLEDDelay(ms int) bool {
	return ms >= 0 && ms <= ledMaxDelayMs
}

// validLEDLabel accepts the name a person gives a LED: letters, digits,
// spaces and a little punctuation, or nothing at all.
func validLEDLabel(name string) bool {
	if len([]rune(name)) > ledMaxLabelLen {
		return false
	}
	for _, r := range name {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune(" -_.:()/#", r) {
			return false
		}
	}
	return true
}

func validLEDTrigger(section, trig string) bool {
	// A section that has not been created yet (a sysfs LED) has no trigger
	// list to check; the caller has checked that it is a trigger name.
	sysfs := ""
	for _, l := range ProbeLEDs().LEDs {
		if l.Section == section {
			sysfs = l.Sysfs
		}
	}
	if sysfs == "" {
		return true
	}
	out := readLEDFile(sysfs, "trigger")
	if out == "" {
		return true
	}
	for _, t := range strings.Fields(out) {
		if strings.Trim(t, "[]") == trig {
			return true
		}
	}
	return false
}

func sectionSet() map[string]bool {
	out := map[string]bool{}
	for _, l := range ProbeLEDs().LEDs {
		out[l.Sysfs] = true
	}
	return out
}

func sysfsLEDsMissing(known map[string]bool) []string {
	entries, err := os.ReadDir(ledSysfsDir)
	if err != nil {
		return nil
	}
	var missing []string
	for _, e := range entries {
		if known[e.Name()] {
			continue
		}
		missing = append(missing, e.Name())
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

// validLEDName reports whether name can be an entry of /sys/class/leds. It is
// joined into a path, so a slash or a dot entry would point somewhere else.
func validLEDName(name string) bool {
	return name != "" && name != "." && name != ".." && !strings.ContainsAny(name, "/\x00")
}

// sysfsLEDExists reports whether the board has a LED with that sysfs name. The
// name is looked up as it is: sanitizeLED is for section names only, and
// sysfs names are full of the colons it replaces (green:wan).
func sysfsLEDExists(name string) bool {
	if !validLEDName(name) {
		return false
	}
	// Looked up in the listing, so the name never becomes part of a path.
	entries, err := os.ReadDir(ledSysfsDir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if e.Name() == name {
			return true
		}
	}
	return false
}

// AddLED creates a system.led section for a physical LED (a sysfs name) and
// sets its trigger, then reloads the led service. The earlier flow only edited
// existing sections plus the bare sysfs LEDs; a new rule is one UCI section,
// the same shape `uci show system` already reads back.
func AddLED(name, sysfs, trigger string) (*LEDEditProbe, error) {
	ledsMu.Lock()
	defer ledsMu.Unlock()
	sysfs = strings.TrimSpace(sysfs)
	if sysfs == "" {
		return ProbeLEDEdit(), fmt.Errorf("a LED (sysfs) is required")
	}
	name = strings.TrimSpace(name)
	if !validLEDLabel(name) {
		return ProbeLEDEdit(), fmt.Errorf("the name can only have letters, digits, spaces and - _ . : ( ) / #")
	}
	trig := strings.TrimSpace(trigger)
	if trig == "" {
		trig = "none"
	}
	if !validLEDTriggerName(trig) {
		return ProbeLEDEdit(), fmt.Errorf("%q is not the name of a trigger", trig)
	}
	// The sysfs must exist: a section pointing at a LED the board does not
	// have is a typo that fails silently at reload.
	if !sysfsLEDExists(sysfs) {
		return ProbeLEDEdit(), fmt.Errorf("there is no LED named %q on this device", sysfs)
	}

	// A name that already has a section falls back to a suffixed one instead
	// of clobbering what is there.
	section := ""
	for _, name := range ledSectionNames("led_" + sanitizeLED(strings.ReplaceAll(sysfs, ":", "_"))) {
		if !uciSectionExists("system." + name) {
			section = name
			break
		}
	}
	if section == "" {
		return ProbeLEDEdit(), fmt.Errorf("no section name is free for led %q", sysfs)
	}

	ops := []executor.Op{
		{Kind: "uci_set", Args: []string{"system." + section, "led"}},
		{Kind: "uci_set", Args: []string{"system." + section + ".name", name}},
		{Kind: "uci_set", Args: []string{"system." + section + ".sysfs", sysfs}},
		{Kind: "uci_set", Args: []string{"system." + section + ".trigger", trig}},
		{Kind: "uci_set", Args: []string{"system." + section + ".default", "1"}},
	}
	if err := saveLEDs(ops); err != nil {
		return ProbeLEDEdit(), err
	}
	return ProbeLEDEdit(), nil
}

// DeleteLED removes a system.led section and reloads. A bare sysfs LED with no
// section (blue:_1 on some boards) has nothing to delete: its existence is
// hardware. Neither has any other section of the system config.
func DeleteLED(section string) (*LEDEditProbe, error) {
	ledsMu.Lock()
	defer ledsMu.Unlock()
	section = strings.TrimSpace(section)
	if section == "" {
		return ProbeLEDEdit(), fmt.Errorf("led section is required")
	}
	if !isLEDSection(section) {
		return ProbeLEDEdit(), fmt.Errorf("%q has no LED configuration to delete", section)
	}
	ops := []executor.Op{
		{Kind: "uci_delete", Args: []string{"system." + section}},
	}
	if err := saveLEDs(ops); err != nil {
		return ProbeLEDEdit(), err
	}
	return ProbeLEDEdit(), nil
}
