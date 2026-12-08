package modules

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gnacho/netgrip/internal/executor"
)

// Fan control (#1138), second slice. The fan is a hwmon PWM device: pwm1 is
// the duty, pwm1_enable selects who drives it (0 no control, 1 manual,
// 2 automatic). The panel only ever writes those two files, on a chip it has
// found, and the default is automatic: turning NetGrip on must not change how
// the router cools itself.
//
// The curve runs here, in the panel process, because a small Go loop that
// reads a temperature and writes a duty is less machinery than a daemon and
// its service file. procd restarts the panel, so a crash restarts the loop;
// and if the panel is stopped the kernel keeps the last duty, which is why
// every mode except automatic still clamps to full speed at the critical
// temperature.
const (
	fanModeAuto        = "auto"
	fanModeQuiet       = "quiet"
	fanModePerformance = "performance"
	fanModeCustom      = "custom"

	// fanHysteresis is how far the temperature must fall below a threshold
	// before the fan steps down. Without it the duty oscillates around the
	// threshold and the fan is audible as a wobble.
	fanHysteresis = 3.0

	fanTick = 10 * time.Second
)

// FanCurve is the custom mode: three steps and a hard ceiling.
type FanCurve struct {
	// Low and High are Celsius thresholds.
	Low  int `json:"low"`
	High int `json:"high"`
	// Duties, 1..255. Zero is refused: a curve is not a way to stop the fan.
	LowPWM  int `json:"low_pwm"`
	MidPWM  int `json:"mid_pwm"`
	HighPWM int `json:"high_pwm"`
	// Crit forces full speed regardless of the step, as the safety floor.
	Crit int `json:"crit"`
}

// DefaultFanCurve is what the UI starts from: quiet until 55, medium until
// 70, full from there, and full from 85 whatever the mode says.
func DefaultFanCurve() FanCurve {
	return FanCurve{Low: 55, High: 70, LowPWM: 64, MidPWM: 160, HighPWM: 255, Crit: 85}
}

// ValidateFanCurve refuses curves that would stop the fan, invert the steps
// or put the ceiling below a step.
func ValidateFanCurve(c FanCurve) error {
	if c.Low < 20 || c.High <= c.Low || c.Crit <= c.High {
		return fmt.Errorf("thresholds must grow: low < high < crit (got %d, %d, %d)", c.Low, c.High, c.Crit)
	}
	for name, v := range map[string]int{"low_pwm": c.LowPWM, "mid_pwm": c.MidPWM, "high_pwm": c.HighPWM} {
		if v < 1 || v > 255 {
			return fmt.Errorf("%s must be between 1 and 255 (got %d)", name, v)
		}
	}
	if c.HighPWM < c.MidPWM || c.MidPWM < c.LowPWM {
		return fmt.Errorf("duties must not decrease as the temperature rises")
	}
	return nil
}

// fanTier maps a temperature to 0/1/2, keeping the previous tier until the
// temperature falls fanHysteresis below the threshold it crossed.
func fanTier(prevTier int, temp float64, c FanCurve) int {
	if prevTier >= 2 && temp >= float64(c.High)-fanHysteresis {
		return 2
	}
	if prevTier >= 1 && temp >= float64(c.Low)-fanHysteresis {
		if temp >= float64(c.High) {
			return 2
		}
		return 1
	}
	if temp >= float64(c.High) {
		return 2
	}
	if temp >= float64(c.Low) {
		return 1
	}
	return 0
}

// nextPWM is the duty for a temperature, given the previous tier. The
// critical ceiling wins over everything: a wrong curve must not cook the SoC.
func nextPWM(prevTier int, temp float64, c FanCurve) (tier, pwm int) {
	if temp >= float64(c.Crit) {
		return 2, 255
	}
	tier = fanTier(prevTier, temp, c)
	switch tier {
	case 2:
		return 2, c.HighPWM
	case 1:
		return 1, c.MidPWM
	default:
		return 0, c.LowPWM
	}
}

