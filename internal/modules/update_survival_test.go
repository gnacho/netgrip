package modules

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// #1929: every state file the panel keeps directly under /etc (paired phone
// tokens, session secret and epoch, AP LAN state) survives a sysupgrade, in
// EnsureSurvival and in the postinst of both packaging paths. The paths come
// from the code, so a new state file that is not listed fails here.
func TestSysupgradeKeepsThePanelState(t *testing.T) {
	re := regexp.MustCompile(`"(/etc/netgrip[.-][^"/]+)"`)
	want := map[string]bool{}
	for _, f := range []string{"../auth/session.go", "../auth/tokens.go", "mode_lanstate.go"} {
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range re.FindAllStringSubmatch(string(src), -1) {
			want[m[1]] = true
		}
	}
	if len(want) != 4 {
		t.Fatalf("state paths found in the code = %v, want 4", want)
	}
	for _, pkg := range []string{"package.sh", "netgrip/Makefile"} {
		body, err := os.ReadFile(filepath.Join("..", "..", "deploy", "openwrt", pkg))
		if err != nil {
			t.Fatal(err)
		}
		var loop string
		for _, l := range strings.Split(string(body), "\n") {
			if strings.Contains(l, "for f in /usr/sbin/netgrip") {
				loop = l
			}
		}
		if loop == "" {
			t.Fatalf("%s: no sysupgrade.conf loop", pkg)
		}
		for p := range want {
			if !slices.Contains(strings.Fields(strings.TrimSuffix(strings.TrimSpace(loop), "; do")), p) {
				t.Errorf("%s: %s not kept across a sysupgrade", pkg, p)
			}
		}
	}
	for p := range want {
		if !slices.Contains(survivalFiles, p) {
			t.Errorf("EnsureSurvival: %s not kept across a sysupgrade", p)
		}
	}
}
