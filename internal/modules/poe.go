package modules

import (
	"cmp"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gnacho/netgrip/internal/executor"
	"github.com/gnacho/netgrip/internal/ubus"
)

type PoEPort struct {
	Name        string  `json:"name"`
	Enabled     bool    `json:"enabled"`
	PowerW      float64 `json:"power_w"`
	Class       string  `json:"class"`
	Status      string  `json:"status"`
	ScheduleOn  string  `json:"schedule_on"`
	ScheduleOff string  `json:"schedule_off"`
}

type PoEProbe struct {
	Applicable   bool      `json:"applicable"`
	TotalBudgetW float64   `json:"total_budget_w"`
	UsedW        float64   `json:"used_w"`
	Ports        []PoEPort `json:"ports"`

	backend poeBackend
}

// poeBackend is the interface a switch offers for its PoE controller.
type poeBackend int

const (
	poeLegacy poeBackend = iota // sysfs or poe-util
	poeDaemon                   // realtek-poe, the ubus object "poe"
	poeKernel                   // a kernel PSE driver, through ethtool
)

// ProbePoE tries the two interfaces OpenWrt has for PoE switches first
// (#1487), then the older vendor ones.
func ProbePoE() *PoEProbe {
	p := &PoEProbe{Ports: []PoEPort{}}
	if raw, err := ubus.Call("poe", "info"); err == nil {
		parsePoEDaemon(p, raw)
	}
	if !p.Applicable {
		// netifd only reports PSE after 25.12, ethtool does in both.
		if out, err := deadlineOutput("ethtool", "--show-pse", "*"); err == nil {
			parsePoEKernel(p, string(out))
		}
	}
	if !p.Applicable {
		probePoELegacy(p)
	}
	for i := range p.Ports {
		key := poeUCIKey(p.Ports[i].Name)
		p.Ports[i].ScheduleOn = uciGet(key + ".schedule_on")
		p.Ports[i].ScheduleOff = uciGet(key + ".schedule_off")
	}
	return p
}

func (p *PoEProbe) port(name string) (PoEPort, bool) {
	for _, pp := range p.Ports {
		if pp.Name == name {
			return pp, true
		}
	}
	return PoEPort{}, false
}

// parsePoEDaemon reads `ubus call poe info` from realtek-poe.
func parsePoEDaemon(p *PoEProbe, raw []byte) {
	var info struct {
		Budget      float64 `json:"budget"`
		Consumption float64 `json:"consumption"`
		Ports       map[string]struct {
			Status      string  `json:"status"`
			Consumption float64 `json:"consumption"`
		} `json:"ports"`
	}
	if json.Unmarshal(raw, &info) != nil || len(info.Ports) == 0 {
		return
	}
	p.Applicable, p.backend = true, poeDaemon
	p.TotalBudgetW, p.UsedW = info.Budget, info.Consumption
	for name, port := range info.Ports {
		status := poeStatus(port.Status)
		p.Ports = append(p.Ports, PoEPort{Name: name, Status: status, Enabled: status != "disabled", PowerW: port.Consumption})
	}
	slices.SortFunc(p.Ports, func(a, b PoEPort) int { return comparePortNames(a.Name, b.Name) })
}

// comparePortNames puts lan2 before lan10.
func comparePortNames(a, b string) int {
	na, nb := strings.TrimRight(a, "0123456789"), strings.TrimRight(b, "0123456789")
	if na == nb {
		ia, _ := strconv.Atoi(a[len(na):])
		ib, _ := strconv.Atoi(b[len(nb):])
		return cmp.Compare(ia, ib)
	}
	return cmp.Compare(a, b)
}

// parsePoEKernel reads `ethtool --show-pse '*'`, which prints one block per
// port with a PSE controller and nothing for the rest. Power is in mW.
func parsePoEKernel(p *PoEProbe, out string) {
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if name, ok := strings.CutPrefix(line, "PSE attributes for "); ok {
			p.Ports = append(p.Ports, PoEPort{Name: strings.TrimSuffix(name, ":")})
			continue
		}
		key, value, ok := strings.Cut(line, ": ")
		if !ok || len(p.Ports) == 0 {
			continue
		}
		pp := &p.Ports[len(p.Ports)-1]
		switch strings.TrimPrefix(strings.TrimPrefix(key, "Clause 33 PSE "), "PoDL PSE ") {
		case "Admin State":
			pp.Enabled = value == "enabled"
		case "Power Detection Status":
			pp.Status = poeStatus(value)
		case "Power Class":
			pp.Class = value
		case "Actual Power":
			if mw, err := strconv.ParseFloat(value, 64); err == nil {
				pp.PowerW = mw / 1000
				p.UsedW += pp.PowerW
			}
		}
	}
	if len(p.Ports) > 0 {
		p.Applicable, p.backend = true, poeKernel
	}
}

