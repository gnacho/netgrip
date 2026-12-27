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

// rcCommon is the part of OpenWrt's /etc/rc.common that decides which start
// and stop run: the ones of the script, unless USE_PROCD is not empty.
const rcCommon = `initscript=$1
action=$2
mark="/enabled/$(basename "$initscript")"
start() { return 0; }
stop() { return 0; }
boot() { start; }
restart() { stop; start; }
enable() { : > "$mark"; }
disable() { rm -f "$mark"; }
. "$initscript"
[ -n "$USE_PROCD" ] && {
	start() { return 0; }
	stop() { return 0; }
}
$action
`

// fakeNft keeps the loaded tables as files. While the panel is running (see
// newFakeRouter) a deleted table comes back, as its scheduler would do.
const fakeNft = `t=/tables
case "$1 $2" in
"list table") [ -e "$t/$3.$4" ] ;;
"delete table") [ -s /running ] || rm "$t/$3.$4" 2>/dev/null ;;
"-f -")
	while read -r a b c d; do
		case "$a $b" in
		"table inet") : > "$t/$b.$c" ;;
		"delete table") rm "$t/$c.$d" || exit 1 ;;
		"broken file") exit 1 ;;
		esac
	done ;;
"-f "*)
	read -r a b c d < "$2"
	[ "$a" = table ] && : > "$t/$b.$c" ;;
*) exit 1 ;;
esac
`

// Runs both copies of the script the way the router does.
func TestParentalInitScriptLoadsAndUnloadsTheTable(t *testing.T) {
	const good = "table inet netgrip {\n}\n"
	for _, script := range []string{parentalInit, "../feed-packages/netgrip/files/netgrip-parental.init"} {
		for _, tc := range []struct {
			name, action, file string
			loaded, suspended  bool
			want               bool
		}{
			{name: "boot", action: "boot", file: good, want: true},
			{name: "start", action: "start", file: good, want: true},
			{name: "start over a loaded table", action: "start", file: good, loaded: true, want: true},
			{name: "restart", action: "restart", file: good, loaded: true, want: true},
			{name: "stop", action: "stop", file: good, loaded: true},
			{name: "start without a file", action: "start"},
			{name: "boot while suspended", action: "boot", file: good, suspended: true},
			// The boot must not stop here: a table that will not load is a
			// schedule that is not enforced, not a dead router.
			{name: "file that does not load", action: "boot", file: "broken file\n"},
		} {
			t.Run(filepath.Base(script)+"/"+tc.name, func(t *testing.T) {
				r := newFakeRouter(t)
				r.install(script, "netgrip-parental")
				if tc.file != "" {
					r.write("etc/netgrip/parental.nft", tc.file)
				}
				if tc.loaded {
					r.write("tables/inet.netgrip", "")
				}
				if tc.suspended {
					r.write("etc/netgrip/restrictions-suspended", "")
				}
				r.run("/etc/init.d/netgrip-parental "+tc.action, "0")
				if got := r.has("tables/inet.netgrip"); got != tc.want {
					t.Errorf("table loaded = %v, want %v", got, tc.want)
				}
			})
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
