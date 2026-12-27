package modules

import (
	"fmt"
	"os/exec"
	"regexp"
	"strings"

	"github.com/gnacho/netgrip/internal/executor"
)

// Every package in the feeds, for the "all packages" tab. The catalog in
// packages.go is a curated list of services the panel drives; this is the
// long tail: anything the firmware offers that is not part of the base system.
//
// Two rules keep it from being a footgun:
//   - the search runs on the router, not by shipping 11k names to the browser;
//   - install and remove go through the same deny list as upgrades, so a
//     package that would brick a running router (kernel, network core, TLS)
//     never reaches apk/opkg from here.

// PkgResult is one row of the search.
type PkgResult struct {
	Name        string `json:"name"`
	Version     string `json:"version,omitempty"`
	Installed   bool   `json:"installed"`
	InstalledV  string `json:"installed_version,omitempty"`
	Description string `json:"description,omitempty"`
	// Denied: matches the base-system list; the button is shown disabled.
	Denied bool `json:"denied"`
}

// PkgSearch is the search answer plus the totals a header needs.
type PkgSearch struct {
	Query   string      `json:"query"`
	Results []PkgResult `json:"results"`
	// Total is how many the feed has for the query, before the cap.
	Total int `json:"total"`
	// Truncated: results were cut at the cap.
	Truncated bool `json:"truncated"`
	// Installed is the count of installed packages on the router.
	Installed int `json:"installed"`
}

const pkgSearchCap = 80

var reShellSafe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9+_.-]{0,63}$`)

func pkgManager() string {
	if _, err := exec.LookPath("apk"); err == nil {
		return "apk"
	}
	return "opkg"
}

// installedSet returns the installed package names, read once per call.
func installedSet() map[string]bool {
	out := map[string]bool{}
	if pkgManager() == "apk" {
		raw, err := probeOutput("apk", "info")
		if err == nil {
			for _, line := range strings.Split(string(raw), "\n") {
				name := strings.TrimSpace(line)
				if name == "" {
					continue
				}
				// `apk info` prints bare names, so nothing is normally cut.
				// pkgBaseName only strips a tail that ends in an -r<N>
				// release ("nginx-1.24.0-r1" -> nginx).
				out[pkgBaseName(name)] = true
			}
		}
		return out
	}
	raw, _ := probeOutput("opkg", "list-installed")
	for _, line := range strings.Split(string(raw), "\n") {
		f := strings.Fields(line)
		if len(f) >= 2 {
			out[f[0]] = true
		}
	}
	return out
}

// reApkVersioned matches an apk id that carries a version with a release:
// "<name>-<version>-r<release>". The version starts with a digit and has no
// dash of its own, so the name is everything before it. Not every version
// has a release (luci-base-26.359.59429~796b9c6): such an id comes back
// whole rather than risk cutting a real name that ends in a number.
var reApkVersioned = regexp.MustCompile(`^(.+)-[0-9][^-]*-r[0-9]+$`)

// pkgBaseName strips the version from an apk package id. An id without one
// comes back whole: cutting at the first "-<digit>" ate part of real names
// (libpcre2-16, kmod-nls-iso8859-1, kmod-8021q), with or without a version
// behind them (#1593).
func pkgBaseName(id string) string {
	if m := reApkVersioned.FindStringSubmatch(id); m != nil {
		return m[1]
	}
	return id
}

// SearchPackages looks a term up in the feeds. An empty term lists the
// installed ones, which is the useful first screen: what is already here.
func SearchPackages(query string) *PkgSearch {
	res := &PkgSearch{Query: query, Results: []PkgResult{}}
	installed := installedSet()
	res.Installed = len(installed)

	q := strings.TrimSpace(query)
	if q == "" {
		for name := range installed {
			res.Results = append(res.Results, PkgResult{Name: name, Installed: true, Denied: pkgDenied(name)})
		}
		sortPkgResults(res.Results)
		if len(res.Results) > pkgSearchCap {
			res.Results = res.Results[:pkgSearchCap]
			res.Truncated = true
		}
		res.Total = len(installed)
		return res
	}

	if !reShellSafe.MatchString(q) {
		return res
	}

	var raw []byte
	var err error
	if pkgManager() == "apk" {
		raw, err = probeOutput("apk", "search", "-q", q)
	} else {
		raw, err = probeOutput("opkg", "list", q)
	}
	if err != nil {
		return res
	}

	seen := map[string]bool{}
	for _, line := range strings.Split(string(raw), "\n") {
		name := strings.TrimSpace(line)
		if name == "" {
			continue
		}
		if pkgManager() == "opkg" {
			f := strings.Fields(name)
			if len(f) == 0 {
				continue
			}
			name = f[0]
		}
		if seen[name] {
			continue
		}
		seen[name] = true
		res.Results = append(res.Results, PkgResult{
			Name:      name,
			Installed: installed[name],
			Denied:    pkgDenied(name),
		})
	}
	res.Total = len(res.Results)
	sortPkgResults(res.Results)
	if len(res.Results) > pkgSearchCap {
		res.Results = res.Results[:pkgSearchCap]
		res.Truncated = true
	}
	return res
}

// sortPkgResults puts installed first, then alphabetical: what you have is
// what you look for most.
func sortPkgResults(rs []PkgResult) {
	for i := 1; i < len(rs); i++ {
		for j := i; j > 0; j-- {
			a, b := rs[j-1], rs[j]
			if lessPkg(a, b) {
				break
			}
			rs[j-1], rs[j] = rs[j], rs[j-1]
		}
	}
}

func lessPkg(a, b PkgResult) bool {
	if a.Installed != b.Installed {
		return a.Installed
	}
	return a.Name < b.Name
}

// pkgDenied reports whether a package is on the never-touch list. It is the
// inverse of pkgAllowed, which upgrades already use.
func pkgDenied(name string) bool {
	return !pkgAllowed(name)
}

// InstallPackageAny installs one package from the feeds. It refuses anything
// on the deny list and anything that does not look like a package name, so the
// endpoint cannot be used to run arbitrary apk arguments.
func InstallPackageAny(name string) error {
	if !rePkgName.MatchString(name) {
		return fmt.Errorf("invalid package name")
	}
	if pkgDenied(name) {
		return fmt.Errorf("this package is part of the base system and cannot be installed from here")
	}
	if err := takePackageTurn(); err != nil {
		return err
	}
	defer releasePackageTurn()
	if err := executor.Run(executor.Op{Kind: "pkg_add", Args: []string{name}}); err != nil {
		return err
	}
	restartNetworkIfProtoStale()
	return nil
}

// RemovePackageAny uninstalls one package. Same guards as install.
func RemovePackageAny(name string) error {
	if !rePkgName.MatchString(name) {
		return fmt.Errorf("invalid package name")
	}
	if pkgDenied(name) {
		return fmt.Errorf("this package is part of the base system and cannot be removed from here")
	}
	if err := takePackageTurn(); err != nil {
		return err
	}
	defer releasePackageTurn()
	return executor.Run(executor.Op{Kind: "pkg_del", Args: []string{name}})
}
