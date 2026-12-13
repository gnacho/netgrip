package openwrt

// The parental schedule service (#1225) has to reach the router through both
// packaging paths. This is not belt and braces: not staging a file in
// package.sh is what killed the SDK build at .pkgdir (#889), and an init
// script that is installed but never enabled never runs, which would leave
// the schedules unenforced after a reboot with no error anywhere.

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const parentalInit = "netgrip/files/etc/init.d/netgrip-parental"

func TestParentalInitScriptParses(t *testing.T) {
	path := filepath.Join("..", "..", "deploy", "openwrt", parentalInit)
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("init script missing: %v", err)
	}
	if out, err := exec.Command("sh", "-n", path).CombinedOutput(); err != nil {
		t.Fatalf("sh -n failed: %v\n%s", err, out)
	}
}

func TestParentalInitScriptLoadsTheTableAndGivesUpCleanly(t *testing.T) {
	body, err := os.ReadFile(filepath.Join("..", "..", "deploy", "openwrt", parentalInit))
	if err != nil {
		t.Fatal(err)
	}
	got := string(body)
	for _, want := range []string{
		`TABLE_FILE="/etc/netgrip/parental.nft"`,
		"nft delete table inet",
		`nft -f "$TABLE_FILE"`,
		// The boot must not stop here: a missing nft or a table that will
		// not load is a schedule that is not enforced, not a dead router.
		"command -v nft >/dev/null 2>&1 || return 0",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("init script missing %q", want)
		}
	}
}

func TestPackagingInstallsAndEnablesTheParentalService(t *testing.T) {
	for _, tc := range []struct {
		name string
		file string
		want []string
	}{
		{
			name: "Makefile (SDK build)",
			file: "netgrip/Makefile",
			want: []string{
				"./files/etc/init.d/netgrip-parental",
				"/etc/init.d/netgrip-parental enable",
				"/etc/init.d/netgrip-parental /etc/rc.d/S21netgrip-parental",
			},
		},
		{
			// The .ipk/.apk builder stages its own tree; a file missing here
			// is the #889 failure.
			name: "package.sh (ipk/apk build)",
			file: "package.sh",
			want: []string{
				`files/etc/init.d/netgrip-parental" "$PKG_DIR/etc/init.d/netgrip-parental`,
				"/etc/init.d/netgrip-parental enable",
				"/etc/init.d/netgrip-parental /etc/rc.d/S21netgrip-parental",
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body, err := os.ReadFile(filepath.Join("..", "..", "deploy", "openwrt", tc.file))
			if err != nil {
				t.Fatal(err)
			}
			got := string(body)
			for _, want := range tc.want {
				if !strings.Contains(got, want) {
					t.Errorf("%s missing %q", tc.file, want)
				}
			}
		})
	}
}