// poeStatus folds the wording of each source into one word the panel can
// translate. Anything it does not know is passed on as it came.
func poeStatus(s string) string {
	switch l := strings.ToLower(s); l {
	case "delivering power":
		return "delivering"
	case "requesting power":
		return "requesting"
	case "other fault", "otherfault", "error":
		return "fault"
	default:
		return l
	}
}

// probePoELegacy reads the vendor interfaces.
func probePoELegacy(p *PoEProbe) {
	budgetPath := "/sys/class/hwmon/poe/budget_milliwatts"
	if data, err := os.ReadFile(budgetPath); err == nil {
		if v, err := strconv.ParseFloat(strings.TrimSpace(string(data)), 64); err == nil {
			p.TotalBudgetW = v / 1000
			p.Applicable = true
			return
		}
	}

	if out, err := deadlineOutput("poe-util", "status"); err == nil {
		parsePoeUtilStatus(p, string(out))
		return
	}

	for _, name := range bridgePortList() {
		poePath := "/sys/class/net/" + name + "/device/of_node/poe"
		if _, err := os.Stat(poePath); err != nil {
			continue
		}
		p.Applicable = true
		pp := PoEPort{Name: name}
		if data, err := os.ReadFile(poePath + "/status"); err == nil {
			pp.Status = strings.TrimSpace(string(data))
			pp.Enabled = pp.Status != "disabled"
		}
		if data, err := os.ReadFile(poePath + "/power_milliwatts"); err == nil {
			if v, err := strconv.ParseFloat(strings.TrimSpace(string(data)), 64); err == nil {
				pp.PowerW = v / 1000
				p.UsedW += pp.PowerW
			}
		}
		p.Ports = append(p.Ports, pp)
	}
}

func parsePoeUtilStatus(p *PoEProbe, output string) {
	p.Applicable = true
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		parts := strings.Fields(line)
		if len(parts) < 3 {
			continue
		}
		if strings.Contains(line, "Total Power Budget") {
			for _, f := range parts {
				if v, err := strconv.ParseFloat(f, 64); err == nil && v > 10 {
					p.TotalBudgetW = v
					break
				}
			}
			continue
		}
		pp := PoEPort{Name: parts[0]}
		pp.Status = parts[1]
		pp.Enabled = pp.Status != "Disabled" && pp.Status != "off"
		for _, f := range parts {
			if v, err := strconv.ParseFloat(strings.TrimSuffix(f, "W"), 64); err == nil && v > 0 && v < 100 {
				pp.PowerW = v
				p.UsedW += v
				break
			}
		}
		p.Ports = append(p.Ports, pp)
	}
}

// poeSettleTimeout bounds the wait for realtek-poe to report a change: it
// polls the controller every couple of seconds.
var poeSettleTimeout = 8 * time.Second

// SetPoEPort turns the power of one port on or off until the next change or
// reboot. The panel, the watchdog and the schedule (through `netgrip poe`)
// all end up here.
func SetPoEPort(port string, on bool) error {
	probe := ProbePoE()
	known, ok := probe.port(port)
	if !ok {
		return fmt.Errorf("%q is not a PoE port", port)
	}
	port = known.Name // from the probe, not from the request
	action := "disable"
	if on {
		action = "enable"
	}
	switch probe.backend {
	case poeDaemon:
		arg, _ := json.Marshal(map[string]any{"port": port, "enable": on})
		if out, err := deadlineCombined(deadlineAction, "ubus", "call", "poe", "manage", string(arg)); err != nil {
			return &poeCycleError{port: port, out: string(out), err: err}
		}
		// The daemon answers OK for a port it does not manage, so the only
		// proof is the state it reports afterwards.
		for deadline := time.Now().Add(poeSettleTimeout); ; time.Sleep(500 * time.Millisecond) {
			if pp, ok := ProbePoE().port(port); ok && pp.Enabled == on {
				return nil
			}
			if time.Now().After(deadline) {
				return fmt.Errorf("port %s did not change: check that it is enabled in /etc/config/poe", port)
			}
		}
	case poeKernel:
		if out, err := deadlineCombined(deadlineAction, "ethtool", "--set-pse", port, "c33-pse-admin-control", action); err != nil {
			return &poeCycleError{port: port, out: strings.TrimSpace(string(out)), err: err}
		}
		return nil
	}
	if os.WriteFile("/sys/class/net/"+port+"/device/of_node/poe/status", []byte(action), 0o644) == nil {
		return nil
	}
	if out, err := deadlineCombined(deadlineAction, "poe-util", action, port); err != nil {
		return &poeCycleError{port: port, out: string(out), err: err}
	}
	return nil
}

