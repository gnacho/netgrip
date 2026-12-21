package modules

import (
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// Thermal and fan state (#1138). Travel routers like the Beryl 7 have a
// small fan exposed as a hwmon PWM device; the panel showed a single CPU
// temperature from cpuTemp() and nothing else.
//
// Everything here is read-only and generic: whatever /sys/class/thermal and
// /sys/class/hwmon expose. Writers (fan curve, pwm1) come next and will only
// touch files this probe has already found.
var (
	sysThermalRoot = "/sys/class/thermal"
	sysHwmonRoot   = "/sys/class/hwmon"
)

// ThermalTrip is one trip point of a zone.
type ThermalTrip struct {
	Type  string  `json:"type,omitempty"`
	TempC float64 `json:"temp_c"`
}

// ThermalZone is one /sys/class/thermal/thermal_zoneN.
type ThermalZone struct {
	Name  string        `json:"name"`
	TempC float64       `json:"temp_c"`
	Trips []ThermalTrip `json:"trips,omitempty"`
}

// HwmonTemp is one tempN_input of a chip, with its label when the driver
// provides one (the labels are what tell "SoC" from "Wi-Fi").
type HwmonTemp struct {
	Label string  `json:"label,omitempty"`
	TempC float64 `json:"temp_c"`
	CritC float64 `json:"crit_c,omitempty"`
	MaxC  float64 `json:"max_c,omitempty"`
}

// Fan states. A fan that is not turning is only news when something is
// telling it to turn, which is the difference between a quiet router and a
// seized bearing (#1439).
const (
	// FanStateOK is turning.
	FanStateOK = "ok"
	// FanStateStopped is not turning and not being asked to: the normal
	// state of a router that is cool enough.
	FanStateStopped = "stopped"
	// FanStateStuck is not turning while the duty says it should be. A
	// seized, blocked or unplugged fan reads exactly like this.
	FanStateStuck = "stuck"
	// FanStateFault is the driver's own fan1_fault or fan1_alarm.
	FanStateFault = "fault"
)

// HwmonFan is the fan a chip controls. RPM is nil when the driver does not
// report it, which is different from zero.
type HwmonFan struct {
	RPM *int `json:"rpm,omitempty"`
	// PWM is the raw duty (0..Max) and Enable is pwm1_enable: 0 full speed /
	// no control, 1 manual, 2+ automatic, per the hwmon sysfs interface.
	PWM       *int   `json:"pwm,omitempty"`
	PWMMax    int    `json:"pwm_max,omitempty"`
	Enable    *int   `json:"enable,omitempty"`
	EnableDoc string `json:"enable_doc,omitempty"`
	// Fault and Alarm are the driver's own verdict (fan1_fault, fan1_alarm),
	// nil when it does not publish one. They are kept separate from State so
	// the panel can say who is complaining.
	Fault *bool `json:"fault,omitempty"`
	Alarm *bool `json:"alarm,omitempty"`
	// State is the reading turned into something a person can act on, empty
	// when there is no tachometer and no verdict to go on.
	State string `json:"state,omitempty"`
}

// fanState judges a fan from what the chip publishes.
//
// Without a tachometer nothing can be judged from RPM, and saying "ok"
// because a PWM was written would be inventing good news. The driver's own
// fault bit still counts in that case.
//
// A fan reading zero is only stuck when something is asking it to turn: a
// non-zero duty, or pwm1_enable at 0, which per the hwmon interface means the
// chip is not regulating and the fan should be running flat out. Zero duty and
// zero RPM is a cool router, not a broken one, and reporting it as a fault
// would train the operator to ignore the warning that matters.
func fanState(f *HwmonFan) string {
	if f == nil {
		return ""
	}
	if (f.Fault != nil && *f.Fault) || (f.Alarm != nil && *f.Alarm) {
		return FanStateFault
	}
	if f.RPM == nil {
		return ""
	}
	if *f.RPM > 0 {
		return FanStateOK
	}
	driven := (f.PWM != nil && *f.PWM > 0) || (f.Enable != nil && *f.Enable == 0)
	if driven {
		return FanStateStuck
	}
	return FanStateStopped
}

// HwmonChip is one /sys/class/hwmon/hwmonN.
type HwmonChip struct {
	Name  string      `json:"name"`
	Path  string      `json:"path"`
	Temps []HwmonTemp `json:"temps,omitempty"`
	Fan   *HwmonFan   `json:"fan,omitempty"`
}

// CoolingDevice is one /sys/class/thermal/cooling_deviceN (the kernel's own
// states, which is what "current cooling level" means on the issue).
type CoolingDevice struct {
	Name     string `json:"name"`
	State    int    `json:"state"`
	MaxState int    `json:"max_state"`
}

// ThermalProbe is the page's data.
type ThermalProbe struct {
	Zones   []ThermalZone   `json:"zones"`
	Chips   []HwmonChip     `json:"chips"`
	Cooling []CoolingDevice `json:"cooling"`
}

// readIntField reads an integer file, reporting whether it was there and
// parsed: zero is a valid reading (a fan stopped, a PWM at 0).
func readIntField(path string) (int, bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0, false
	}
	v, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil {
		return 0, false
	}
	return v, true
}

