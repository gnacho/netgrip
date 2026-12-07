package modules

import (
	"os"
	"path/filepath"
	"testing"
)

func writeField(t *testing.T, path, value string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(value+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// thermalFixture mimics the Beryl 7 from the issue: a thermal zone, two hwmon
// chips (one with a fan and PWM, one only temperatures), and a cooling device.
func thermalFixture(t *testing.T) (string, string) {
	t.Helper()
	root := t.TempDir()
	thermal := filepath.Join(root, "thermal")
	hwmon := filepath.Join(root, "hwmon")

	writeField(t, filepath.Join(thermal, "thermal_zone0", "type"), "cpu-thermal")
	writeField(t, filepath.Join(thermal, "thermal_zone0", "temp"), "58004")
	writeField(t, filepath.Join(thermal, "thermal_zone0", "trip_point_0_type"), "passive")
	writeField(t, filepath.Join(thermal, "thermal_zone0", "trip_point_0_temp"), "85000")
	writeField(t, filepath.Join(thermal, "thermal_zone0", "trip_point_1_type"), "critical")
	writeField(t, filepath.Join(thermal, "thermal_zone0", "trip_point_1_temp"), "110000")

	writeField(t, filepath.Join(thermal, "cooling_device0", "type"), "pwm-fan")
	writeField(t, filepath.Join(thermal, "cooling_device0", "cur_state"), "1")
	writeField(t, filepath.Join(thermal, "cooling_device0", "max_state"), "4")

	writeField(t, filepath.Join(hwmon, "hwmon0", "name"), "cpu_thermal")
	writeField(t, filepath.Join(hwmon, "hwmon0", "temp1_input"), "58000")
	writeField(t, filepath.Join(hwmon, "hwmon0", "temp1_label"), "SoC")
	writeField(t, filepath.Join(hwmon, "hwmon0", "temp1_crit"), "110000")

	writeField(t, filepath.Join(hwmon, "hwmon2", "name"), "pwmfan")
	writeField(t, filepath.Join(hwmon, "hwmon2", "fan1_input"), "3115")
	writeField(t, filepath.Join(hwmon, "hwmon2", "pwm1"), "128")
	writeField(t, filepath.Join(hwmon, "hwmon2", "pwm1_enable"), "2")

	// A chip with nothing usable must not show up as an empty card.
	writeField(t, filepath.Join(hwmon, "hwmon9", "name"), "nothing")
	return thermal, hwmon
}

func TestProbeThermalZonesAndCooling(t *testing.T) {
	thermal, hwmon := thermalFixture(t)
	probe := probeThermalFrom(thermal, hwmon)
	if len(probe.Zones) != 1 {
		t.Fatalf("zones = %+v", probe.Zones)
	}
	zone := probe.Zones[0]
	if zone.Name != "cpu-thermal" || zone.TempC < 58 || zone.TempC > 58.1 {
		t.Fatalf("zone = %+v", zone)
	}
	if len(zone.Trips) != 2 || zone.Trips[1].Type != "critical" || zone.Trips[1].TempC != 110 {
		t.Fatalf("trips = %+v", zone.Trips)
	}
	if len(probe.Cooling) != 1 || probe.Cooling[0].State != 1 || probe.Cooling[0].MaxState != 4 {
		t.Fatalf("cooling = %+v", probe.Cooling)
	}
}

func TestProbeThermalChips(t *testing.T) {
	thermal, hwmon := thermalFixture(t)
	probe := probeThermalFrom(thermal, hwmon)
	if len(probe.Chips) != 2 {
		t.Fatalf("chips = %+v, want two (the empty one is skipped)", probe.Chips)
	}
	var fanChip, tempChip *HwmonChip
	for i := range probe.Chips {
		switch probe.Chips[i].Name {
		case "pwmfan":
			fanChip = &probe.Chips[i]
		case "cpu_thermal":
			tempChip = &probe.Chips[i]
		}
	}
	if fanChip == nil || fanChip.Fan == nil {
		t.Fatalf("fan chip = %+v", fanChip)
	}
	if fanChip.Fan.RPM == nil || *fanChip.Fan.RPM != 3115 {
		t.Fatalf("rpm = %+v", fanChip.Fan.RPM)
	}
	if fanChip.Fan.PWM == nil || *fanChip.Fan.PWM != 128 {
		t.Fatalf("pwm = %+v", fanChip.Fan.PWM)
	}
	// No pwm1_max file: the interface default of 255 is reported.
	if fanChip.Fan.PWMMax != 255 {
		t.Fatalf("pwm max = %d", fanChip.Fan.PWMMax)
	}
	if fanChip.Fan.Enable == nil || *fanChip.Fan.Enable != 2 || fanChip.Fan.EnableDoc != "automatic" {
		t.Fatalf("enable = %+v", fanChip.Fan)
	}
	if tempChip == nil || len(tempChip.Temps) != 1 {
		t.Fatalf("temp chip = %+v", tempChip)
	}
	temp := tempChip.Temps[0]
	if temp.Label != "SoC" || temp.TempC != 58 || temp.CritC != 110 {
		t.Fatalf("temp = %+v", temp)
	}
}

func TestProbeThermalMissingTrees(t *testing.T) {
	probe := probeThermalFrom(filepath.Join(t.TempDir(), "nope"), filepath.Join(t.TempDir(), "nope"))
	if len(probe.Zones) != 0 || len(probe.Chips) != 0 || len(probe.Cooling) != 0 {
		t.Fatalf("missing trees = %+v", probe)
	}
	// Empty lists, not null: the page maps over them.
	if probe.Zones == nil || probe.Chips == nil || probe.Cooling == nil {
		t.Fatalf("nil slices in %+v", probe)
	}
}
