package modules

import (
	"errors"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gnacho/netgrip/internal/executor"
)

// ledRouter is the router behind these tests: uci answers out of a `uci show
// system` dump, the op runners record what they are handed instead of running
// it, and /sys/class/leds is a temp dir.
type ledRouter struct {
	show string // what `uci show system` prints right now
	// saved, when set, is what uci prints once a batch has been committed.
	saved string
	// ops is every op handed to the runners, in order; batch is the part that
	// went in one transaction and ran the part that went one by one.
	ops, batch, ran []executor.Op
	batchErr        error // the transaction fails before its commit
	reloadErr       error // the led service exits non-zero
}

func newLEDRouter(t *testing.T, show string, sysfs ...string) *ledRouter {
	t.Helper()
	r := &ledRouter{show: show}
	dir := t.TempDir()
	for _, name := range sysfs {
		if err := os.Mkdir(filepath.Join(dir, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	oldDir, oldOps, oldRun := ledSysfsDir, execOps, execRun
	ledSysfsDir = dir
	// The inventory also lists the LEDs and ports of the machine through sh.
	// Nothing here reads that part, and a desktop has LEDs of its own, so
	// there is no sh to find while these tests run.
	t.Setenv("PATH", t.TempDir())
	// Like executor.Apply: stop at the first op that fails. A reload that
	// rides in the batch fails after the commit before it went through.
	execOps = func(list []executor.Op, _ []executor.Op) error {
		r.ops = append(r.ops, list...)
		r.batch = append(r.batch, list...)
		if r.batchErr != nil {
			return r.batchErr
		}
		if r.saved != "" {
			r.show = r.saved
		}
		for _, op := range list {
			if op.Kind == "initd" && r.reloadErr != nil {
				return r.reloadErr
			}
		}
		return nil
	}
	execRun = func(op executor.Op) error {
		r.ops = append(r.ops, op)
		r.ran = append(r.ran, op)
		return r.reloadErr
	}
	t.Cleanup(func() { ledSysfsDir, execOps, execRun = oldDir, oldOps, oldRun })

	SetUciExecForTest(t, func(args ...string) ([]byte, error) {
		if len(args) == 2 && args[0] == "show" && args[1] == "system" {
			return []byte(r.show), nil
		}
		if len(args) == 3 && args[1] == "get" {
			for _, line := range strings.Split(r.show, "\n") {
				if v, ok := strings.CutPrefix(line, args[2]+"="); ok {
					return []byte(strings.Trim(v, "'") + "\n"), nil
				}
			}
		}
		return nil, errors.New("Entry not found")
	})
	InvalidateKey("ucishow|system")
	t.Cleanup(func() { InvalidateKey("ucishow|system") })
	return r
}

// ledFixture is newLEDRouter for the tests that only read the ops.
func ledFixture(t *testing.T, show string, sysfs ...string) *[]executor.Op {
	t.Helper()
	return &newLEDRouter(t, show, sysfs...).ops
}

// findLEDOp returns the position of the first uci_set on key, or -1.
func findLEDOp(ops []executor.Op, key string) int {
	for i, op := range ops {
		if op.Kind == "uci_set" && len(op.Args) == 2 && op.Args[0] == key {
			return i
		}
	}
	return -1
}

// sysfs LED names are full of colons (green:wan, blue:status). The lookup
// used to go through sanitizeLED, which turns every one of them into "_", so
// the LED the form had just listed was reported as missing (#1586).
func TestAddLEDFindsSysfsNameWithColons(t *testing.T) {
	for _, name := range []string{"green:wan", "blue:status", "mt76-phy0", "90000.mdio-1:18:green:wan"} {
		t.Run(name, func(t *testing.T) {
			ops := ledFixture(t, "", name)
			if _, err := AddLED("Front", name, "none"); err != nil {
				t.Fatalf("AddLED(%q) = %v, the LED is in sysfs", name, err)
			}
			section := "system.led_" + sanitizeLED(name)
			if i := findLEDOp(*ops, section); i != 0 || (*ops)[i].Args[1] != "led" {
				t.Fatalf("the batch must open by declaring %s: %+v", section, *ops)
			}
			// The section name is sanitized, the sysfs option is not: it is
			// what the led service joins into /sys/class/leds/<sysfs>.
			if i := findLEDOp(*ops, section+".sysfs"); i < 0 || (*ops)[i].Args[1] != name {
				t.Fatalf("sysfs option must carry the real name %q: %+v", name, *ops)
			}
		})
	}
}

func TestAddLEDRejectsMissingLED(t *testing.T) {
	ops := ledFixture(t, "", "green:wan")
	if _, err := AddLED("Front", "green:lan", "none"); err == nil {
		t.Fatal("a LED that is not in sysfs was accepted")
	}
	if len(*ops) != 0 {
		t.Fatalf("nothing may be written for a missing LED: %+v", *ops)
	}
}

// The name is joined into a path, so only a plain directory entry may get
// there. Every name below resolves to something that exists, which is the
// point: a bare existence check would take them all.
func TestAddLEDRejectsNamesThatAreNotDirectoryEntries(t *testing.T) {
	ops := ledFixture(t, "", "green:wan")
	if err := os.Mkdir(filepath.Join(ledSysfsDir, "green:wan", "device"), 0o755); err != nil {
		t.Fatal(err)
	}
	base := filepath.Base(ledSysfsDir)
	for _, name := range []string{
		".",
		"..",
		"../" + base,
		"../" + base + "/green:wan",
		"green:wan/device",
		"green:wan/..",
		"green:wan/",
	} {
		if _, err := os.Stat(filepath.Join(ledSysfsDir, name)); err != nil {
			t.Fatalf("fixture: %q does not resolve: %v", name, err)
		}
		if _, err := AddLED("Front", name, "none"); err == nil {
			t.Errorf("AddLED(%q) accepted a name that is not a LED", name)
		}
	}
	if len(*ops) != 0 {
		t.Fatalf("nothing may be written for a rejected name: %+v", *ops)
	}
}

// Apply validates the whole batch before it runs the first op, so one kind
// the executor does not know means nothing is written at all. Every writer
// here closed its batch with a "service" op, which is not on the allowlist:
// editing, adding and removing were refused every time (#1586).
func TestLEDBatchesPassExecutorValidate(t *testing.T) {
	zero, netdev, wan := "0", "netdev", "wan"
	cases := []struct {
		name string
		run  func() error
	}{
		{"edit", func() error {
			_, _, err := SetLEDs([]LEDPatch{{Section: "led_wan_port_link", Trigger: &netdev, Dev: &wan, Default: &zero}}, nil)
			return err
		}},
		{"add", func() error {
			_, err := AddLED("Status", "blue:status", "heartbeat")
			return err
		}},
		{"delete", func() error {
			_, err := DeleteLED("led_wan_port_link")
			return err
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ops := ledFixture(t, systemUCI, "blue:status")
			if err := tc.run(); err != nil {
				t.Fatal(err)
			}
			if len(*ops) == 0 {
				t.Fatal("no batch reached the executor")
			}
			for _, op := range *ops {
				if err := executor.Validate(op); err != nil {
					t.Errorf("executor refuses %+v: %v", op, err)
				}
			}
			last := (*ops)[len(*ops)-1]
			if last.Kind != "initd" || strings.Join(last.Args, " ") != "led reload" {
				t.Errorf("the batch must close by reloading the led service, got %+v", last)
			}
		})
	}
}

// A board LED with no section of its own is written under netgrip_led_<name>.
// uci refuses an option on a section nobody declared, and the led service
// skips a section that does not say which LED it is, so the batch has to
// open the section and name the LED before the first option (#1586).
func TestSetLEDsDeclaresSectionForBareSysfsLED(t *testing.T) {
	ops := ledFixture(t, systemUCI, "blue:status")
	zero, timer, on := "0", "timer", 250
	patches := []LEDPatch{
		{Section: "blue:status", Trigger: &timer, DelayOn: &on},
		{Section: "blue:status", Default: &zero},
	}
	if _, _, err := SetLEDs(patches, nil); err != nil {
		t.Fatal(err)
	}
	section := "system.netgrip_led_blue_status"
	decl := findLEDOp(*ops, section)
	if decl < 0 || (*ops)[decl].Args[1] != "led" {
		t.Fatalf("the section is never declared: %+v", *ops)
	}
	sysfs := findLEDOp(*ops, section+".sysfs")
	if sysfs < 0 || (*ops)[sysfs].Args[1] != "blue:status" {
		t.Fatalf("the section does not say which LED it is: %+v", *ops)
	}
	declared := 0
	for i, op := range *ops {
		if err := executor.Validate(op); err != nil {
			t.Errorf("executor refuses %+v: %v", op, err)
		}
		if len(op.Args) == 0 {
			continue
		}
		if op.Args[0] == section {
			declared++
		}
		if strings.HasPrefix(op.Args[0], section+".") && i < decl {
			t.Errorf("op %d writes %s before the section is declared at %d", i, op.Args[0], decl)
		}
	}
	if declared != 1 {
		t.Errorf("section declared %d times, want once: %+v", declared, *ops)
	}
	for _, opt := range []string{"trigger", "delayon", "default"} {
		if findLEDOp(*ops, section+"."+opt) < 0 {
			t.Errorf("option %s was dropped: %+v", opt, *ops)
		}
	}
}

// A section that is already there is edited in place, whether the request
// names it by section or by sysfs: declaring it again or rewriting its sysfs
// is not this path's business. That includes the netgrip_led_ section a
// previous edit created.
func TestSetLEDsLeavesExistingSectionDeclarationAlone(t *testing.T) {
	created := systemUCI + "\nsystem.netgrip_led_blue_status=led\nsystem.netgrip_led_blue_status.sysfs='blue:status'"
	for _, tc := range []struct{ sel, section string }{
		{"led_wan_port_link", "system.led_wan_port_link"},
		{"90000.mdio-1:18:green:wan", "system.led_wan_port_link"},
		{"blue:status", "system.netgrip_led_blue_status"},
		{"netgrip_led_blue_status", "system.netgrip_led_blue_status"},
	} {
		t.Run(tc.sel, func(t *testing.T) {
			ops := ledFixture(t, created, "blue:status")
			zero := "0"
			if _, _, err := SetLEDs([]LEDPatch{{Section: tc.sel, Default: &zero}}, nil); err != nil {
				t.Fatal(err)
			}
			if findLEDOp(*ops, tc.section+".default") < 0 {
				t.Fatalf("default not written to %s: %+v", tc.section, *ops)
			}
			if findLEDOp(*ops, tc.section) >= 0 || findLEDOp(*ops, tc.section+".sysfs") >= 0 {
				t.Errorf("an existing section was declared again: %+v", *ops)
			}
		})
	}
}

// A patch that sets nothing must not leave a section behind: an empty led
// section is one the led service loads with trigger none and default 0.
func TestSetLEDsEmptyPatchOnBareLEDWritesNothing(t *testing.T) {
	ops := ledFixture(t, systemUCI, "blue:status")
	if _, _, err := SetLEDs([]LEDPatch{{Section: "blue:status"}}, nil); err != nil {
		t.Fatal(err)
	}
	if len(*ops) != 0 {
		t.Fatalf("an empty patch produced a batch: %+v", *ops)
	}
}

// The name of a LED with no section ends up in the sysfs option of the one
// created for it, so it has to be a LED the board really has.
func TestSetLEDsRejectsLEDThatIsNotThere(t *testing.T) {
	for _, sel := range []string{"blue:wps", "..", "../blue:status", "blue:status/device", "$(reboot)"} {
		t.Run(sel, func(t *testing.T) {
			ops := ledFixture(t, systemUCI, "blue:status")
			zero := "0"
			if _, _, err := SetLEDs([]LEDPatch{{Section: sel, Default: &zero}}, nil); err == nil {
				t.Errorf("SetLEDs(%q) accepted a LED the board does not have", sel)
			}
			if len(*ops) != 0 {
				t.Errorf("nothing may be written for an unknown LED: %+v", *ops)
			}
		})
	}
}

// ledOpsOn returns the ops that write to section or to one of its options.
func ledOpsOn(ops []executor.Op, section string) []executor.Op {
	var out []executor.Op
	for _, op := range ops {
		if len(op.Args) > 0 && (op.Args[0] == section || strings.HasPrefix(op.Args[0], section+".")) {
			out = append(out, op)
		}
	}
	return out
}

// Two sysfs names can sanitize to the same section name (blue:status and
// blue_status). A section that is already there is only this LED's when its
// sysfs says so; when it is not, the name is taken and the LED gets a
// suffixed section of its own, the way AddLED does it. Editing one LED used
// to write into the section of the other.
func TestSetLEDsKeepsOutOfTheSectionOfAnotherLED(t *testing.T) {
	const other = "system.netgrip_led_blue_status=led\nsystem.netgrip_led_blue_status.sysfs='blue_status'"
	for _, tc := range []struct {
		name, show, section string
	}{
		{"taken by another LED", other, "system.netgrip_led_blue_status_ng"},
		{"taken by a section that names no LED", "system.netgrip_led_blue_status=led", "system.netgrip_led_blue_status_ng"},
		{"taken by a section that is not a LED", "system.netgrip_led_blue_status=timeserver", "system.netgrip_led_blue_status_ng"},
		{"suffixed one taken too", other + "\nsystem.netgrip_led_blue_status_ng=led\nsystem.netgrip_led_blue_status_ng.sysfs='blue.status'",
			"system.netgrip_led_blue_status_ng2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ops := ledFixture(t, tc.show, "blue:status", "blue_status", "blue.status")
			zero := "0"
			if _, _, err := SetLEDs([]LEDPatch{{Section: "blue:status", Default: &zero}}, nil); err != nil {
				t.Fatal(err)
			}
			for _, taken := range []string{"system.netgrip_led_blue_status", "system.netgrip_led_blue_status_ng"} {
				if got := ledOpsOn(*ops, taken); taken != tc.section && len(got) != 0 {
					t.Errorf("wrote into %s, which is not this LED's: %+v", taken, got)
				}
			}
			if i := findLEDOp(*ops, tc.section); i < 0 || (*ops)[i].Args[1] != "led" {
				t.Fatalf("%s must be declared: %+v", tc.section, *ops)
			}
			if i := findLEDOp(*ops, tc.section+".sysfs"); i < 0 || (*ops)[i].Args[1] != "blue:status" {
				t.Errorf("%s must name blue:status: %+v", tc.section, *ops)
			}
			if findLEDOp(*ops, tc.section+".default") < 0 {
				t.Errorf("default not written to %s: %+v", tc.section, *ops)
			}
		})
	}
}

// Once the suffixed section is there, the next edit of that LED lands in it
// and declares nothing.
func TestSetLEDsFindsTheSuffixedSectionAgain(t *testing.T) {
	ops := ledFixture(t, "system.netgrip_led_blue_status=led\nsystem.netgrip_led_blue_status.sysfs='blue_status'\n"+
		"system.netgrip_led_blue_status_ng=led\nsystem.netgrip_led_blue_status_ng.sysfs='blue:status'", "blue:status", "blue_status")
	zero := "0"
	if _, _, err := SetLEDs([]LEDPatch{{Section: "blue:status", Default: &zero}}, nil); err != nil {
		t.Fatal(err)
	}
	if got := ledOpsOn(*ops, "system.netgrip_led_blue_status_ng"); len(got) != 1 || got[0].Args[0] != "system.netgrip_led_blue_status_ng.default" {
		t.Errorf("want only the default of the LED's own section, got %+v", *ops)
	}
}

// The inventory is cached for a moment, so a section another writer has just
// made for this LED may not be in it yet. uci is asked too: the LED gets that
// section, not a second one.
func TestSetLEDsAsksUCIBeforeTakingASectionForNew(t *testing.T) {
	r := newLEDRouter(t, "", "blue:status")
	ProbeLEDs()
	r.show = "system.netgrip_led_blue_status=led\nsystem.netgrip_led_blue_status.sysfs='blue:status'"
	zero := "0"
	if _, _, err := SetLEDs([]LEDPatch{{Section: "blue:status", Default: &zero}}, nil); err != nil {
		t.Fatal(err)
	}
	if len(r.batch) != 2 || r.batch[0].Args[0] != "system.netgrip_led_blue_status.default" {
		t.Errorf("want only the default of the section that is already there, got %+v", r.batch)
	}
}

// The same holds inside one request: two LEDs with no section whose names
// sanitize alike each get their own, and one LED patched twice gets one.
func TestSetLEDsGivesCollidingLEDsOfOneRequestTheirOwnSections(t *testing.T) {
	ops := ledFixture(t, "", "blue:status", "blue_status")
	zero, one, timer := "0", "1", "timer"
	_, _, err := SetLEDs([]LEDPatch{
		{Section: "blue:status", Default: &zero},
		{Section: "blue_status", Default: &one},
		{Section: "blue:status", Trigger: &timer},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for section, want := range map[string][]string{
		"system.netgrip_led_blue_status":    {"led", "blue:status", "0", "timer"},
		"system.netgrip_led_blue_status_ng": {"led", "blue_status", "1"},
	} {
		var got []string
		for _, op := range ledOpsOn(*ops, section) {
			got = append(got, op.Args[1])
		}
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Errorf("%s got %v, want %v", section, got, want)
		}
	}
}

// AddLED took the plain name or, when that was there, the suffixed one,
// whatever was in it: the third rule for a LED overwrote the second.
func TestAddLEDNeverOverwritesASection(t *testing.T) {
	const two = "system.led_blue_status=led\nsystem.led_blue_status.sysfs='blue:status'\n" +
		"system.led_blue_status_ng=led\nsystem.led_blue_status_ng.sysfs='blue_status'"
	ops := ledFixture(t, two, "blue:status", "blue_status", "blue.status")
	if _, err := AddLED("Third", "blue.status", "none"); err != nil {
		t.Fatal(err)
	}
	for _, taken := range []string{"system.led_blue_status", "system.led_blue_status_ng"} {
		if got := ledOpsOn(*ops, taken); len(got) != 0 {
			t.Errorf("wrote into %s, which was already there: %+v", taken, got)
		}
	}
	if i := findLEDOp(*ops, "system.led_blue_status_ng2"); i != 0 || (*ops)[i].Args[1] != "led" {
		t.Fatalf("the batch must open by declaring a free section: %+v", *ops)
	}
}

// With every name taken the request is refused; nothing is overwritten.
func TestLEDWritersRefuseWhenNoSectionNameIsFree(t *testing.T) {
	var all []string
	for _, base := range []string{"led_blue_status", "netgrip_led_blue_status"} {
		for _, name := range ledSectionNames(base) {
			all = append(all, "system."+name+"=led", "system."+name+".sysfs='blue_status'")
		}
	}
	show := strings.Join(all, "\n")
	ops := ledFixture(t, show, "blue:status", "blue_status")
	if _, err := AddLED("One more", "blue:status", "none"); err == nil {
		t.Error("AddLED found a section name with all of them taken")
	}
	zero := "0"
	if _, _, err := SetLEDs([]LEDPatch{{Section: "blue:status", Default: &zero}}, nil); err == nil {
		t.Error("SetLEDs found a section name with all of them taken")
	}
	if len(*ops) != 0 {
		t.Errorf("nothing may be written: %+v", *ops)
	}
}

// The one switch for every light could only go one way: on it wrote default=0
// on every LED, off it wrote nothing and still answered "applied", so the
// lights went dark with nothing to bring them back (#1629). Until there is,
// the switch is refused in both positions and nothing is written, not even
// the patches that came with it. The mobile app sends only the switch.
func TestSetLEDsRefusesTheAllLightsSwitch(t *testing.T) {
	zero := "0"
	for _, tc := range []struct {
		name    string
		off     bool
		patches []LEDPatch
	}{
		{"off", true, nil},
		{"on", false, nil},
		{"off with a patch", true, []LEDPatch{{Section: "led_wan_port_link", Default: &zero}}},
		{"on with a patch", false, []LEDPatch{{Section: "led_wan_port_link", Default: &zero}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ops := ledFixture(t, systemUCI, "blue:status")
			_, rolledBack, err := SetLEDs(tc.patches, &tc.off)
			if err == nil {
				t.Errorf("off=%v answered as applied", tc.off)
			} else if !strings.Contains(err.Error(), "not available yet") {
				t.Errorf("the error has to say the switch is not there yet, got %q", err)
			}
			if rolledBack {
				t.Error("nothing was written, so nothing was rolled back")
			}
			if len(*ops) != 0 {
				t.Errorf("off=%v wrote %+v", tc.off, *ops)
			}
		})
	}
}

// ledWriters is one ordinary call to each of the three writers, for the
// behaviour they share. The bool is what SetLEDs says about rolling back.
var ledWriters = []struct {
	name string
	run  func() (bool, error)
}{
	{"edit", func() (bool, error) {
		zero := "0"
		_, rolledBack, err := SetLEDs([]LEDPatch{{Section: "led_wan_port_link", Default: &zero}}, nil)
		return rolledBack, err
	}},
	{"add", func() (bool, error) {
		_, err := AddLED("Status", "blue:status", "timer")
		return false, err
	}},
	{"delete", func() (bool, error) {
		_, err := DeleteLED("led_wan_port_link")
		return false, err
	}},
}

// The led service answers with the status of the last LED it walked, and a
// netdev LED with no port or a timer with no delays leaves that at 1 with
// every LED set up. Riding in the batch, that turned a save that was already
// committed into an error, "rolled back" included, and a second try at adding
// made a second section. The reload runs on its own, after the commit, and
// what it exits with does not undo the answer.
func TestLEDSaveStandsWhenOnlyTheReloadComplains(t *testing.T) {
	for _, w := range ledWriters {
		t.Run(w.name, func(t *testing.T) {
			r := newLEDRouter(t, systemUCI, "blue:status")
			r.reloadErr = errors.New("exit status 1")
			rolledBack, err := w.run()
			if err != nil {
				t.Errorf("the save was committed, yet the answer is an error: %v", err)
			}
			if rolledBack {
				t.Error("reported as rolled back with the commit done")
			}
			if n := len(r.batch); n == 0 || r.batch[n-1].Kind != "uci_commit" {
				t.Fatalf("the transaction must end at the commit: %+v", r.batch)
			}
			if len(r.ran) != 1 || r.ran[0].Kind != "initd" || strings.Join(r.ran[0].Args, " ") != "led reload" {
				t.Errorf("the led service must be reloaded once, after the commit: %+v", r.ran)
			}
		})
	}
}

// A batch that fails before its commit is the other case: the executor
// reverts what was staged, the caller gets the error, and the led service is
// left alone because nothing changed.
func TestLEDFailedBatchIsAnErrorAndSkipsTheReload(t *testing.T) {
	for _, w := range ledWriters {
		t.Run(w.name, func(t *testing.T) {
			r := newLEDRouter(t, systemUCI, "blue:status")
			r.batchErr = errors.New("uci: Invalid argument")
			rolledBack, err := w.run()
			if !errors.Is(err, r.batchErr) {
				t.Errorf("err = %v, want the failure of the batch", err)
			}
			if w.name == "edit" && !rolledBack {
				t.Error("a batch that failed before its commit was reverted, and the answer has to say so")
			}
			if len(r.ran) != 0 {
				t.Errorf("nothing was saved, nothing to reload: %+v", r.ran)
			}
		})
	}
}

// The inventory reads `uci show system` through a short cache, and the page
// that sends a change has just filled it. Every writer answers with the
// inventory, and the web replaces what it shows with that answer, so it has to
// be read after the write: the card went back to the old trigger otherwise.
func TestLEDWritersAnswerWithWhatWasSaved(t *testing.T) {
	const one = "system.led_x=led\nsystem.led_x.sysfs='green:wan'\nsystem.led_x.trigger='none'"
	find := func(p *LEDEditProbe, section string) *DeviceLED {
		for i := range p.LEDs {
			if p.LEDs[i].Section == section {
				return &p.LEDs[i]
			}
		}
		return nil
	}

	t.Run("edit", func(t *testing.T) {
		r := newLEDRouter(t, one, "green:wan")
		r.saved = strings.Replace(one, "'none'", "'timer'", 1)
		ProbeLEDs()
		timer := "timer"
		p, _, err := SetLEDs([]LEDPatch{{Section: "led_x", Trigger: &timer}}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if l := find(p, "led_x"); l == nil || l.Trigger != "timer" {
			t.Fatalf("timer was saved, the answer says %+v", l)
		}
	})
	t.Run("add", func(t *testing.T) {
		r := newLEDRouter(t, one, "green:wan", "blue:status")
		r.saved = one + "\nsystem.led_blue_status=led\nsystem.led_blue_status.sysfs='blue:status'\nsystem.led_blue_status.trigger='none'"
		ProbeLEDs()
		p, err := AddLED("Status", "blue:status", "none")
		if err != nil {
			t.Fatal(err)
		}
		if find(p, "led_blue_status") == nil {
			t.Fatalf("the LED that was just added is not in the answer: %+v", p.LEDs)
		}
	})
	t.Run("delete", func(t *testing.T) {
		r := newLEDRouter(t, one, "green:wan")
		r.saved = "system.@system[0]=system"
		ProbeLEDs()
		p, err := DeleteLED("led_x")
		if err != nil {
			t.Fatal(err)
		}
		if l := find(p, "led_x"); l != nil {
			t.Fatalf("the section that was just deleted is still in the answer: %+v", l)
		}
	})
}

// Every field a request can set takes a plain name or a small number, and
// what is not one is refused before any op reaches the executor. plain lists
// the values of the set that are ordinary for that field: an empty trigger
// means none, an empty port or mode clears it, and mode is a list of words.
// The label is free text for a person, so a space or two dots are fine in
// it.
func TestLEDWritersAcceptOnlyPlainValues(t *testing.T) {
	values := []string{"../x", "..", "a/b", "/", "a b", "a;b", "$(id)", "`id`", "a\nb", "a\x00b", ""}
	edit := func(patch LEDPatch) error {
		_, _, err := SetLEDs([]LEDPatch{patch}, nil)
		return err
	}
	one := "1"
	fields := []struct {
		name  string
		plain []string
		send  func(v string) error
	}{
		{"edit section", nil, func(v string) error { return edit(LEDPatch{Section: v, Default: &one}) }},
		{"edit trigger", []string{""}, func(v string) error { return edit(LEDPatch{Section: "led_wan_port_link", Trigger: &v}) }},
		{"edit trigger of a LED with no section", []string{""}, func(v string) error { return edit(LEDPatch{Section: "blue:status", Trigger: &v}) }},
		{"edit dev", []string{""}, func(v string) error { return edit(LEDPatch{Section: "led_wan_port_link", Dev: &v}) }},
		{"edit mode", []string{"", "a b"}, func(v string) error { return edit(LEDPatch{Section: "led_wan_port_link", Mode: &v}) }},
		{"edit default", nil, func(v string) error { return edit(LEDPatch{Section: "led_wan_port_link", Default: &v}) }},
		{"add name", []string{"", "a b", ".."}, func(v string) error { _, err := AddLED(v, "blue:status", "none"); return err }},
		{"add sysfs", nil, func(v string) error { _, err := AddLED("Status", v, "none"); return err }},
		{"add trigger", []string{""}, func(v string) error { _, err := AddLED("Status", "blue:status", v); return err }},
		{"delete section", nil, func(v string) error { _, err := DeleteLED(v); return err }},
	}
	for _, f := range fields {
		for _, v := range values {
			ops := ledFixture(t, systemUCI, "blue:status")
			err := f.send(v)
			if slicesContains(f.plain, v) {
				if err != nil {
					t.Errorf("%s = %q is an ordinary value, got %v", f.name, v, err)
				}
				continue
			}
			if err == nil {
				t.Errorf("%s = %q was accepted", f.name, v)
			}
			if len(*ops) != 0 {
				t.Errorf("%s = %q reached the executor: %+v", f.name, v, *ops)
			}
		}
	}
}

func slicesContains(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}

// The delays of the timer trigger are milliseconds: whole, not negative and
// not longer than an hour.
func TestSetLEDsBoundsTheDelays(t *testing.T) {
	for _, tc := range []struct {
		ms int
		ok bool
	}{{-1, false}, {0, true}, {500, true}, {ledMaxDelayMs, true}, {ledMaxDelayMs + 1, false}, {math.MaxInt32, false}} {
		for _, key := range []string{"delayon", "delayoff"} {
			ops := ledFixture(t, systemUCI)
			patch := LEDPatch{Section: "led_wan_port_link"}
			if key == "delayon" {
				patch.DelayOn = &tc.ms
			} else {
				patch.DelayOff = &tc.ms
			}
			_, _, err := SetLEDs([]LEDPatch{patch}, nil)
			if (err == nil) != tc.ok {
				t.Errorf("%s = %d: err = %v, want accepted = %v", key, tc.ms, err, tc.ok)
			}
			if !tc.ok && len(*ops) != 0 {
				t.Errorf("%s = %d reached the executor: %+v", key, tc.ms, *ops)
			}
		}
	}
}

// What the form and the boards really send still goes through, written as it
// came (mode with one space between its words).
func TestLEDWritersAcceptOrdinaryValues(t *testing.T) {
	want := func(t *testing.T, ops []executor.Op, key, value string) {
		t.Helper()
		if i := findLEDOp(ops, key); i < 0 || ops[i].Args[1] != value {
			t.Errorf("%s must be written as %q: %+v", key, value, ops)
		}
	}
	const section = "system.led_wan_port_link"
	for _, trig := range []string{"none", "default-on", "timer", "netdev", "heartbeat", "phy0tpt", "mmc0", "usb-host", "stmmac-0:00:link"} {
		ops := ledFixture(t, systemUCI, "blue:status")
		if _, _, err := SetLEDs([]LEDPatch{{Section: "led_wan_port_link", Trigger: &trig}}, nil); err != nil {
			t.Errorf("edit trigger %q: %v", trig, err)
		}
		want(t, *ops, section+".trigger", trig)
		ops = ledFixture(t, systemUCI, "blue:status")
		if _, err := AddLED("Status", "blue:status", trig); err != nil {
			t.Errorf("add trigger %q: %v", trig, err)
		}
		want(t, *ops, "system.led_blue_status.trigger", trig)
	}
	for _, dev := range []string{"wan", "br-lan", "eth0.2", "phy0-ap0"} {
		ops := ledFixture(t, systemUCI)
		if _, _, err := SetLEDs([]LEDPatch{{Section: "led_wan_port_link", Dev: &dev}}, nil); err != nil {
			t.Errorf("dev %q: %v", dev, err)
		}
		want(t, *ops, section+".dev", dev)
	}
	for mode, written := range map[string]string{"link": "link", "link tx rx": "link tx rx", " link_1000   tx ": "link_1000 tx"} {
		ops := ledFixture(t, systemUCI)
		if _, _, err := SetLEDs([]LEDPatch{{Section: "led_wan_port_link", Mode: &mode}}, nil); err != nil {
			t.Errorf("mode %q: %v", mode, err)
		}
		want(t, *ops, section+".mode", written)
	}
	for _, name := range []string{"Status", "WAN (green)", "Luz salón 2", "lan-1_port.link"} {
		ops := ledFixture(t, systemUCI, "blue:status")
		if _, err := AddLED(name, "blue:status", "none"); err != nil {
			t.Errorf("name %q: %v", name, err)
		}
		want(t, *ops, "system.led_blue_status.name", name)
	}
}

// The system config holds more than LEDs: the hostname, the time servers.
// Editing and deleting reach only sections whose type is led, named or not.
func TestLEDWritersTouchOnlyLEDSections(t *testing.T) {
	const show = "system.@system[0]=system\nsystem.@system[0].hostname='casa'\n" +
		"system.ntp=timeserver\nsystem.ntp.enabled='1'\n" +
		"system.led_x=led\nsystem.led_x.name='led'\nsystem.led_x.sysfs='green:wan'\n" +
		"system.@led[1]=led\nsystem.@led[1].sysfs='blue:status'"
	one := "1"
	for _, sel := range []string{"@system[0]", "ntp", "ntp.enabled", "led_x.name", "led_gone", "@led[7]"} {
		ops := ledFixture(t, show, "green:wan", "blue:status")
		if _, err := DeleteLED(sel); err == nil {
			t.Errorf("DeleteLED(%q) accepted something that is not a LED section", sel)
		}
		if _, _, err := SetLEDs([]LEDPatch{{Section: sel, Default: &one}}, nil); err == nil {
			t.Errorf("SetLEDs(%q) accepted something that is not a LED section", sel)
		}
		if len(*ops) != 0 {
			t.Errorf("%q reached the executor: %+v", sel, *ops)
		}
	}
	for _, sel := range []string{"led_x", "@led[1]"} {
		ops := ledFixture(t, show, "green:wan", "blue:status")
		if _, err := DeleteLED(sel); err != nil {
			t.Errorf("DeleteLED(%q): %v", sel, err)
		}
		if _, _, err := SetLEDs([]LEDPatch{{Section: sel, Default: &one}}, nil); err != nil {
			t.Errorf("SetLEDs(%q): %v", sel, err)
		}
		if findLEDOp(*ops, "system."+sel+".default") < 0 {
			t.Errorf("default not written to %s: %+v", sel, *ops)
		}
		for _, op := range *ops {
			if err := executor.Validate(op); err != nil {
				t.Errorf("executor refuses %+v: %v", op, err)
			}
		}
	}
}

// Names and lists are also bounded in length: each limit is accepted and one
// past it is refused, with nothing written.
func TestLEDWritersBoundTheLengths(t *testing.T) {
	edit := func(patch LEDPatch) error {
		patch.Section = "led_wan_port_link"
		_, _, err := SetLEDs([]LEDPatch{patch}, nil)
		return err
	}
	words := func(n int) string { return strings.TrimSpace(strings.Repeat("tx ", n)) }
	for _, tc := range []struct {
		name string
		ok   bool
		send func() error
	}{
		{"mode words at the limit", true, func() error { m := words(ledMaxModeWords); return edit(LEDPatch{Mode: &m}) }},
		{"mode words over", false, func() error { m := words(ledMaxModeWords + 1); return edit(LEDPatch{Mode: &m}) }},
		{"mode word at the limit", true, func() error { m := strings.Repeat("a", 32); return edit(LEDPatch{Mode: &m}) }},
		{"mode word over", false, func() error { m := strings.Repeat("a", 33); return edit(LEDPatch{Mode: &m}) }},
		{"edit trigger at the limit", true, func() error { v := strings.Repeat("a", 64); return edit(LEDPatch{Trigger: &v}) }},
		{"edit trigger over", false, func() error { v := strings.Repeat("a", 65); return edit(LEDPatch{Trigger: &v}) }},
		{"add trigger at the limit", true, func() error { _, err := AddLED("", "blue:status", strings.Repeat("a", 64)); return err }},
		{"add trigger over", false, func() error { _, err := AddLED("", "blue:status", strings.Repeat("a", 65)); return err }},
		// Counted in letters, not bytes.
		{"label at the limit", true, func() error {
			_, err := AddLED(strings.Repeat("ñ", ledMaxLabelLen), "blue:status", "none")
			return err
		}},
		{"label over", false, func() error {
			_, err := AddLED(strings.Repeat("ñ", ledMaxLabelLen+1), "blue:status", "none")
			return err
		}},
	} {
		ops := ledFixture(t, systemUCI, "blue:status")
		err := tc.send()
		if (err == nil) != tc.ok {
			t.Errorf("%s: err = %v, want accepted = %v", tc.name, err, tc.ok)
		}
		if !tc.ok && len(*ops) != 0 {
			t.Errorf("%s reached the executor: %+v", tc.name, *ops)
		}
	}
}

// The card has a field for the name: what is typed there has to be saved.
func TestSetLEDsSavesTheName(t *testing.T) {
	named := systemUCI + "\nsystem.led_wan_port_link.name='WAN'"
	for _, tc := range []struct{ name, kind, value string }{
		{" Salón (izq.) ", "uci_set", "Salón (izq.)"},
		{"", "uci_delete", ""},
	} {
		ops := ledFixture(t, named)
		if _, _, err := SetLEDs([]LEDPatch{{Section: "led_wan_port_link", Name: &tc.name}}, nil); err != nil {
			t.Fatal(err)
		}
		i := slices.IndexFunc(*ops, func(op executor.Op) bool {
			return len(op.Args) > 0 && op.Args[0] == "system.led_wan_port_link.name"
		})
		if i < 0 {
			t.Fatalf("name %q was dropped: %+v", tc.name, *ops)
		}
		op := (*ops)[i]
		if op.Kind != tc.kind || (tc.value != "" && op.Args[1] != tc.value) {
			t.Errorf("name %q wrote %+v", tc.name, op)
		}
		if err := executor.Validate(op); err != nil {
			t.Errorf("executor refuses %+v: %v", op, err)
		}
	}
	ops := ledFixture(t, named)
	bad := "x'\nreboot"
	if _, _, err := SetLEDs([]LEDPatch{{Section: "led_wan_port_link", Name: &bad}}, nil); err == nil || len(*ops) != 0 {
		t.Errorf("a name with a quote was accepted: %+v", *ops)
	}
}