// millideg converts a hwmon millidegree field to Celsius, ignoring absent
// or nonsensical values. Two of them are real: 0 when the sensor is asleep,
// and -273150 (-273.15 °C) which the kernel uses as "no threshold set" - it
// showed up as a trip point at -274 °C on a real machine.
func millideg(path string) (float64, bool) {
	v, ok := readIntField(path)
	if !ok || v == 0 {
		return 0, false
	}
	if v < -50000 || v > 200000 {
		return 0, false
	}
	return float64(v) / 1000, true
}

// parseThermalZone reads one thermal zone directory.
func parseThermalZone(dir string) (ThermalZone, bool) {
	temp, ok := millideg(filepath.Join(dir, "temp"))
	if !ok {
		return ThermalZone{}, false
	}
	zone := ThermalZone{Name: readString(filepath.Join(dir, "type")), TempC: temp}
	if zone.Name == "" {
		zone.Name = filepath.Base(dir)
	}
	trips, _ := filepath.Glob(filepath.Join(dir, "trip_point_*_type"))
	for _, typePath := range trips {
		idx := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(typePath), "trip_point_"), "_type")
		tripTemp, ok := millideg(filepath.Join(dir, "trip_point_"+idx+"_temp"))
		if !ok {
			continue
		}
		zone.Trips = append(zone.Trips, ThermalTrip{
			Type:  readString(typePath),
			TempC: tripTemp,
		})
	}
	sort.Slice(zone.Trips, func(i, j int) bool { return zone.Trips[i].TempC < zone.Trips[j].TempC })
	return zone, true
}

// parseHwmon reads one hwmon directory: every temp*_input, and the fan when
// there is one.
func parseHwmon(dir string) (HwmonChip, bool) {
	chip := HwmonChip{Name: readString(filepath.Join(dir, "name")), Path: dir}
	if chip.Name == "" {
		chip.Name = filepath.Base(dir)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return HwmonChip{}, false
	}
	for _, entry := range entries {
		name := entry.Name()
		switch {
		case strings.HasPrefix(name, "temp") && strings.HasSuffix(name, "_input"):
			temp, ok := millideg(filepath.Join(dir, name))
			if !ok {
				continue
			}
			idx := strings.TrimSuffix(strings.TrimPrefix(name, "temp"), "_input")
			t := HwmonTemp{
				Label: readString(filepath.Join(dir, "temp"+idx+"_label")),
				TempC: temp,
			}
			if v, ok := millideg(filepath.Join(dir, "temp"+idx+"_crit")); ok {
				t.CritC = v
			}
			if v, ok := millideg(filepath.Join(dir, "temp"+idx+"_max")); ok {
				t.MaxC = v
			}
			chip.Temps = append(chip.Temps, t)
		case name == "fan1_input":
			if v, ok := readIntField(filepath.Join(dir, name)); ok {
				chip.Fan = &HwmonFan{RPM: &v}
			}
		}
	}
	if chip.Fan == nil {
		// A chip can expose a PWM without a tachometer.
		if _, err := os.Stat(filepath.Join(dir, "pwm1")); err == nil {
			chip.Fan = &HwmonFan{}
		}
	}
	if chip.Fan != nil {
		if v, ok := readIntField(filepath.Join(dir, "pwm1")); ok {
			chip.Fan.PWM = &v
		}
		if v, ok := readIntField(filepath.Join(dir, "pwm1_max")); ok {
			chip.Fan.PWMMax = v
		}
		if chip.Fan.PWMMax == 0 {
			chip.Fan.PWMMax = 255
		}
		if v, ok := readIntField(filepath.Join(dir, "pwm1_enable")); ok {
			chip.Fan.Enable = &v
			chip.Fan.EnableDoc = pwmEnableDoc(v)
		}
		// The driver's own verdict, when it has one. Both are standard hwmon
		// fields and both are optional: emc2305 publishes fan1_fault and no
		// alarm, other drivers do the opposite.
		if v, ok := readIntField(filepath.Join(dir, "fan1_fault")); ok {
			b := v != 0
			chip.Fan.Fault = &b
		}
		if v, ok := readIntField(filepath.Join(dir, "fan1_alarm")); ok {
			b := v != 0
			chip.Fan.Alarm = &b
		}
		chip.Fan.State = fanState(chip.Fan)
	}
	sort.Slice(chip.Temps, func(i, j int) bool { return chip.Temps[i].Label < chip.Temps[j].Label })
	return chip, len(chip.Temps) > 0 || chip.Fan != nil
}

