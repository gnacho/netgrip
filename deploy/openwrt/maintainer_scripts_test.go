package openwrt

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The postinst and prerm exist twice: package.sh writes the ones of the .ipk
// and the Makefile the ones the SDK puts in the .apk, and the prerm has a
// third copy in the feed package. The prerm forgot one of the two services the
// postinst enables (#1615), so these tests run both copies against a fake
// root: the real netgrip-parental, stubs that only record whether they are
// enabled for the other two, and an nft that keeps its tables as files.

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

// fakeRouter is a root with the three init scripts of the package. Enabling
// one leaves a file in enabled/, disabling it removes the file.
type fakeRouter struct {
	t    *testing.T
	root string
}

func newFakeRouter(t *testing.T) fakeRouter {
	t.Helper()
	r := fakeRouter{t: t, root: t.TempDir()}
	for _, dir := range []string{"etc/init.d", "etc/config", "etc/netgrip", "enabled", "tables", "bin"} {
		if err := os.MkdirAll(filepath.Join(r.root, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	r.write("etc/rc.common", rcCommon)
	r.install(parentalInit, "netgrip-parental")
	// The panel is still there for two checks after its stop.
	for name, stop := range map[string]string{"netgrip": "echo 12 > /running", "webdav": ":"} {
		stubBinary(t, filepath.Join(r.root, "etc/init.d"), name, r.rooted(
			`case "$1" in enable) : > /enabled/`+name+` ;; disable) rm -f /enabled/`+name+` ;; stop) `+stop+` ;; esac`+"\n"))
	}
	bin := filepath.Join(r.root, "bin")
	stubBinary(t, bin, "nft", r.rooted(fakeNft))
	stubBinary(t, bin, "pidof", r.rooted(`[ -s /running ] || exit 1
read -r n < /running
n=${n#?}
if [ -n "$n" ]; then echo "$n" > /running; else : > /running; fi
`))
	stubBinary(t, bin, "sleep", "")
	return r
}

// rooted moves the absolute paths of a script under the fake root.
func (r fakeRouter) rooted(script string) string {
	var pairs []string
	for _, path := range []string{"/etc/", "/usr/", "/enabled/", "/tables", "/running"} {
		pairs = append(pairs, path, r.root+path)
	}
	return strings.NewReplacer(pairs...).Replace(script)
}

func (r fakeRouter) write(name, body string) {
	r.t.Helper()
	if err := os.WriteFile(filepath.Join(r.root, name), []byte(r.rooted(body)), 0o755); err != nil {
		r.t.Fatal(err)
	}
}

func (r fakeRouter) install(file, name string) {
	r.t.Helper()
	raw, err := os.ReadFile(file)
	if err != nil {
		r.t.Fatal(err)
	}
	r.write("etc/init.d/"+name, string(raw))
}

func (r fakeRouter) has(name string) bool {
	_, err := os.Stat(filepath.Join(r.root, name))
	return err == nil
}

func (r fakeRouter) list(dir string) []string {
	r.t.Helper()
	entries, err := os.ReadDir(filepath.Join(r.root, dir))
	if err != nil {
		r.t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

// run executes a script with its absolute paths moved under the fake root and
// returns the services that are enabled afterwards.
func (r fakeRouter) run(script, pkgUpgrade string) []string {
	r.t.Helper()
	cmd := exec.Command("sh", "-c", r.rooted(script))
	cmd.Env = []string{"PATH=" + filepath.Join(r.root, "bin") + ":" + os.Getenv("PATH"), "PKG_UPGRADE=" + pkgUpgrade}
	if out, err := cmd.CombinedOutput(); err != nil {
		r.t.Fatalf("script failed: %v\n%s", err, out)
	}
	return r.list("enabled")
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

// loadedRouter has the package installed and in use: a parental window, a
// quota, a MAC access list and WebDAV, next to a table that is not ours.
func loadedRouter(t *testing.T, postinst string) fakeRouter {
	t.Helper()
	r := newFakeRouter(t)
	r.write("etc/netgrip/parental.nft", "table inet netgrip {\n}\n")
	r.run(postinst, "0")
	r.run("/etc/init.d/webdav enable", "0")
	for _, table := range loadedTables {
		r.write("tables/"+table, "")
	}
	return r
}

var loadedTables = []string{"bridge.netgrip_acl", "inet.fw4", "inet.netgrip", "inet.netgrip_quota", "netdev.netgrip_acl"}

func TestRemovalUnloadsTheTablesAndDisablesWebDAV(t *testing.T) {
	for name, scripts := range maintainerScripts(t) {
		t.Run(name, func(t *testing.T) {
			r := loadedRouter(t, scripts["postinst"])
			if got := r.run(scripts["prerm"], "0"); len(got) != 0 {
				t.Errorf("still enabled after the removal: %v", got)
			}
			if got := r.list("tables"); !slices.Equal(got, []string{"inet.fw4"}) {
				t.Errorf("tables after the removal: %v, want only inet.fw4", got)
			}
		})
	}
}

func TestUpgradeKeepsTheTablesAndWebDAV(t *testing.T) {
	for name, scripts := range maintainerScripts(t) {
		t.Run(name, func(t *testing.T) {
			r := loadedRouter(t, scripts["postinst"])
			r.run(scripts["prerm"], "1")
			if got := r.list("tables"); !slices.Equal(got, loadedTables) {
				t.Errorf("tables while the package is replaced: %v, want %v", got, loadedTables)
			}
			want := append(slices.Clone(packagedServices), "webdav")
			if got := r.run(scripts["postinst"], "1"); !slices.Equal(got, want) {
				t.Errorf("enabled after the upgrade: %v, want %v", got, want)
			}
			if got := r.list("tables"); !slices.Equal(got, loadedTables) {
				t.Errorf("tables after the upgrade: %v, want %v", got, loadedTables)
			}
		})
	}
}

func TestInstallLoadsTheParentalTableUnlessSuspended(t *testing.T) {
	for name, scripts := range maintainerScripts(t) {
		for _, suspended := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/suspended=%v", name, suspended), func(t *testing.T) {
				r := newFakeRouter(t)
				r.write("etc/netgrip/parental.nft", "table inet netgrip {\n}\n")
				if suspended {
					r.write("etc/netgrip/restrictions-suspended", "")
				}
				r.run(scripts["postinst"], "0")
				if got := r.has("tables/inet.netgrip"); got == suspended {
					t.Errorf("parental table loaded = %v", got)
				}
			})
		}
	}
}

// The feed package is the third place the removal step lives, and it had
// none: removing it left the quota and ACL tables loaded until a reboot
// (#1705).
func feedPrerm(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile("../feed-packages/netgrip/Makefile")
	if err != nil {
		t.Fatal(err)
	}
	_, rest, ok := strings.Cut(string(raw), "define Package/netgrip/prerm\n")
	if !ok {
		t.Fatal("the feed package has no prerm")
	}
	body, _, ok := strings.Cut(rest, "\nendef\n")
	if !ok {
		t.Fatal("the feed package prerm is not closed")
	}
	return strings.ReplaceAll(body+"\n", "$$", "$")
}

// Copied from the release package on purpose: one removal step and three
// copies, so the thing worth testing is that they agree.
func TestTheFeedPrermMatchesTheReleaseOne(t *testing.T) {
	if got, want := feedPrerm(t), maintainerScripts(t)["Makefile"]["prerm"]; got != want {
		t.Errorf("the feed prerm drifted from the release one:\n got:\n%s\nwant:\n%s", got, want)
	}
}

func TestTheFeedRemovalUnloadsTheTablesButNotOnUpgrade(t *testing.T) {
	for _, tc := range []struct {
		name        string
		upgrade     string
		wantTables  []string
		wantEnabled []string
	}{
		{"removal", "0", []string{"inet.fw4"}, nil},
		{"upgrade", "1", loadedTables, []string{"webdav"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newFakeRouter(t)
			for _, svc := range append(slices.Clone(packagedServices), "webdav") {
				r.run("/etc/init.d/"+svc+" enable", "0")
			}
			for _, table := range loadedTables {
				r.write("tables/"+table, "")
			}
			if got := r.run(feedPrerm(t), tc.upgrade); !slices.Equal(got, tc.wantEnabled) {
				t.Errorf("enabled after the %s: %v, want %v", tc.name, got, tc.wantEnabled)
			}
			if got := r.list("tables"); !slices.Equal(got, tc.wantTables) {
				t.Errorf("tables after the %s: %v, want %v", tc.name, got, tc.wantTables)
			}
		})
	}
}