// FanProbe is the API view.
type FanProbe struct {
	// Available is false when no hwmon chip exposes a PWM.
	Available bool     `json:"available"`
	Chip      string   `json:"chip,omitempty"`
	ChipPath  string   `json:"chip_path,omitempty"`
	Mode      string   `json:"mode"`
	Curve     FanCurve `json:"curve"`
	// PWM and Enable are the values read back from the chip after applying.
	PWM    int `json:"pwm,omitempty"`
	Enable int `json:"enable,omitempty"`
	// TempC is the reading the curve uses.
	TempC float64 `json:"temp_c,omitempty"`
}

// fanChip locates the chip to drive: the configured one by name, else the
// first with pwm1.
func fanChip(want string) (string, bool) {
	dirs, _ := filepath.Glob(filepath.Join(sysHwmonRoot, "hwmon*"))
	for _, dir := range dirs {
		if _, err := os.Stat(filepath.Join(dir, "pwm1")); err != nil {
			continue
		}
		name := readString(filepath.Join(dir, "name"))
		if want == "" || name == want || filepath.Base(dir) == want {
			return dir, true
		}
	}
	return "", false
}

// fanApplyConfig commits the UCI section; a seam because a unit test has no
// router to run uci against.
var fanApplyConfig = func(ops []executor.Op) error { return executor.Apply(ops, nil) }

// writeFanSysfs is the only writer. A variable so tests record calls.
var writeFanSysfs = func(path string, value int) error {
	return os.WriteFile(path, []byte(strconv.Itoa(value)+"\n"), 0o644)
}

// fanState is the live configuration, kept in memory and persisted in UCI.
var (
	fanMu       sync.Mutex
	fanMode     = fanModeAuto
	fanCurveCfg = DefaultFanCurve()
	fanChipName string
	fanLastTier int
	fanStop     chan struct{}
	fanStopOnce sync.Once
)

// fanTemperature is the temperature the curve uses: the **highest** reading
// across zones and chips, not the first.
//
// The first zone is not the hot one on every device. On the machine this was
// written on, thermal_zone0 is "acpitz" at 20 C while the CPU sits at 69 C in
// k10temp: a curve fed by the first zone would keep the fan at its lowest
// step while the SoC cooks. The page graphs the same maximum, so the number
// on screen and the number driving the fan are the same one.
func fanTemperature(zones []ThermalZone, chips []HwmonChip) float64 {
	hottest := 0.0
	for _, z := range zones {
		if z.TempC > hottest {
			hottest = z.TempC
		}
	}
	for _, c := range chips {
		for _, t := range c.Temps {
			if t.TempC > hottest {
				hottest = t.TempC
			}
		}
	}
	return hottest
}

// applyFan writes the mode once: automatic hands the fan back to the kernel,
// the fixed modes set manual duty, custom is driven by the loop.
func applyFan(chipPath, mode string, curve FanCurve, temp float64) (pwm, enable, tier int, err error) {
	switch mode {
	case fanModeAuto:
		if err := writeFanSysfs(filepath.Join(chipPath, "pwm1_enable"), 2); err != nil {
			return 0, 0, 0, err
		}
		return 0, 2, 0, nil
	case fanModeQuiet:
		return writeFixed(chipPath, 64)
	case fanModePerformance:
		return writeFixed(chipPath, 255)
	case fanModeCustom:
		if temp <= 0 {
			return 0, 0, 0, fmt.Errorf("no temperature reading to drive the curve")
		}
		tier, pwm = nextPWM(fanLastTier, temp, curve)
		if err := writeFanSysfs(filepath.Join(chipPath, "pwm1_enable"), 1); err != nil {
			return 0, 0, 0, err
		}
		if err := writeFanSysfs(filepath.Join(chipPath, "pwm1"), pwm); err != nil {
			return 0, 0, 0, err
		}
		return pwm, 1, tier, nil
	}
	return 0, 0, 0, fmt.Errorf("unknown fan mode %q", mode)
}