// pwmEnableDoc spells the hwmon pwm1_enable values, which are the same for
// every driver that follows the interface.
func pwmEnableDoc(v int) string {
	switch v {
	case 0:
		return "no control (full speed)"
	case 1:
		return "manual (pwm1)"
	case 2:
		return "automatic"
	default:
		return "driver-specific"
	}
}

// parseCoolingDevice reads one cooling device directory.
func parseCoolingDevice(dir string) (CoolingDevice, bool) {
	state, ok := readIntField(filepath.Join(dir, "cur_state"))
	if !ok {
		return CoolingDevice{}, false
	}
	dev := CoolingDevice{Name: readString(filepath.Join(dir, "type")), State: state}
	if v, ok := readIntField(filepath.Join(dir, "max_state")); ok {
		dev.MaxState = v
	}
	if dev.Name == "" {
		dev.Name = filepath.Base(dir)
	}
	return dev, true
}

// probeThermalFrom reads a sysfs tree rooted at thermalRoot/hwmonRoot, so a
// test builds one fixture and the production call passes the real paths.
func probeThermalFrom(thermalRoot, hwmonRoot string) ThermalProbe {
	probe := ThermalProbe{Zones: []ThermalZone{}, Chips: []HwmonChip{}, Cooling: []CoolingDevice{}}
	if dirs, err := filepath.Glob(filepath.Join(thermalRoot, "thermal_zone*")); err == nil {
		sort.Strings(dirs)
		for _, dir := range dirs {
			if zone, ok := parseThermalZone(dir); ok {
				probe.Zones = append(probe.Zones, zone)
			}
		}
	}
	if dirs, err := filepath.Glob(filepath.Join(thermalRoot, "cooling_device*")); err == nil {
		sort.Strings(dirs)
		for _, dir := range dirs {
			if dev, ok := parseCoolingDevice(dir); ok {
				probe.Cooling = append(probe.Cooling, dev)
			}
		}
	}
	if dirs, err := filepath.Glob(filepath.Join(hwmonRoot, "hwmon*")); err == nil {
		sort.Strings(dirs)
		for _, dir := range dirs {
			if chip, ok := parseHwmon(dir); ok {
				probe.Chips = append(probe.Chips, chip)
			}
		}
	}
	return probe
}

// ProbeThermal reads the live state.
func ProbeThermal() ThermalProbe {
	return probeThermalFrom(sysThermalRoot, sysHwmonRoot)
}

// FanAlert is the only fan detail the system card carries: a fan in trouble.
// RPM and duty already live on the thermal page, and repeating them on the
// overview would put the same number in two places that refresh apart, so this
// exists purely to say "go look", and only when there is something to look at.
type FanAlert struct {
	Chip  string `json:"chip"`
	State string `json:"state"`
	// RPM and PWMPct are the evidence behind the verdict, so the warning can
	// say "duty 70% and not turning" instead of asking for blind trust.
	RPM    *int `json:"rpm,omitempty"`
	PWMPct *int `json:"pwm_pct,omitempty"`
}

// fanAlertFrom scans hwmon for a fan that is stuck or faulty.
//
// It reads the four fan fields rather than calling parseHwmon, which would
// also read every temperature of every chip: this runs on the CPU poll, every
// five seconds, and the panel has already paid once for computing something
// nobody asked for (#1434). A healthy fan, a stopped one and a board without
// any fan all return nil, which is what keeps the card unchanged on the
// overwhelming majority of devices.
func fanAlertFrom(root string) *FanAlert {
	dirs, _ := filepath.Glob(filepath.Join(root, "hwmon*"))
	for _, dir := range dirs {
		rpm, ok := readIntField(filepath.Join(dir, "fan1_input"))
		fan := &HwmonFan{}
		if ok {
			fan.RPM = &rpm
		} else if _, hasPWM := readIntField(filepath.Join(dir, "pwm1")); !hasPWM {
			continue
		}
		if v, ok := readIntField(filepath.Join(dir, "pwm1")); ok {
			fan.PWM = &v
		}
		if v, ok := readIntField(filepath.Join(dir, "pwm1_enable")); ok {
			fan.Enable = &v
		}
		if v, ok := readIntField(filepath.Join(dir, "fan1_fault")); ok {
			b := v != 0
			fan.Fault = &b
		}
		if v, ok := readIntField(filepath.Join(dir, "fan1_alarm")); ok {
			b := v != 0
			fan.Alarm = &b
		}
		state := fanState(fan)
		if state != FanStateStuck && state != FanStateFault {
			continue
		}
		name := readString(filepath.Join(dir, "name"))
		if name == "" {
			name = filepath.Base(dir)
		}
		alert := &FanAlert{Chip: name, State: state, RPM: fan.RPM}
		if fan.PWM != nil {
			pct := (*fan.PWM * 100) / 255
			alert.PWMPct = &pct
		}
		return alert
	}
	return nil
}

// fanAlert reads the live state.
func fanAlert() *FanAlert { return fanAlertFrom(sysHwmonRoot) }
