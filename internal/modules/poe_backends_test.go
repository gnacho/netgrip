package modules

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Shape of realtek-poe's ubus_poe_info_cb.
const poeInfoSample = `{"firmware":"v17.1","mcu":"ST Micro ST32F100","budget":65.0,"consumption":7.4,"ports":{
"lan10":{"priority":2,"mode":"PoE+","status":"Searching"},
"lan2":{"priority":2,"mode":"PoE+","status":"Delivering power","consumption":7.4},
"lan1":{"priority":2,"status":"Disabled"}}}`

// Shape of ethtool's netlink/pse-pd.c.
const showPSESample = `
PSE attributes for lan1:
Clause 33 PSE Admin State: enabled
Clause 33 PSE Power Detection Status: delivering power
Clause 33 PSE Power Class: 4
Clause 33 PSE Actual Power: 6350
Clause 33 PSE Available Power Limit: 30000

PSE attributes for lan2:
Clause 33 PSE Admin State: disabled
Clause 33 PSE Power Detection Status: disabled
`

func TestParsePoEDaemon(t *testing.T) {
	p := &PoEProbe{}
	parsePoEDaemon(p, []byte(poeInfoSample))
	if !p.Applicable || p.TotalBudgetW != 65 || p.UsedW != 7.4 || len(p.Ports) != 3 {
		t.Fatalf("probe = %+v", p)
	}
	want := []PoEPort{
		{Name: "lan1", Status: "disabled"},
		{Name: "lan2", Status: "delivering", Enabled: true, PowerW: 7.4},
		{Name: "lan10", Status: "searching", Enabled: true},
	}
	for i := range want {
		if p.Ports[i] != want[i] {
			t.Errorf("port %d = %+v, want %+v", i, p.Ports[i], want[i])
		}
	}
}

func TestParsePoEKernel(t *testing.T) {
	p := &PoEProbe{}
	parsePoEKernel(p, showPSESample)
	if !p.Applicable || p.UsedW != 6.35 || len(p.Ports) != 2 {
		t.Fatalf("probe = %+v", p)
	}
	if want := (PoEPort{Name: "lan1", Status: "delivering", Enabled: true, PowerW: 6.35, Class: "4"}); p.Ports[0] != want {
		t.Errorf("lan1 = %+v, want %+v", p.Ports[0], want)
	}
	if want := (PoEPort{Name: "lan2", Status: "disabled"}); p.Ports[1] != want {
		t.Errorf("lan2 = %+v, want %+v", p.Ports[1], want)
	}
	none := &PoEProbe{}
	if parsePoEKernel(none, "\n"); none.Applicable {
		t.Error("a device without PSE ports must not show the card")
	}
}

