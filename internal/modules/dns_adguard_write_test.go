package modules

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
)

// A config written over in place is half a file if the router loses power. The
// hard link tells the two apart: it keeps the old content only when the config
// is replaced.
func TestAdGuardConfigIsReplacedNotOverwritten(t *testing.T) {
	pinAdGuardPaths(t)
	before := adGuardMinimalYAML(5353)
	if err := os.WriteFile(adGuardConfigPath, []byte(before), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "before.yaml")
	if err := os.Link(adGuardConfigPath, link); err != nil {
		t.Fatal(err)
	}
	adGuardDoHRestore(dohConfig{upstreams: []string{"https://dns.example/dns-query"}, upPresent: true})
	if got, _ := os.ReadFile(adGuardConfigPath); !strings.Contains(string(got), "dns.example") {
		t.Fatalf("the config did not change:\n%s", got)
	}
	if got, _ := os.ReadFile(link); string(got) != before {
		t.Errorf("the old file was written over:\n%s", got)
	}
}

func TestReplacingTheAdGuardConfigKeepsOwnerModeAndLink(t *testing.T) {
	dir := t.TempDir()
	target, link := filepath.Join(dir, "real.yaml"), filepath.Join(dir, "adguardhome.yaml")
	if err := os.WriteFile(target, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(target, 0o640); err != nil {
		t.Fatal(err)
	}
	// Only root can give a file away, but any other group of the user will do.
	groups, _ := os.Getgroups()
	group := os.Getgid()
	if i := slices.IndexFunc(groups, func(g int) bool { return g != group }); i >= 0 {
		group = groups[i]
	}
	if err := os.Chown(target, -1, group); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if err := writeAdGuardYAML(link, []byte("new")); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Lstat(link); err != nil || st.Mode()&os.ModeSymlink == 0 {
		t.Errorf("the link was replaced by a file (%v)", err)
	}
	if got, _ := os.ReadFile(target); string(got) != "new" {
		t.Errorf("content = %q", got)
	}
	st, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	if got := st.Mode().Perm(); got != 0o640 {
		t.Errorf("mode = %o, want 640", got)
	}
	if got := int(st.Sys().(*syscall.Stat_t).Gid); got != group {
		t.Errorf("group = %d, want %d", got, group)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "*.tmp*")); len(left) > 0 {
		t.Errorf("temporary files left: %v", left)
	}
}
