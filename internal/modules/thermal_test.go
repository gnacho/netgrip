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

// intp and boolp keep the table below readable: every one of these fields is a
// pointer because "absent" and "zero" mean different things to a fan.
func intp(v int) *int    { return &v }
func boolp(v bool) *bool { return &v }

// TestFanState pins the judgement, which is the whole point of #1439: a fan
// reading zero RPM is news only when something is asking it to turn.
func TestFanState(t *testing.T) {
	cases := []struct {
		name string
		fan  *HwmonFan
		want string
	}{
		{"no fan at all", nil, ""},
		{"turning", &HwmonFan{RPM: intp(3122), PWM: intp(179)}, FanStateOK},
		// The live gateway as read today: cool enough that the controller
		// stopped the fan. Calling this a fault would cry wolf on every
		// router that is simply not hot.
		{"stopped because nothing asks for it", &HwmonFan{RPM: intp(0), PWM: intp(0), Enable: intp(2)}, FanStateStopped},
		{"stuck under duty", &HwmonFan{RPM: intp(0), PWM: intp(179)}, FanStateStuck},
		// pwm1_enable = 0 means the chip is not regulating and the fan should
		// be at full speed, so zero RPM there is as wrong as it gets.
		{"stuck with regulation off", &HwmonFan{RPM: intp(0), PWM: intp(0), Enable: intp(0)}, FanStateStuck},
		{"driver reports a fault", &HwmonFan{RPM: intp(3122), PWM: intp(179), Fault: boolp(true)}, FanStateFault},
		{"driver reports an alarm", &HwmonFan{RPM: intp(3122), Alarm: boolp(true)}, FanStateFault},
		// A fault bit beats the tachometer even when both agree it is bad,
		// because the driver knows why and the RPM does not.
		{"fault while stopped", &HwmonFan{RPM: intp(0), PWM: intp(0), Fault: boolp(true)}, FanStateFault},
		{"fault bit clear is not a verdict on its own", &HwmonFan{PWM: intp(179), Fault: boolp(false)}, ""},
		// No tachometer: a written duty is not evidence the blades moved, so
		// there is nothing honest to report.
		{"no tachometer", &HwmonFan{PWM: intp(179), Enable: intp(1)}, ""},
	}
	for _, tc := range cases {
		if got := fanState(tc.fan); got != tc.want {
			t.Errorf("%s: fanState = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// TestProbeThermalFanFault reads the fields from sysfs rather than trusting the
// judgement in isolation: the fixture is the EMC2301 of a Xiaomi AX9000, which
// publishes fan1_fault and no fan1_alarm.
func TestProbeThermalFanFault(t *testing.T) {
	root := t.TempDir()
	hwmon := filepath.Join(root, "hwmon")
	writeField(t, filepath.Join(hwmon, "hwmon16", "name"), "emc2305")
	writeField(t, filepath.Join(hwmon, "hwmon16", "fan1_input"), "0")
	writeField(t, filepath.Join(hwmon, "hwmon16", "pwm1"), "179")
	writeField(t, filepath.Join(hwmon, "hwmon16", "fan1_fault"), "1")

	probe := probeThermalFrom(filepath.Join(root, "missing"), hwmon)
	if len(probe.Chips) != 1 || probe.Chips[0].Fan == nil {
		t.Fatalf("chips = %+v", probe.Chips)
	}
	fan := probe.Chips[0].Fan
	if fan.Fault == nil || !*fan.Fault {
		t.Fatalf("fault = %+v, want true", fan.Fault)
	}
	if fan.Alarm != nil {
		t.Fatalf("alarm = %+v, want nil when the driver publishes none", fan.Alarm)
	}
	if fan.State != FanStateFault {
		t.Fatalf("state = %q, want %q", fan.State, FanStateFault)
	}
}

// TestProbeThermalFanStoppedIsNotAFault is the same probe on a healthy chip,
// and it is the regression that matters: this is what every cool router looks
// like, and it must not light up the panel.
func TestProbeThermalFanStoppedIsNotAFault(t *testing.T) {
	root := t.TempDir()
	hwmon := filepath.Join(root, "hwmon")
	writeField(t, filepath.Join(hwmon, "hwmon16", "name"), "emc2305")
	writeField(t, filepath.Join(hwmon, "hwmon16", "fan1_input"), "0")
	writeField(t, filepath.Join(hwmon, "hwmon16", "pwm1"), "0")
	writeField(t, filepath.Join(hwmon, "hwmon16", "pwm1_enable"), "2")
	writeField(t, filepath.Join(hwmon, "hwmon16", "fan1_fault"), "0")

	probe := probeThermalFrom(filepath.Join(root, "missing"), hwmon)
	if len(probe.Chips) != 1 || probe.Chips[0].Fan == nil {
		t.Fatalf("chips = %+v", probe.Chips)
	}
	if got := probe.Chips[0].Fan.State; got != FanStateStopped {
		t.Fatalf("state = %q, want %q", got, FanStateStopped)
	}
}

// TestFanAlertScan covers the narrow probe the CPU poll uses. The cases that
// must return nothing are the important ones: nearly every router is in one of
// them, and a false alarm every five seconds is worse than no alarm at all.
func TestFanAlertScan(t *testing.T) {
	chip := func(t *testing.T, fields map[string]string) string {
		t.Helper()
		root := filepath.Join(t.TempDir(), "hwmon")
		// Thermal zones come first on a real board, which is exactly why the
		// hwmon index is not stable and nothing may hardcode it.
		writeField(t, filepath.Join(root, "hwmon0", "name"), "cpu_thermal")
		writeField(t, filepath.Join(root, "hwmon0", "temp1_input"), "58000")
		for k, v := range fields {
			writeField(t, filepath.Join(root, "hwmon16", k), v)
		}
		if len(fields) > 0 {
			writeField(t, filepath.Join(root, "hwmon16", "name"), "emc2305")
		}
		return root
	}

	t.Run("no fan controller at all", func(t *testing.T) {
		if got := fanAlertFrom(chip(t, nil)); got != nil {
			t.Fatalf("alert = %+v, want nil", got)
		}
	})

	t.Run("missing hwmon tree", func(t *testing.T) {
		if got := fanAlertFrom(filepath.Join(t.TempDir(), "nope")); got != nil {
			t.Fatalf("alert = %+v, want nil", got)
		}
	})

	t.Run("fan turning", func(t *testing.T) {
		root := chip(t, map[string]string{"fan1_input": "3122", "pwm1": "179", "fan1_fault": "0"})
		if got := fanAlertFrom(root); got != nil {
			t.Fatalf("alert = %+v, want nil", got)
		}
	})

	t.Run("fan stopped because the board is cool", func(t *testing.T) {
		root := chip(t, map[string]string{"fan1_input": "0", "pwm1": "0", "pwm1_enable": "2", "fan1_fault": "0"})
		if got := fanAlertFrom(root); got != nil {
			t.Fatalf("alert = %+v, want nil: this is the live gateway today", got)
		}
	})

	t.Run("fan stuck under duty", func(t *testing.T) {
		root := chip(t, map[string]string{"fan1_input": "0", "pwm1": "179", "pwm1_enable": "1"})
		got := fanAlertFrom(root)
		if got == nil {
			t.Fatal("alert = nil, want a stuck fan")
		}
		if got.State != FanStateStuck || got.Chip != "emc2305" {
			t.Fatalf("alert = %+v", got)
		}
		if got.RPM == nil || *got.RPM != 0 {
			t.Fatalf("rpm = %+v, want 0 reported as evidence", got.RPM)
		}
		// 179/255 rounds down to 70: the panel says "70%" and the operator
		// can check it against the thermal page.
		if got.PWMPct == nil || *got.PWMPct != 70 {
			t.Fatalf("pwm_pct = %+v, want 70", got.PWMPct)
		}
	})

	t.Run("driver fault without a tachometer", func(t *testing.T) {
		root := chip(t, map[string]string{"pwm1": "255", "fan1_fault": "1"})
		got := fanAlertFrom(root)
		if got == nil || got.State != FanStateFault {
			t.Fatalf("alert = %+v, want a fault", got)
		}
		if got.RPM != nil {
			t.Fatalf("rpm = %+v, want nil when there is no tachometer", got.RPM)
		}
	})
}
