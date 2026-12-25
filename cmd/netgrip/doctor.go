package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/gnacho/netgrip/internal/modules"
)

// doctorCommand answers "can this router run NetGrip, and what is missing"
// without starting the panel or touching any setting (#949).
//
//	netgrip doctor           human readable
//	netgrip doctor --json    the full report
//	netgrip doctor --report  one line to paste into docs/HARDWARE_MATRIX.md
func doctorCommand(args []string) int {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print the full report as JSON")
	report := fs.Bool("report", false, "print the one-line field report")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	info := gatherDoctor()
	switch {
	case *asJSON:
		_ = json.NewEncoder(os.Stdout).Encode(info)
	case *report:
		fmt.Println(doctorReportLine(info))
	default:
		printDoctor(info)
	}
	if !info.SelfTest.AllOk {
		return 1
	}
	return 0
}

// doctorInfo is everything the command knows. Reads only: no uci commit, no
// service calls, no writes anywhere.
type doctorInfo struct {
	Model    string                 `json:"model"`
	Target   string                 `json:"target"`
	Arch     string                 `json:"arch"`
	OpenWrt  string                 `json:"openwrt"`
	Revision string                 `json:"revision,omitempty"`
	RAMMB    int                    `json:"ram_mb"`
	Version  string                 `json:"netgrip"`
	SelfTest modules.SelfTestResult `json:"self_test"`
	Missing  []string               `json:"missing_tools,omitempty"`
	// MissingDetail carries the same packages with their purpose and the
	// install command for this router. Missing stays as it was: anything
	// already reading missing_tools keeps working (#1275).
	MissingDetail []missingPackage  `json:"missing_packages,omitempty"`
	PM            string            `json:"package_manager,omitempty"`
	Packages      map[string]bool   `json:"packages,omitempty"`
	ExtraInfo     map[string]string `json:"extra,omitempty"`
}

// optionalTools are the packages the panel can use but does not require.
// Missing ones are reported, never treated as a fault.
var optionalTools = []string{"owut", "curl", "sqm-scripts", "nlbwmon", "etherwake", "traceroute", "dig", "qrencode"}

// optionalPackages are checked through opkg/apk when one is present.
var optionalPackages = []string{"owut", "curl", "sqm-scripts", "nlbwmon", "etherwake", "qrencode"}

// packagePurpose says what each optional package enables, so a missing one
// reads as a decision instead of a bare name somebody has to look up
// (#1275). A package with no entry here prints without a purpose rather
// than with an invented one.
var packagePurpose = map[string]string{
	"owut":        "firmware updates from the panel",
	"curl":        "release downloads on firmware without a working wget",
	"sqm-scripts": "queue management for bufferbloat",
	"nlbwmon":     "per-device traffic accounting",
	"etherwake":   "wake on LAN from the clients list",
	"qrencode":    "QR codes for guest Wi-Fi",
}

// missingPackage is one missing optional package with what it enables and
// the command that installs it on this router.
type missingPackage struct {
	Name    string `json:"name"`
	Purpose string `json:"purpose,omitempty"`
	// Install is the exact command for the package manager this firmware
	// has, empty when it has neither.
	Install string `json:"install,omitempty"`
	// Note explains an empty Install instead of leaving a blank column.
	Note string `json:"note,omitempty"`
}

// installCommand builds the install line for the detected package manager.
// The manager comes from the capabilities probe, which already resolves apk
// against opkg including the absolute-path fallbacks for a router where
// neither is on PATH.
func installCommand(pm, pkg string) (cmd, note string) {
	switch pm {
	case "apk":
		return "apk add " + pkg, ""
	case "opkg":
		return "opkg install " + pkg, ""
	default:
		// Vendor firmware with no manager: saying "install it" would be
		// advice nobody can follow, so say why there is no command.
		return "", "no package manager on this firmware"
	}
}

func missingPackages(names []string, pm string) []missingPackage {
	if len(names) == 0 {
		return nil
	}
	out := make([]missingPackage, 0, len(names))
	for _, name := range names {
		cmd, note := installCommand(pm, name)
		out = append(out, missingPackage{
			Name:    name,
			Purpose: packagePurpose[name],
			Install: cmd,
			Note:    note,
		})
	}
	return out
}

func gatherDoctor() doctorInfo {
	info := doctorInfo{
		Version:  version,
		Packages: map[string]bool{},
	}
	if data, err := os.ReadFile("/tmp/sysinfo/model"); err == nil {
		info.Model = strings.TrimSpace(string(data))
	}
	if info.Model == "" {
		info.Model = hostname()
	}
	release := readRelease()
	info.OpenWrt = release["DISTRIB_RELEASE"]
	info.Revision = release["DISTRIB_REVISION"]
	info.Target = release["DISTRIB_TARGET"]
	info.Arch = release["DISTRIB_ARCH"]
	info.RAMMB = ramMegabytes()
	info.SelfTest = *modules.RunSelfTest()
	for _, pkg := range optionalPackages {
		installed := packageInstalled(pkg)
		info.Packages[pkg] = installed
		if !installed {
			info.Missing = append(info.Missing, pkg)
		}
	}
	info.PM = modules.ProbeCapabilities().PM
	info.MissingDetail = missingPackages(info.Missing, info.PM)
	return info
}

