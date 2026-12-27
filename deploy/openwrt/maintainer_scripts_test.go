package openwrt

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The postinst and prerm exist twice: package.sh writes the ones of the .ipk
// and the Makefile the ones the SDK puts in the .apk. The prerm forgot one of
// the two services the postinst enables (#1615), so these tests run both
// copies against init scripts that only record whether they are enabled.

// maintainerScripts returns the postinst and prerm of each packaging path, as
// the router runs them.
func maintainerScripts(t *testing.T) map[string]map[string]string {
	t.Helper()
	cut := func(file, start, end string) string {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		_, rest, ok := strings.Cut(string(raw), start+"\n")
		if !ok {
			t.Fatalf("%s: %q not found", file, start)
		}
		body, _, ok := strings.Cut(rest, "\n"+end+"\n")
		if !ok {
			t.Fatalf("%s: %q is not closed", file, start)
		}
		return body + "\n"
	}
	out := map[string]map[string]string{"package.sh": {}, "Makefile": {}}
	for _, name := range []string{"postinst", "prerm"} {
		tag := strings.ToUpper(name)
		out["package.sh"][name] = cut("package.sh", `cat > "$PKG_DIR/CONTROL/`+name+`" << '`+tag+`'`, tag)
		out["Makefile"][name] = strings.ReplaceAll(
			cut("netgrip/Makefile", "define Package/netgrip/"+name, "endef"), "$$", "$")
	}
	return out
}

// fakeRouter is a root with the two init scripts. Enabling one leaves a file
// in enabled/, disabling it removes the file.
type fakeRouter struct {
	t    *testing.T
	root string
}

func newFakeRouter(t *testing.T) fakeRouter {
	t.Helper()
	r := fakeRouter{t: t, root: t.TempDir()}
	for _, dir := range []string{"etc/init.d", "etc/config", "enabled"} {
		if err := os.MkdirAll(filepath.Join(r.root, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"netgrip", "netgrip-parental"} {
		mark := `"` + filepath.Join(r.root, "enabled", name) + `"`
		stubBinary(t, filepath.Join(r.root, "etc/init.d"), name,
			`case "$1" in enable) : > `+mark+` ;; disable) rm -f `+mark+` ;; esac`+"\n")
	}
	return r
}

// run executes a script with its absolute paths moved under the fake root and
// returns the services that are enabled afterwards.
func (r fakeRouter) run(script, pkgUpgrade string) []string {
	r.t.Helper()
	script = strings.NewReplacer("/etc/", r.root+"/etc/", "/usr/", r.root+"/usr/").Replace(script)
	cmd := exec.Command("sh", "-c", script)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "PKG_UPGRADE=" + pkgUpgrade}
	if out, err := cmd.CombinedOutput(); err != nil {
		r.t.Fatalf("script failed: %v\n%s", err, out)
	}
	entries, err := os.ReadDir(filepath.Join(r.root, "enabled"))
	if err != nil {
		r.t.Fatal(err)
	}
	var enabled []string
	for _, e := range entries {
		enabled = append(enabled, e.Name())
	}
	return enabled
}

var packagedServices = []string{"netgrip", "netgrip-parental"}

func TestRemovalDisablesEveryServiceTheInstallEnables(t *testing.T) {
	for name, scripts := range maintainerScripts(t) {
		t.Run(name, func(t *testing.T) {
			r := newFakeRouter(t)
			if got := r.run(scripts["postinst"], "0"); !slices.Equal(got, packagedServices) {
				t.Fatalf("enabled after the install: %v, want %v", got, packagedServices)
			}
			if got := r.run(scripts["prerm"], "0"); len(got) != 0 {
				t.Errorf("still enabled after the removal: %v", got)
			}
		})
	}
}

// opkg runs the prerm of the old package on upgrade too, so the postinst has
// to enable again whatever the prerm disabled.
func TestUpgradeLeavesEveryServiceEnabled(t *testing.T) {
	for name, scripts := range maintainerScripts(t) {
		t.Run(name, func(t *testing.T) {
			r := newFakeRouter(t)
			r.run(scripts["postinst"], "0")
			r.run(scripts["prerm"], "1")
			if got := r.run(scripts["postinst"], "1"); !slices.Equal(got, packagedServices) {
				t.Errorf("enabled after the upgrade: %v, want %v", got, packagedServices)
			}
		})
	}
}
