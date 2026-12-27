package modules

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/gnacho/netgrip/internal/executor"
)

// The one switch for every light (#1764). Off saves the trigger and the
// default of each LED and then writes none and 0 to all of them: with its
// trigger left in place a netdev or timer LED lights up again by itself. On
// puts the saved values back and removes the file, so the file being there is
// what says the lights are off.

// ledsOffPath is a var so tests can move it.
var ledsOffPath = "/etc/netgrip/leds-off.json"

// ledsMu keeps two requests from saving and writing the LEDs at once.
var ledsMu sync.Mutex

// savedLED is what a LED had before the switch. A nil value is an option the
// section did not have.
type savedLED struct {
	Section string  `json:"section"`
	Sysfs   string  `json:"sysfs"`
	Trigger *string `json:"trigger"`
	Default *string `json:"default"`
}

// isOff reports whether the values are the ones the switch writes. A section
// that reads otherwise was edited after it, and that edit is the newer word.
func (l savedLED) isOff() bool {
	return l.Trigger != nil && *l.Trigger == "none" && l.Default != nil && *l.Default == "0"
}

type ledsOffState struct {
	LEDs []savedLED `json:"leds"`
}

// ledsAllOff reports whether the lights were turned off with the switch.
func ledsAllOff() bool {
	_, err := os.Stat(ledsOffPath)
	return err == nil
}

// switchLEDs turns every light off, or back to what it was. The bool reports
// a batch that was undone.
func switchLEDs(off bool) (bool, error) {
	InvalidateKey("ucishow|system")
	show, ok := uciShowCached("system")
	if !ok {
		return false, fmt.Errorf("the system configuration could not be read")
	}
	leds := sectionLEDs(show)
	if !off {
		return turnLEDsOn(leds)
	}
	return turnLEDsOff(leds)
}

func turnLEDsOff(leds []savedLED) (bool, error) {
	var before ledsOffState
	if err := readJSONFile(ledsOffPath, &before); err != nil {
		return false, fmt.Errorf("reading what each light had: %w", err)
	}
	wasOff := ledsAllOff()

	var ops []executor.Op
	var state ledsOffState
	for _, l := range leds {
		// Off twice must not save the off values over the real ones.
		if i := findSavedLED(before.LEDs, l); i >= 0 && l.isOff() {
			saved := before.LEDs[i]
			saved.Section = l.Section
			state.LEDs = append(state.LEDs, saved)
			continue
		}
		state.LEDs = append(state.LEDs, l)
		if !l.isOff() {
			ops = append(ops, ledOffOps(l.Section)...)
		}
	}
	// A LED with no section gets one, or it would stay lit. It keeps that
	// section when the lights come back: the led service restores such a LED
	// by writing its brightness, and writing 0 drops the trigger.
	creating := map[string]string{}
	for _, name := range sysfsLEDsMissing(sectionSet()) {
		// Not resolveLEDSection: a section of another LED may be called
		// like this one.
		section, _, err := bareLEDSection(name, creating)
		if err != nil {
			return false, err
		}
		creating[section] = name
		l := sysfsLEDState(name)
		l.Section = section
		state.LEDs = append(state.LEDs, l)
		ops = append(ops,
			executor.Op{Kind: "uci_set", Args: []string{"system." + section, "led"}},
			executor.Op{Kind: "uci_set", Args: []string{"system." + section + ".name", name}},
			executor.Op{Kind: "uci_set", Args: []string{"system." + section + ".sysfs", name}},
		)
		ops = append(ops, ledOffOps(section)...)
	}
	if len(state.LEDs) == 0 {
		return false, fmt.Errorf("this device has no lights to turn off")
	}

	// Saved first: with the lights already off there would be nothing left
	// to save.
	if err := writeStateFile(ledsOffPath, false, state); err != nil {
		return false, fmt.Errorf("saving what each light had: %w", err)
	}
	if len(ops) == 0 {
		return false, nil
	}
	if err := saveLEDs(ops); err != nil {
		if undoErr := writeStateFile(ledsOffPath, !wasOff, before); undoErr != nil {
			log.Printf("leds: putting the saved state back: %v", undoErr)
		}
		return true, err
	}
	return false, nil
}