// fakePoETools puts scripts on PATH and returns the log of their calls.
func fakePoETools(t *testing.T, scripts map[string]string) func() string {
	t.Helper()
	dir := t.TempDir()
	log := filepath.Join(dir, "log")
	for name, body := range scripts {
		script := "#!/bin/sh\necho \"" + name + " $*\" >> " + log + "\nS=" + dir + "/state\n" + body
		if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	t.Setenv("NETGRIP_UBUS_NATIVE", "0")
	return func() string { b, _ := os.ReadFile(log); return string(b) }
}

func TestSetPoEPortThroughTheDaemon(t *testing.T) {
	old := poeSettleTimeout
	poeSettleTimeout = 0
	t.Cleanup(func() { poeSettleTimeout = old })
	log := fakePoETools(t, map[string]string{"ubus": `case "$3" in
manage) case "$4" in *lan1*) echo Disabled > $S;; esac;;
info) echo "{\"budget\":65,\"ports\":{\"lan1\":{\"status\":\"$(cat $S 2>/dev/null || echo Searching)\"},\"lan2\":{\"status\":\"Searching\"}}}";;
esac`})
	if err := SetPoEPort("lan1", false); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(log(), `ubus call poe manage {"enable":false,"port":"lan1"}`) {
		t.Fatalf("calls:\n%s", log())
	}
	// The daemon says OK and does nothing for a port it does not manage.
	if err := SetPoEPort("lan2", false); err == nil {
		t.Error("a port that did not change must be an error")
	}
	if err := SetPoEPort("lan9", false); err == nil {
		t.Error("an unknown port must be an error")
	}
}

func TestSetPoEPortThroughTheKernel(t *testing.T) {
	log := fakePoETools(t, map[string]string{
		"ubus":    "exit 4\n",
		"ethtool": "[ \"$1\" = --show-pse ] && cat <<'E'\n" + showPSESample + "E\nexit 0\n",
	})
	if err := SetPoEPort("lan2", true); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(log(), "ethtool --set-pse lan2 c33-pse-admin-control enable") {
		t.Fatalf("calls:\n%s", log())
	}
}

func TestPoECrontabReplacesTheSchedule(t *testing.T) {
	before := "0 4 * * * /usr/bin/other\n" +
		"00 23 * * * /bin/sh -c 'echo disable > /sys/class/net/lan1/device/of_node/poe/status 2>/dev/null || poe-util disable lan1 2>/dev/null'\n" +
		"# netgrip-netgrip-poe-off-lan1\n" +
		"30 22 * * * /bin/sh -c 'echo disable > /sys/class/net/lan1/device/of_node/poe/status 2>/dev/null || poe-util disable lan1 2>/dev/null'\n" +
		"# netgrip-netgrip-poe-off-lan10\n" +
		"15 21 * * * /usr/sbin/netgrip poe lan10 off\n"
	kept := "0 4 * * * /usr/bin/other\n# netgrip-netgrip-poe-off-lan10\n15 21 * * * /usr/sbin/netgrip poe lan10 off\n"
	first := poeCrontab(before, PoESchedule{Port: "lan1", OnTime: "07:00", OffTime: "23:30"})
	if want := kept + "# netgrip-netgrip-poe-on-lan1\n00 07 * * * /usr/sbin/netgrip poe lan1 on\n" +
		"# netgrip-netgrip-poe-off-lan1\n30 23 * * * /usr/sbin/netgrip poe lan1 off\n"; first != want {
		t.Errorf("got:\n%s\nwant:\n%s", first, want)
	}
	if got := poeCrontab(first, PoESchedule{Port: "lan1"}); got != kept {
		t.Errorf("clearing the schedule left:\n%s", got)
	}
}

// Blank lines between entries are somebody's layout, and the cron card relies
// on one to keep a leftover comment apart from the next task. Setting the
// same schedule again must not pile them up either.
func TestPoECrontabKeepsBlankLines(t *testing.T) {
	sched := PoESchedule{Port: "lan1", OnTime: "07:00"}
	entry := "# netgrip-netgrip-poe-on-lan1\n00 07 * * * /usr/sbin/netgrip poe lan1 on\n"
	first := poeCrontab("\n0 4 * * * /usr/bin/a\n\n0 5 * * * /usr/bin/b\n\n", sched)
	if want := "0 4 * * * /usr/bin/a\n\n0 5 * * * /usr/bin/b\n" + entry; first != want {
		t.Errorf("got:\n%q\nwant:\n%q", first, want)
	}
	if again := poeCrontab(first, sched); again != first {
		t.Errorf("the same schedule twice changed the crontab:\n%q\nwas:\n%q", again, first)
	}
	for _, empty := range []string{"", "\n", "\n\n"} {
		if got := poeCrontab(empty, sched); got != entry {
			t.Errorf("from %q got:\n%q\nwant:\n%q", empty, got, entry)
		}
	}
}

// UCI paths have three parts at most. The ones with four were refused by uci
// and the panel answered "applied" without saving anything.
func TestPortKeysAreValidUCIPaths(t *testing.T) {
	for _, key := range []string{poeUCIKey("lan1"), portNoteKey("lan-1.20")} {
		if n := strings.Count(key+".option", "."); n != 2 {
			t.Errorf("%s.option has %d dots, want 2", key, n)
		}
	}
}