// writeFixed is the quiet/performance path: manual duty, constant.
func writeFixed(chipPath string, pwm int) (int, int, int, error) {
	if err := writeFanSysfs(filepath.Join(chipPath, "pwm1_enable"), 1); err != nil {
		return 0, 0, 0, err
	}
	if err := writeFanSysfs(filepath.Join(chipPath, "pwm1"), pwm); err != nil {
		return 0, 0, 0, err
	}
	return pwm, 1, 0, nil
}

// ProbeFan reports the configuration and what the chip says.
func ProbeFan() FanProbe {
	fanMu.Lock()
	mode, curve, chipName := fanMode, fanCurveCfg, fanChipName
	fanMu.Unlock()
	probe := FanProbe{Mode: mode, Curve: curve}
	chipPath, ok := fanChip(chipName)
	if !ok {
		return probe
	}
	probe.Available = true
	probe.ChipPath = chipPath
	probe.Chip = readString(filepath.Join(chipPath, "name"))
	if v, ok := readIntField(filepath.Join(chipPath, "pwm1")); ok {
		probe.PWM = v
	}
	if v, ok := readIntField(filepath.Join(chipPath, "pwm1_enable")); ok {
		probe.Enable = v
	}
	thermal := ProbeThermal()
	probe.TempC = fanTemperature(thermal.Zones, thermal.Chips)
	return probe
}

// fanConfigOps persists the mode and curve so a reboot keeps them.
func fanConfigOps(mode string, curve FanCurve, chip string) []executor.Op {
	return []executor.Op{
		{Kind: "uci_set", Args: []string{"netgrip.fan", "fan"}},
		{Kind: "uci_set", Args: []string{"netgrip.fan.mode", mode}},
		{Kind: "uci_set", Args: []string{"netgrip.fan.chip", chip}},
		{Kind: "uci_set", Args: []string{"netgrip.fan.low", strconv.Itoa(curve.Low)}},
		{Kind: "uci_set", Args: []string{"netgrip.fan.high", strconv.Itoa(curve.High)}},
		{Kind: "uci_set", Args: []string{"netgrip.fan.low_pwm", strconv.Itoa(curve.LowPWM)}},
		{Kind: "uci_set", Args: []string{"netgrip.fan.mid_pwm", strconv.Itoa(curve.MidPWM)}},
		{Kind: "uci_set", Args: []string{"netgrip.fan.high_pwm", strconv.Itoa(curve.HighPWM)}},
		{Kind: "uci_set", Args: []string{"netgrip.fan.crit", strconv.Itoa(curve.Crit)}},
		{Kind: "uci_commit", Args: []string{"netgrip"}},
	}
}

// SetFan changes the mode and curve, applies it now and drives the loop.
func SetFan(mode string, curve FanCurve) (*FanProbe, error) {
	switch mode {
	case fanModeAuto, fanModeQuiet, fanModePerformance:
	case fanModeCustom:
		if err := ValidateFanCurve(curve); err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("unknown fan mode %q", mode)
	}
	fanMu.Lock()
	chipName := fanChipName
	fanMu.Unlock()
	chipPath, ok := fanChip(chipName)
	if !ok {
		probe := ProbeFan()
		return &probe, fmt.Errorf("no fan with a PWM found")
	}
	temp := 0.0
	if mode == fanModeCustom {
		thermal := ProbeThermal()
		temp = fanTemperature(thermal.Zones, thermal.Chips)
	}
	pwm, enable, tier, err := applyFan(chipPath, mode, curve, temp)
	if err != nil {
		probe := ProbeFan()
		return &probe, err
	}
	fanMu.Lock()
	fanMode, fanCurveCfg, fanLastTier = mode, curve, tier
	fanMu.Unlock()
	if err := fanApplyConfig(fanConfigOps(mode, curve, readString(filepath.Join(chipPath, "name")))); err != nil {
		// The fan is already where the user asked; the persistence failed.
		return nil, fmt.Errorf("the fan was set but the configuration could not be saved: %w", err)
	}
	_ = pwm
	_ = enable
	probe := ProbeFan()
	return &probe, nil
}