func readRelease() map[string]string {
	out := map[string]string{}
	data, err := os.ReadFile("/etc/openwrt_release")
	if err != nil {
		return out
	}
	for _, line := range strings.Split(string(data), "\n") {
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		out[strings.TrimSpace(key)] = strings.Trim(strings.TrimSpace(value), "'\"")
	}
	return out
}

func ramMegabytes() int {
	data, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0
	}
	for _, line := range strings.Split(string(data), "\n") {
		if !strings.HasPrefix(line, "MemTotal:") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			return 0
		}
		kb, err := strconv.Atoi(fields[1])
		if err != nil {
			return 0
		}
		return kb / 1024
	}
	return 0
}

func packageInstalled(name string) bool {
	if _, err := exec.LookPath("apk"); err == nil {
		return exec.Command("apk", "info", "-e", name).Run() == nil
	}
	if _, err := exec.LookPath("opkg"); err == nil {
		return exec.Command("opkg", "list-installed", name).Run() == nil
	}
	return false
}

// doctorReportLine is the paste-ready field report: one line, fixed order,
// no values invented. A field that cannot be read says "unknown".
func doctorReportLine(info doctorInfo) string {
	model := orUnknown(info.Model)
	target := orUnknown(info.Target)
	arch := orUnknown(info.Arch)
	openwrt := orUnknown(info.OpenWrt)
	ram := "unknown"
	if info.RAMMB > 0 {
		ram = fmt.Sprintf("%d MB", info.RAMMB)
	}
	passed := 0
	for _, check := range info.SelfTest.Checks {
		if check.OK {
			passed++
		}
	}
	selfTest := fmt.Sprintf("%d/%d", passed, len(info.SelfTest.Checks))
	if len(info.SelfTest.Checks) == 0 {
		selfTest = "not run"
	}
	missing := "none"
	if len(info.Missing) > 0 {
		missing = strings.Join(info.Missing, ", ")
	}
	return fmt.Sprintf("model=%s target=%s arch=%s openwrt=%s ram=%s netgrip=%s selftest=%s missing=%s",
		model, target, arch, openwrt, ram, orUnknown(info.Version), selfTest, missing)
}

func orUnknown(value string) string {
	if strings.TrimSpace(value) == "" {
		return "unknown"
	}
	return value
}

func printDoctor(info doctorInfo) {
	fmt.Printf("router   %s\n", orUnknown(info.Model))
	fmt.Printf("openwrt  %s (%s, %s)\n", orUnknown(info.OpenWrt), orUnknown(info.Target), orUnknown(info.Arch))
	if info.RAMMB > 0 {
		fmt.Printf("ram      %d MB\n", info.RAMMB)
	} else {
		fmt.Println("ram      unknown")
	}
	fmt.Printf("netgrip  %s\n\n", orUnknown(info.Version))

	for _, check := range info.SelfTest.Checks {
		if check.Key == info.SelfTest.Problem {
			fmt.Printf("problem  %s\n\n", check.Detail)
		}
	}

	fmt.Println("checks")
	tw := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	for _, check := range info.SelfTest.Checks {
		state := "fail"
		switch {
		case check.OK:
			state = "ok"
		case check.Info:
			state = "unknown"
		}
		detail := check.Detail
		if check.Because != "" {
			detail += " (because of " + check.Because + ")"
		}
		fmt.Fprintf(tw, "  %s\t%s\t%s\n", check.Key, state, detail)
	}
	_ = tw.Flush()

	fmt.Println("\ntools")
	tools := info.SelfTest.Tools
	fmt.Printf("  ping=%v traceroute=%v nslookup=%v dig=%v\n", tools.Ping, tools.Traceroute, tools.Nslookup, tools.Dig)

	if len(info.MissingDetail) > 0 {
		fmt.Println("\noptional packages not installed (the panel works without them)")
		mw := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		for _, pkg := range info.MissingDetail {
			action := pkg.Install
			if action == "" {
				action = pkg.Note
			}
			fmt.Fprintf(mw, "  %s\t%s\t%s\n", pkg.Name, pkg.Purpose, action)
		}
		_ = mw.Flush()
	}
	if !info.SelfTest.AllOk {
		fmt.Println("\nsome checks failed: the report says which and what came back")
	}
}