func turnLEDsOn(leds []savedLED) (bool, error) {
	if !ledsAllOff() {
		return false, fmt.Errorf("the lights were not turned off with this switch, so there is nothing to put back: set each one on its own")
	}
	var state ledsOffState
	if err := readJSONFile(ledsOffPath, &state); err != nil {
		// Kept, it would answer the same forever.
		return false, errors.Join(
			fmt.Errorf("what each light had could not be read, set each one on its own: %w", err),
			os.Remove(ledsOffPath))
	}
	var ops []executor.Op
	for _, l := range leds {
		i := findSavedLED(state.LEDs, l)
		if i < 0 || !l.isOff() || state.LEDs[i].isOff() {
			continue
		}
		ops = append(ops,
			ledOptionOp(l.Section, "trigger", state.LEDs[i].Trigger),
			ledOptionOp(l.Section, "default", state.LEDs[i].Default),
		)
	}
	if len(ops) > 0 {
		if err := saveLEDs(ops); err != nil {
			return true, err
		}
	}
	return false, os.Remove(ledsOffPath)
}

func ledOffOps(section string) []executor.Op {
	none, zero := "none", "0"
	return []executor.Op{ledOptionOp(section, "trigger", &none), ledOptionOp(section, "default", &zero)}
}

func ledOptionOp(section, option string, value *string) executor.Op {
	key := "system." + section + "." + option
	if value == nil {
		return executor.Op{Kind: "uci_delete", Args: []string{key}}
	}
	return executor.Op{Kind: "uci_set", Args: []string{key, *value}}
}

// findSavedLED returns the entry of l, or -1. Anonymous sections are numbered
// and move when one before them is deleted, so a LED that is not under its old
// section is looked up by its sysfs name.
func findSavedLED(saved []savedLED, l savedLED) int {
	bySysfs := -1
	for i, s := range saved {
		if s.Sysfs != l.Sysfs {
			continue
		}
		if s.Section == l.Section {
			return i
		}
		if bySysfs < 0 {
			bySysfs = i
		}
	}
	return bySysfs
}

// sectionLEDs reads the LEDs of `uci show system`, telling an option that is
// not there from one with the value the led service falls back to.
func sectionLEDs(show string) []savedLED {
	options := map[string]string{}
	for _, line := range strings.Split(show, "\n") {
		if key, val, ok := strings.Cut(strings.TrimSpace(line), "="); ok {
			options[key] = strings.Trim(val, "'")
		}
	}
	option := func(section, name string) *string {
		if v, ok := options["system."+section+"."+name]; ok {
			return &v
		}
		return nil
	}
	var out []savedLED
	for _, l := range parseSystemLEDs(show) {
		out = append(out, savedLED{
			Section: l.Section,
			Sysfs:   l.Sysfs,
			Trigger: option(l.Section, "trigger"),
			Default: option(l.Section, "default"),
		})
	}
	return out
}

// sysfsLEDState is what a LED with no section is doing right now.
func sysfsLEDState(name string) savedLED {
	trigger, def := "none", "0"
	for _, t := range strings.Fields(readLEDFile(name, "trigger")) {
		if strings.HasPrefix(t, "[") {
			trigger = strings.Trim(t, "[]")
		}
	}
	if n, err := strconv.Atoi(strings.TrimSpace(readLEDFile(name, "brightness"))); err == nil && n > 0 {
		def = "1"
	}
	return savedLED{Sysfs: name, Trigger: &trigger, Default: &def}
}

// readLEDFile reads one attribute of a LED, "" when it cannot be read.
func readLEDFile(sysfs, attr string) string {
	if !validLEDName(sysfs) {
		return ""
	}
	data, err := os.ReadFile(filepath.Join(ledSysfsDir, sysfs, attr))
	if err != nil {
		return ""
	}
	return string(data)
}