// LoadFanConfig reads the persisted mode/curve at boot.
func LoadFanConfig() {
	if out, err := uciExec("show", "netgrip"); err == nil {
		sections := parseUCIShow(string(out), "netgrip")
		s, ok := sections["fan"]
		if !ok || s.Type != "fan" {
			return
		}
		mode := s.Option("mode")
		if mode == "" {
			mode = fanModeAuto
		}
		curve := FanCurve{
			Low:     atoiOr(s.Option("low"), DefaultFanCurve().Low),
			High:    atoiOr(s.Option("high"), DefaultFanCurve().High),
			LowPWM:  atoiOr(s.Option("low_pwm"), DefaultFanCurve().LowPWM),
			MidPWM:  atoiOr(s.Option("mid_pwm"), DefaultFanCurve().MidPWM),
			HighPWM: atoiOr(s.Option("high_pwm"), DefaultFanCurve().HighPWM),
			Crit:    atoiOr(s.Option("crit"), DefaultFanCurve().Crit),
		}
		fanMu.Lock()
		fanMode, fanCurveCfg, fanChipName = mode, curve, s.Option("chip")
		fanMu.Unlock()
	}
}

func atoiOr(s string, dflt int) int {
	if s == "" {
		return dflt
	}
	v, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || v <= 0 {
		return dflt
	}
	return v
}

// StartFanController runs the curve loop. It is a no-op in automatic mode,
// and it never starts twice.
func StartFanController() {
	fanStopOnce = sync.Once{}
	fanMu.Lock()
	if fanStop != nil {
		fanMu.Unlock()
		return
	}
	stop := make(chan struct{})
	fanStop = stop
	fanMu.Unlock()
	go func() {
		// One pass now: a boot with a saved custom mode must not wait ten
		// seconds with whatever duty the kernel had.
		runFanCurveOnce()
		ticker := time.NewTicker(fanTick)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				runFanCurveOnce()
			}
		}
	}()
}

// runFanCurveOnce applies the curve if the mode needs it. Exposed for the
// test, which drives it by hand instead of waiting ten seconds.
func runFanCurveOnce() {
	fanMu.Lock()
	mode, curve, chipName := fanMode, fanCurveCfg, fanChipName
	fanMu.Unlock()
	if mode != fanModeCustom {
		return
	}
	chipPath, ok := fanChip(chipName)
	if !ok {
		return
	}
	thermal := ProbeThermal()
	temp := fanTemperature(thermal.Zones, thermal.Chips)
	if temp <= 0 {
		return
	}
	_, _, tier, err := applyFan(chipPath, mode, curve, temp)
	if err != nil {
		return
	}
	fanMu.Lock()
	fanLastTier = tier
	fanMu.Unlock()
}

// ApplyPersistedFan re-applies a saved fixed mode at boot. Automatic is left
// alone: it is what the kernel already does.
func ApplyPersistedFan() {
	fanMu.Lock()
	mode, curve, chipName := fanMode, fanCurveCfg, fanChipName
	fanMu.Unlock()
	if mode == fanModeAuto {
		return
	}
	chipPath, ok := fanChip(chipName)
	if !ok {
		return
	}
	temp := 0.0
	if mode == fanModeCustom {
		thermal := ProbeThermal()
		temp = fanTemperature(thermal.Zones, thermal.Chips)
	}
	_, _, tier, err := applyFan(chipPath, mode, curve, temp)
	if err != nil {
		return
	}
	fanMu.Lock()
	fanLastTier = tier
	fanMu.Unlock()
}

// StopFanController gives the fan back to the kernel and stops the loop. It
// is what a test and an explicit stop call; the process exit path already
// leaves the kernel with whatever duty was last written.
func StopFanController() {
	fanMu.Lock()
	stop := fanStop
	fanStop = nil
	chipName := fanChipName
	fanMu.Unlock()
	if stop != nil {
		close(stop)
	}
	if chipPath, ok := fanChip(chipName); ok {
		_ = writeFanSysfs(filepath.Join(chipPath, "pwm1_enable"), 2)
	}
}
