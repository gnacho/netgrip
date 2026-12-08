package modules

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/gnacho/netgrip/internal/executor"
)

// fakeFanChip builds one hwmon chip with a PWM and records every write.
func fakeFanChip(t *testing.T, name string, pwm, enable int) (string, func() map[string]string) {
	t.Helper()
	root := t.TempDir()
	chip := filepath.Join(root, "hwmon2")
	if err := os.MkdirAll(chip, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(chip, "name"), []byte(name+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(chip, "pwm1"), []byte(strconv.Itoa(pwm)+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(chip, "pwm1_enable"), []byte(strconv.Itoa(enable)+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	oldRoot := sysHwmonRoot
	sysHwmonRoot = root
	t.Cleanup(func() { sysHwmonRoot = oldRoot })

	writes := map[string]string{}
	oldWrite := writeFanSysfs
	writeFanSysfs = func(path string, value int) error {
		writes[filepath.Base(path)] = strconv.Itoa(value)
		return nil
	}
	t.Cleanup(func() { writeFanSysfs = oldWrite })
	return chip, func() map[string]string { return writes }
}

func TestValidateFanCurve(t *testing.T) {
	if err := ValidateFanCurve(DefaultFanCurve()); err != nil {
		t.Fatalf("default curve rejected: %v", err)
	}
	bad := []FanCurve{
		{Low: 10, High: 70, LowPWM: 64, MidPWM: 160, HighPWM: 255, Crit: 85},  // low < 20
		{Low: 80, High: 70, LowPWM: 64, MidPWM: 160, HighPWM: 255, Crit: 85},  // high <= low
		{Low: 55, High: 70, LowPWM: 0, MidPWM: 160, HighPWM: 255, Crit: 85},   // fan stopped
		{Low: 55, High: 70, LowPWM: 64, MidPWM: 160, HighPWM: 255, Crit: 70},  // crit == high
		{Low: 55, High: 70, LowPWM: 200, MidPWM: 160, HighPWM: 255, Crit: 85}, // duties inverted
	}
	for _, c := range bad {
		if err := ValidateFanCurve(c); err == nil {
			t.Errorf("curve accepted: %+v", c)
		}
	}
}

func TestNextPWMStepsAndCeiling(t *testing.T) {
	curve := FanCurve{Low: 55, High: 70, LowPWM: 64, MidPWM: 160, HighPWM: 200, Crit: 85}
	cases := []struct {
		temp     float64
		wantTier int
		wantPWM  int
	}{
		{40, 0, 64},
		{55, 1, 160},
		{69, 1, 160},
		{70, 2, 200},
		// The ceiling wins over the curve's own high duty.
		{85, 2, 255},
		{95, 2, 255},
	}
	for _, c := range cases {
		tier, pwm := nextPWM(0, c.temp, curve)
		if tier != c.wantTier || pwm != c.wantPWM {
			t.Errorf("nextPWM(%v) = tier %d pwm %d, want %d/%d", c.temp, tier, pwm, c.wantTier, c.wantPWM)
		}
	}
}

func TestFanTierHysteresis(t *testing.T) {
	curve := FanCurve{Low: 55, High: 70, LowPWM: 64, MidPWM: 160, HighPWM: 255, Crit: 85}
	// At 69 with the previous tier at 2, the fan stays at 2 (>= high-3).
	if tier := fanTier(2, 69, curve); tier != 2 {
		t.Fatalf("hysteresis up: tier = %d, want 2", tier)
	}
	// At 66 (below high-3) it steps down to 1.
	if tier := fanTier(2, 66, curve); tier != 1 {
		t.Fatalf("hysteresis down: tier = %d, want 1", tier)
	}
	// The same applies around low.
	if tier := fanTier(1, 53, curve); tier != 1 {
		t.Fatalf("low hysteresis: tier = %d, want 1", tier)
	}
	if tier := fanTier(1, 51, curve); tier != 0 {
		t.Fatalf("low hysteresis down: tier = %d, want 0", tier)
	}
}

func TestApplyFanModes(t *testing.T) {
	_, writes := fakeFanChip(t, "pwmfan", 128, 2)

	if _, _, _, err := applyFan(filepath.Join(sysHwmonRoot, "hwmon2"), fanModeAuto, DefaultFanCurve(), 50); err != nil {
		t.Fatal(err)
	}
	if writes()["pwm1_enable"] != "2" {
		t.Fatalf("auto writes = %+v", writes())
	}

	if _, _, _, err := applyFan(filepath.Join(sysHwmonRoot, "hwmon2"), fanModeQuiet, DefaultFanCurve(), 50); err != nil {
		t.Fatal(err)
	}
	if writes()["pwm1_enable"] != "1" || writes()["pwm1"] != "64" {
		t.Fatalf("quiet writes = %+v", writes())
	}

	if _, _, _, err := applyFan(filepath.Join(sysHwmonRoot, "hwmon2"), fanModePerformance, DefaultFanCurve(), 50); err != nil {
		t.Fatal(err)
	}
	if writes()["pwm1"] != "255" {
		t.Fatalf("performance writes = %+v", writes())
	}

	// Custom without a temperature is refused instead of writing a guess.
	if _, _, _, err := applyFan(filepath.Join(sysHwmonRoot, "hwmon2"), fanModeCustom, DefaultFanCurve(), 0); err == nil {
		t.Fatal("custom without a temperature must fail")
	}
	if _, _, _, err := applyFan(filepath.Join(sysHwmonRoot, "hwmon2"), "nope", DefaultFanCurve(), 50); err == nil {
		t.Fatal("unknown mode must fail")
	}
}

func TestSetFanPersistsAndApplies(t *testing.T) {
	fakeFanChip(t, "pwmfan", 128, 2)
	var saved []executor.Op
	oldApply := fanApplyConfig
	fanApplyConfig = func(ops []executor.Op) error { saved = ops; return nil }
	t.Cleanup(func() { fanApplyConfig = oldApply })

	fanMu.Lock()
	fanMode, fanChipName = fanModeAuto, ""
	fanMu.Unlock()

	if _, err := SetFan(fanModeQuiet, DefaultFanCurve()); err != nil {
		t.Fatalf("set quiet: %v", err)
	}
	if len(saved) == 0 {
		t.Fatal("configuration not saved")
	}
	values := map[string]string{}
	for _, op := range saved {
		if op.Kind == "uci_set" && len(op.Args) == 2 {
			values[op.Args[0]] = op.Args[1]
		}
	}
	if values["netgrip.fan.mode"] != fanModeQuiet || values["netgrip.fan.low_pwm"] == "" {
		t.Fatalf("saved = %+v", values)
	}
	if _, err := SetFan(fanModeCustom, FanCurve{Low: 80, High: 70, LowPWM: 10, MidPWM: 20, HighPWM: 30, Crit: 90}); err == nil {
		t.Fatal("an invalid curve was accepted")
	}
}

func TestFanWithoutChip(t *testing.T) {
	root := t.TempDir()
	oldRoot := sysHwmonRoot
	sysHwmonRoot = root
	t.Cleanup(func() { sysHwmonRoot = oldRoot })
	if probe := ProbeFan(); probe.Available {
		t.Fatalf("probe = %+v, want unavailable", probe)
	}
	if _, err := SetFan(fanModeQuiet, DefaultFanCurve()); err == nil {
		t.Fatal("setting a fan with no chip must fail")
	}
}

func TestFanTemperatureUsesTheHottest(t *testing.T) {
	// The shape seen on a real desktop: a cold acpitz zone first, the CPU
	// hot in a chip. The curve must see 69, not 20.
	zones := []ThermalZone{{Name: "acpitz", TempC: 20}, {Name: "iwlwifi", TempC: 51}}
	chips := []HwmonChip{
		{Name: "acpitz", Temps: []HwmonTemp{{TempC: 20}}},
		{Name: "k10temp", Temps: []HwmonTemp{{TempC: 69.5}}},
	}
	if got := fanTemperature(zones, chips); got != 69.5 {
		t.Fatalf("temp = %v, want the hottest 69.5", got)
	}
	if got := fanTemperature(nil, chips); got != 69.5 {
		t.Fatalf("temp = %v, want the chip's 69.5", got)
	}
	if got := fanTemperature(nil, nil); got != 0 {
		t.Fatalf("temp = %v, want 0", got)
	}
}