type PoESchedule struct {
	Port    string `json:"port"`
	OnTime  string `json:"on_time"`
	OffTime string `json:"off_time"`
}

// rePoEScheduleTime matches the HH:MM value the UI sends (input type=time).
var rePoEScheduleTime = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)

// rePoEPortName keeps a port name that ends up in the crontab to plain words.
var rePoEPortName = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// poeCronSchedule converts an "HH:MM" time into the five-field crontab
// schedule crond expects. The value used to be written verbatim, and crond
// silently discarded the entry, so PoE schedules never ran.
func poeCronSchedule(hhmm string) string {
	h, m, _ := strings.Cut(hhmm, ":")
	return m + " " + h + " * * *"
}

func SetPoESchedule(sched PoESchedule) (*PoEProbe, error) {
	if sched.Port == "" {
		return nil, nil
	}
	if sched.OnTime != "" && !rePoEScheduleTime.MatchString(sched.OnTime) {
		return nil, fmt.Errorf("invalid on_time %q (want HH:MM)", sched.OnTime)
	}
	if sched.OffTime != "" && !rePoEScheduleTime.MatchString(sched.OffTime) {
		return nil, fmt.Errorf("invalid off_time %q (want HH:MM)", sched.OffTime)
	}
	if _, ok := ProbePoE().port(sched.Port); !ok || !rePoEPortName.MatchString(sched.Port) {
		return nil, fmt.Errorf("%q is not a PoE port", sched.Port)
	}
	key := poeUCIKey(sched.Port)
	if err := ensurePoESection(sched.Port); err != nil {
		return nil, err
	}

	ops := []executor.Op{
		{Kind: "uci_set", Args: []string{key + ".schedule_on", sched.OnTime}},
		{Kind: "uci_set", Args: []string{key + ".schedule_off", sched.OffTime}},
		{Kind: "uci_commit", Args: []string{"netgrip"}},
	}
	if err := executor.Apply(ops, nil); err != nil {
		return nil, err
	}
	if err := applyPoESchedule(sched); err != nil {
		return nil, err
	}

	return ProbePoE(), nil
}

func applyPoESchedule(sched PoESchedule) error {
	data, err := os.ReadFile(cronRootPath)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if err := writeCronRoot(poeCrontab(string(data), sched)); err != nil {
		return err
	}
	_, _ = deadlineCombined(deadlineAction, "/etc/init.d/cron", "restart")
	return nil
}

// poeCrontab returns the crontab with the schedule of one port replaced. An
// empty time leaves no entry behind.
func poeCrontab(content string, sched PoESchedule) string {
	key := sanitizeUCIKey(sched.Port)
	markers := []string{"# netgrip-netgrip-poe-on-" + key, "# netgrip-netgrip-poe-off-" + key}
	// Versions up to 0.92 dropped only the marker when a schedule changed, so
	// the old command stayed and kept running.
	orphan := " > /sys/class/net/" + sched.Port + "/device/of_node/poe/status "
	// Blank lines stay where they are, apart from the leading and trailing
	// ones: the cron card puts one before each task so that it does not pick
	// up the comment left above it.
	var out []string
	for _, l := range strings.Split(strings.TrimRight(content, "\n"), "\n") {
		if (l == "" && len(out) == 0) || slices.Contains(markers, l) || strings.Contains(l, orphan) || strings.Contains(l, " "+netgripBin+" poe "+sched.Port+" ") {
			continue
		}
		out = append(out, l)
	}
	for i, at := range []string{sched.OnTime, sched.OffTime} {
		if at != "" {
			out = append(out, markers[i], poeCronSchedule(at)+" "+netgripBin+" poe "+sched.Port+" "+[]string{"on", "off"}[i])
		}
	}
	return strings.Join(out, "\n") + "\n"
}

const netgripBin = "/usr/sbin/netgrip"
