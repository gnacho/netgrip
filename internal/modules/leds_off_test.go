package modules

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gnacho/netgrip/internal/executor"
)

// ledsOffUCI has one LED of each kind the switch has to bring back: with both
// options, with neither, and in an anonymous section.
const ledsOffUCI = `system.@system[0]=system
system.led_wan=led
system.led_wan.name='WAN'
system.led_wan.sysfs='green:wan'
system.led_wan.trigger='netdev'
system.led_wan.default='1'
system.led_wan.dev='wan'
system.led_wan.mode='link tx rx'
system.led_plain=led
system.led_plain.sysfs='green:plain'
system.@led[2]=led
system.@led[2].sysfs='green:wps'
system.@led[2].trigger='timer'
system.@led[2].delayon='500'`

// newLEDSwitchRouter is newLEDRouter with a uci that keeps what is written to
// it, and one LED (mt76-phy0) that has no section.
func newLEDSwitchRouter(t *testing.T) *ledRouter {
	t.Helper()
	r := newLEDRouter(t, ledsOffUCI, "green:wan", "green:plain", "green:wps", "mt76-phy0")
	for file, data := range map[string]string{
		"trigger":    "none timer [phy0tpt] netdev\n",
		"brightness": "0\n",
	} {
		if err := os.WriteFile(filepath.Join(ledSysfsDir, "mt76-phy0", file), []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	old := ledsOffPath
	ledsOffPath = filepath.Join(t.TempDir(), "netgrip", "leds-off.json")
	t.Cleanup(func() { ledsOffPath = old })

	record := execOps
	execOps = func(ops, rollback []executor.Op) error {
		for _, op := range ops {
			if err := executor.Validate(op); err != nil {
				t.Errorf("executor refuses %+v: %v", op, err)
			}
		}
		if err := record(ops, rollback); err != nil {
			return err
		}
		lines := strings.Split(r.show, "\n")
		for _, op := range ops {
			if op.Kind != "uci_set" && op.Kind != "uci_delete" {
				continue
			}
			key := op.Args[0]
			i := slices.IndexFunc(lines, func(l string) bool { return strings.HasPrefix(l, key+"=") })
			if op.Kind == "uci_delete" {
				lines = slices.DeleteFunc(lines, func(l string) bool {
					return strings.HasPrefix(l, key+"=") || strings.HasPrefix(l, key+".")
				})
				continue
			}
			line := key + "='" + op.Args[1] + "'"
			if strings.Count(key, ".") == 1 {
				line = key + "=" + op.Args[1]
			}
			if i >= 0 {
				lines[i] = line
			} else {
				lines = append(lines, line)
			}
		}
		r.show = strings.Join(lines, "\n")
		return nil
	}
	return r
}

func pressLEDSwitch(t *testing.T, off bool) *LEDEditProbe {
	t.Helper()
	p, rolledBack, err := SetLEDs(nil, &off)
	if err != nil || rolledBack {
		t.Fatalf("off=%v: err=%v rolledBack=%v", off, err, rolledBack)
	}
	if p.AllOff != off || ProbeLEDs().AllOff != off {
		t.Errorf("off=%v answered all_off=%v, the inventory says %v", off, p.AllOff, ProbeLEDs().AllOff)
	}
	return p
}

// sortedUCI drops the order of the lines: an option that comes back is
// written at the end.
func sortedUCI(show string) string {
	lines := strings.Split(show, "\n")
	slices.Sort(lines)
	return strings.Join(lines, "\n")
}

// bareLED is the section a LED without one ends up with.
const bareLED = "\nsystem.netgrip_led_mt76_phy0=led\nsystem.netgrip_led_mt76_phy0.sysfs='mt76-phy0'\n" +
	"system.netgrip_led_mt76_phy0.name='mt76-phy0'\nsystem.netgrip_led_mt76_phy0.trigger='phy0tpt'\n" +
	"system.netgrip_led_mt76_phy0.default='0'"

// Off leaves every LED with no trigger, or a netdev one would light up again
// by itself, and on puts back what each one had, pressed once or twice
// (#1764).
func TestLEDSwitchPutsBackWhatEachLEDHad(t *testing.T) {
	for _, presses := range []int{1, 2} {
		r := newLEDSwitchRouter(t)
		for range presses {
			pressLEDSwitch(t, true)
			for _, section := range []string{"led_wan", "led_plain", "@led[2]", "netgrip_led_mt76_phy0"} {
				for opt, want := range map[string]string{"trigger": "none", "default": "0"} {
					if got := uciGet("system." + section + "." + opt); got != want {
						t.Errorf("off: %s.%s = %q, want %q", section, opt, got, want)
					}
				}
			}
		}
		pressLEDSwitch(t, false)
		if got, want := sortedUCI(r.show), sortedUCI(ledsOffUCI+bareLED); got != want {
			t.Errorf("after %d off and one on:\n%s\nwant:\n%s", presses, got, want)
		}
		if _, err := os.Stat(ledsOffPath); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("the saved state must be gone: %v", err)
		}
	}
}

// A light that was given something to do while the rest are off keeps it.
func TestLEDSwitchKeepsEditsMadeWhileOff(t *testing.T) {
	newLEDSwitchRouter(t)
	pressLEDSwitch(t, true)
	trig, def := "heartbeat", "1"
	p, _, err := SetLEDs([]LEDPatch{{Section: "led_wan", Trigger: &trig, Default: &def}}, nil)
	if err != nil || !p.AllOff {
		t.Fatalf("err=%v all_off=%v", err, p.AllOff)
	}
	// Off again takes the newer setting for this one and only this one.
	pressLEDSwitch(t, true)
	if got := uciGet("system.led_wan.trigger"); got != "none" {
		t.Errorf("led_wan trigger = %q after off again, want none", got)
	}
	pressLEDSwitch(t, false)
	if got := uciGet("system.led_wan.trigger"); got != "heartbeat" {
		t.Errorf("led_wan trigger = %q, want the one set while off", got)
	}
	if got := uciGet("system.@led[2].trigger"); got != "timer" {
		t.Errorf("@led[2] trigger = %q, want timer", got)
	}

	pressLEDSwitch(t, true)
	trig = "timer"
	if _, _, err := SetLEDs([]LEDPatch{{Section: "led_wan", Trigger: &trig}}, nil); err != nil {
		t.Fatal(err)
	}
	pressLEDSwitch(t, false)
	if got := uciGet("system.led_wan.trigger"); got != "timer" {
		t.Errorf("led_wan trigger = %q after on, want the one set while off", got)
	}
}

// A card saved while the lights are off sends the trigger it shows, none. The
// LED still reads as off, so on brings its trigger back, and a netdev one is
// dark without its port.
func TestLEDSwitchKeepsThePortOfALEDSavedWhileOff(t *testing.T) {
	for _, triggers := range [][]string{{"none"}, {"heartbeat", "none"}} {
		r := newLEDSwitchRouter(t)
		pressLEDSwitch(t, true)
		for _, trig := range triggers {
			def := "0"
			if _, _, err := SetLEDs([]LEDPatch{{Section: "led_wan", Trigger: &trig, Default: &def}}, nil); err != nil {
				t.Fatal(err)
			}
		}
		pressLEDSwitch(t, false)
		if got, want := sortedUCI(r.show), sortedUCI(ledsOffUCI+bareLED); got != want {
			t.Errorf("saved %v while off:\n%s\nwant:\n%s", triggers, got, want)
		}
	}
}

// A LED with no section can be called like the section of another one, which
// has to keep pointing at its own LED.
func TestLEDSwitchLeavesASectionWithTheNameOfAnotherLED(t *testing.T) {
	r := newLEDSwitchRouter(t)
	r.show = strings.ReplaceAll(ledsOffUCI, "led_plain", "power")
	want := r.show + bareLED + strings.ReplaceAll("\nsystem.S=led\nsystem.S.sysfs='power'\nsystem.S.name='power'\n"+
		"system.S.trigger='none'\nsystem.S.default='0'", "S", "netgrip_led_power")
	InvalidateKey("ucishow|system")
	if err := os.Mkdir(filepath.Join(ledSysfsDir, "power"), 0o755); err != nil {
		t.Fatal(err)
	}
	pressLEDSwitch(t, true)
	pressLEDSwitch(t, false)
	if got := sortedUCI(r.show); got != sortedUCI(want) {
		t.Errorf("after off and on:\n%s\nwant:\n%s", got, sortedUCI(want))
	}
}

// Anonymous sections are numbered, so deleting one renames the next. The LED
// is what the saved values belong to.
func TestLEDSwitchFollowsTheLEDNotTheSection(t *testing.T) {
	r := newLEDSwitchRouter(t)
	pressLEDSwitch(t, true)
	if _, err := DeleteLED("led_plain"); err != nil {
		t.Fatal(err)
	}
	r.show = strings.ReplaceAll(r.show, "@led[2]", "@led[1]")
	InvalidateKey("ucishow|system")
	pressLEDSwitch(t, false)
	if got := uciGet("system.@led[1].trigger"); got != "timer" {
		t.Errorf("trigger = %q, want timer", got)
	}
	if uciSectionExists("system.led_plain") || uciSectionExists("system.@led[2]") {
		t.Errorf("a section that was deleted came back:\n%s", r.show)
	}
}

// A batch that fails leaves the lights and the saved state as they were, in
// both directions.
func TestLEDSwitchFailedBatchKeepsTheState(t *testing.T) {
	r := newLEDSwitchRouter(t)
	for _, off := range []bool{true, false} {
		r.batchErr = errors.New("uci: Invalid argument")
		p, rolledBack, err := SetLEDs(nil, &off)
		if !errors.Is(err, r.batchErr) || !rolledBack || p.AllOff == off {
			t.Errorf("off=%v: err=%v rolledBack=%v all_off=%v", off, err, rolledBack, p.AllOff)
		}
		r.batchErr = nil
		pressLEDSwitch(t, off)
	}
}

// What cannot be done is said, and nothing is written.
func TestLEDSwitchRefusals(t *testing.T) {
	on, off, def := false, true, "1"
	r := newLEDSwitchRouter(t)
	if _, _, err := SetLEDs(nil, &on); err == nil {
		t.Error("on with nothing saved answered as applied")
	}
	if _, _, err := SetLEDs([]LEDPatch{{Section: "led_wan", Default: &def}}, &off); err == nil {
		t.Error("the switch and a patch in one request were accepted")
	}
	// The state reads as not there and cannot be saved: the lights stay on.
	dangling := filepath.Join(t.TempDir(), "netgrip")
	if err := os.Symlink(filepath.Join(t.TempDir(), "gone"), dangling); err != nil {
		t.Fatal(err)
	}
	ledsOffPath = filepath.Join(dangling, "leds-off.json")
	if _, _, err := SetLEDs(nil, &off); err == nil {
		t.Error("off went ahead without saving what to put back")
	}
	if len(r.ops) != 0 {
		t.Errorf("wrote %+v", r.ops)
	}
}

// A saved state that cannot be read must not leave the switch stuck.
func TestLEDSwitchGetsPastADamagedState(t *testing.T) {
	r := newLEDSwitchRouter(t)
	if err := os.MkdirAll(filepath.Dir(ledsOffPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ledsOffPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	on := false
	if p, _, err := SetLEDs(nil, &on); err == nil || p.AllOff {
		t.Errorf("err=%v all_off=%v, want an error once and the switch free", err, p.AllOff)
	}
	if len(r.ops) != 0 {
		t.Errorf("wrote %+v", r.ops)
	}
	pressLEDSwitch(t, true)
}

// The triggers and the ports are read from sysfs, with no program to run: the
// fixture leaves PATH empty.
func TestProbeLEDEditReadsSysfsDirectly(t *testing.T) {
	newLEDSwitchRouter(t)
	old := sysClassNet
	sysClassNet = t.TempDir()
	t.Cleanup(func() { sysClassNet = old })
	for _, dev := range []string{"lan1", "lo", "wan"} {
		if err := os.Mkdir(filepath.Join(sysClassNet, dev), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	p := ProbeLEDEdit()
	if got := strings.Join(p.Triggers["mt76-phy0"], " "); got != "none timer phy0tpt netdev" {
		t.Errorf("triggers = %q", got)
	}
	if got := strings.Join(p.Devices, " "); got != "lan1 wan" {
		t.Errorf("devices = %q", got)
	}
	if last := p.LEDs[len(p.LEDs)-1]; last.Sysfs != "mt76-phy0" {
		t.Errorf("the LED with no section is missing: %+v", p.LEDs)
	}
}
