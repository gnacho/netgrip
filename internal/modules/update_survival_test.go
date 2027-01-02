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
		if !slices.Contains(survivalStateFiles, p) {
			t.Errorf("EnsureStateSurvivalAtBoot: %s not kept across a sysupgrade", p)
		}
	}
}

// Every start lists the state files, and only them: an opkg router updated by
// replacing its binary, or a feed install, never runs a postinst that would
// (#1937), and listing the binary would make a feed install keep its old
// binary over the new image's.
func TestStateSurvivalAtBootKeepsOnlyTheStateFiles(t *testing.T) {
	dir := t.TempDir()
	origConf, origRel := sysupgradeConf, openwrtReleasePath
	t.Cleanup(func() { sysupgradeConf, openwrtReleasePath = origConf, origRel })
	sysupgradeConf = filepath.Join(dir, "sysupgrade.conf")
	if err := os.WriteFile(sysupgradeConf, []byte("/etc/mine\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Off a router nothing is written.
	openwrtReleasePath = filepath.Join(dir, "missing")
	EnsureStateSurvivalAtBoot()
	if b, _ := os.ReadFile(sysupgradeConf); string(b) != "/etc/mine\n" {
		t.Fatalf("off a router sysupgrade.conf = %q, want it untouched", b)
	}

	openwrtReleasePath = filepath.Join(dir, "openwrt_release")
	if err := os.WriteFile(openwrtReleasePath, []byte("DISTRIB_RELEASE='24.10.5'\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	EnsureStateSurvivalAtBoot()
	EnsureStateSurvivalAtBoot()
	b, err := os.ReadFile(sysupgradeConf)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Fields(string(b))
	want := append([]string{"/etc/mine"}, survivalStateFiles...)
	if !slices.Equal(lines, want) {
		t.Fatalf("sysupgrade.conf = %q, want %q (state files once, nothing else added)", lines, want)
	}
	for _, f := range survivalBinaryFiles {
		if slices.Contains(lines, f) {
			t.Fatalf("the start listed %s: a feed install would keep its old binary", f)
		}
	}
}

// The start is what reaches routers that never run a postinst (#1937), so
// main must keep calling it.
func TestMainListsTheStateFilesAtBoot(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("..", "..", "cmd", "netgrip", "main.go"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(src), "modules.EnsureStateSurvivalAtBoot()") {
		t.Fatal("cmd/netgrip/main.go no longer calls modules.EnsureStateSurvivalAtBoot()")
	}
}
