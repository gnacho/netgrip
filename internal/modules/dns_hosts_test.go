package modules

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// hostsFixture is a stock OpenWrt /etc/hosts plus what people add by hand:
// comments, extra names on a line, a trailing comment, tabs and indentation.
const hostsFixture = "127.0.0.1 localhost\n" +
	"\n" +
	"::1     localhost ip6-localhost ip6-loopback\n" +
	"ff02::1 ip6-allnodes\n" +
	"ff02::2 ip6-allrouters\n" +
	"\n" +
	"# storage\n" +
	"192.168.8.5\tnas nas.lan media  # living room\n" +
	"  192.168.8.6 cam\n"

func reloadOK() error { return nil }

func writeHostsFixture(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "hosts")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func mustSetHostsFile(t *testing.T, path, ip, hostname string, remove bool) {
	t.Helper()
	rolledBack, err := setHostsFile(path, ip, hostname, remove, reloadOK)
	if err != nil || rolledBack {
		t.Fatalf("setHostsFile(%q, %q, remove=%v): rolledBack=%v err=%v", ip, hostname, remove, rolledBack, err)
	}
}

func readHostsFixture(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestSetHostsFileKeepsOtherLines(t *testing.T) {
	nasLine := "192.168.8.5\tnas nas.lan media  # living room\n"
	cases := []struct {
		name     string
		ip       string
		hostname string
		remove   bool
		want     string
	}{
		{
			name: "add appends one line",
			ip:   "192.168.8.9", hostname: "printer",
			want: hostsFixture + "192.168.8.9 printer\n",
		},
		{
			name: "add for an address that already has a line gets its own line",
			ip:   "192.168.8.5", hostname: "backup",
			want: hostsFixture + "192.168.8.5 backup\n",
		},
		{
			name: "add of a name that is only an extra name elsewhere gets its own line",
			ip:   "192.168.8.7", hostname: "media",
			want: hostsFixture + "192.168.8.7 media\n",
		},
		{
			name: "edit swaps the address and keeps the names and the comment",
			ip:   "192.168.8.50", hostname: "nas",
			want: strings.Replace(hostsFixture, nasLine, "192.168.8.50\tnas nas.lan media  # living room\n", 1),
		},
		{
			name: "edit matches the name without case and keeps the indentation",
			ip:   "192.168.8.60", hostname: "CAM",
			want: strings.Replace(hostsFixture, "  192.168.8.6 cam\n", "  192.168.8.60 cam\n", 1),
		},
		{
			name: "remove drops the line of the entry",
			ip:   "192.168.8.5", hostname: "nas", remove: true,
			want: strings.Replace(hostsFixture, nasLine, "", 1),
		},
		{
			name: "remove of an unknown name changes nothing",
			ip:   "192.168.8.9", hostname: "printer", remove: true,
			want: hostsFixture,
		},
		{
			name: "remove of an extra name changes nothing",
			ip:   "192.168.8.5", hostname: "media", remove: true,
			want: hostsFixture,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := writeHostsFixture(t, hostsFixture)
			mustSetHostsFile(t, path, tc.ip, tc.hostname, tc.remove)
			if got := readHostsFixture(t, path); got != tc.want {
				t.Errorf("hosts file:\n%q\nwant:\n%q", got, tc.want)
			}
		})
	}
}

// Every line whose first name matches is the entry, as the list shows it.
func TestSetHostsFileSameNameOnSeveralLines(t *testing.T) {
	orig := "# two interfaces\n192.168.8.5 nas nas.lan\n192.168.9.5 nas # second port\n192.168.8.6 cam\n"

	path := writeHostsFixture(t, orig)
	mustSetHostsFile(t, path, "192.168.8.50", "nas", false)
	want := "# two interfaces\n192.168.8.50 nas nas.lan\n192.168.8.50 nas # second port\n192.168.8.6 cam\n"
	if got := readHostsFixture(t, path); got != want {
		t.Errorf("edit:\n%q\nwant:\n%q", got, want)
	}

	mustSetHostsFile(t, path, "192.168.8.50", "nas", true)
	want = "# two interfaces\n192.168.8.6 cam\n"
	if got := readHostsFixture(t, path); got != want {
		t.Errorf("remove:\n%q\nwant:\n%q", got, want)
	}
}

func TestSetHostsFileRoundTrip(t *testing.T) {
	cases := map[string]string{
		"stock file with hand edits": hostsFixture,
		"crlf line endings":          strings.ReplaceAll(hostsFixture, "\n", "\r\n"),
		"trailing blank lines":       hostsFixture + "\n\n",
		"only comments":              "# managed by hand\n#192.168.8.9 printer\n",
		"empty file":                 "",
	}
	for name, orig := range cases {
		t.Run(name, func(t *testing.T) {
			path := writeHostsFixture(t, orig)
			mustSetHostsFile(t, path, "192.168.8.9", "printer", false)
			added := readHostsFixture(t, path)
			if !strings.HasPrefix(added, orig) || added == orig {
				t.Fatalf("add must only append to the file, got:\n%q", added)
			}
			mustSetHostsFile(t, path, "192.168.8.9", "printer", true)
			if got := readHostsFixture(t, path); got != orig {
				t.Errorf("add then remove must leave the file as it was:\n%q\nwant:\n%q", got, orig)
			}
		})
	}
}

func TestSetHostsFileAddFollowsCRLF(t *testing.T) {
	orig := "127.0.0.1 localhost\r\n192.168.8.5 nas nas.lan\r\n"
	path := writeHostsFixture(t, orig)
	mustSetHostsFile(t, path, "192.168.8.9", "printer", false)
	if got, want := readHostsFixture(t, path), orig+"192.168.8.9 printer\r\n"; got != want {
		t.Errorf("hosts file:\n%q\nwant:\n%q", got, want)
	}
	mustSetHostsFile(t, path, "192.168.8.50", "nas", false)
	if got, want := readHostsFixture(t, path), "127.0.0.1 localhost\r\n192.168.8.50 nas nas.lan\r\n192.168.8.9 printer\r\n"; got != want {
		t.Errorf("hosts file:\n%q\nwant:\n%q", got, want)
	}
}

// A file whose last line has no newline: an edit or a removal elsewhere
// leaves it unterminated, and an add terminates it before appending. That
// added newline is the one byte a round trip does not give back.
func TestSetHostsFileNoFinalNewline(t *testing.T) {
	orig := "127.0.0.1 localhost\n192.168.8.6 cam\n192.168.8.5 nas nas.lan # disk"

	path := writeHostsFixture(t, orig)
	mustSetHostsFile(t, path, "192.168.8.50", "nas", false)
	if got, want := readHostsFixture(t, path), "127.0.0.1 localhost\n192.168.8.6 cam\n192.168.8.50 nas nas.lan # disk"; got != want {
		t.Errorf("edit of the last line:\n%q\nwant:\n%q", got, want)
	}

	path = writeHostsFixture(t, orig)
	mustSetHostsFile(t, path, "192.168.8.6", "cam", true)
	if got, want := readHostsFixture(t, path), "127.0.0.1 localhost\n192.168.8.5 nas nas.lan # disk"; got != want {
		t.Errorf("remove of another line:\n%q\nwant:\n%q", got, want)
	}

	path = writeHostsFixture(t, orig)
	mustSetHostsFile(t, path, "192.168.8.9", "printer", false)
	if got, want := readHostsFixture(t, path), orig+"\n192.168.8.9 printer\n"; got != want {
		t.Errorf("add:\n%q\nwant:\n%q", got, want)
	}
	mustSetHostsFile(t, path, "192.168.8.9", "printer", true)
	if got, want := readHostsFixture(t, path), orig+"\n"; got != want {
		t.Errorf("add then remove:\n%q\nwant:\n%q", got, want)
	}
}

func TestSetHostsFileCreatesMissingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hosts")
	mustSetHostsFile(t, path, "192.168.8.9", "printer", false)
	if got, want := readHostsFixture(t, path), "192.168.8.9 printer\n"; got != want {
		t.Errorf("hosts file: %q, want %q", got, want)
	}
}

// The list the card shows keeps its order, and what was just written is in it.
func TestSetHostsFileKeepsListOrder(t *testing.T) {
	path := writeHostsFixture(t, hostsFixture)
	mustSetHostsFile(t, path, "192.168.8.9", "printer", false)
	mustSetHostsFile(t, path, "192.168.8.50", "nas", false)
	want := []HostEntry{
		{IP: "127.0.0.1", Hostname: "localhost"},
		{IP: "::1", Hostname: "localhost"},
		{IP: "ff02::1", Hostname: "ip6-allnodes"},
		{IP: "ff02::2", Hostname: "ip6-allrouters"},
		{IP: "192.168.8.50", Hostname: "nas"},
		{IP: "192.168.8.6", Hostname: "cam"},
		{IP: "192.168.8.9", Hostname: "printer"},
	}
	got := parseHostsFile(path)
	if len(got) != len(want) {
		t.Fatalf("entries: %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("entry %d: %v, want %v", i, got[i], want[i])
		}
	}
}

// No value may carry a newline, a space or a comment mark into the file.
func TestSetHostsFileRejectsInjection(t *testing.T) {
	cases := []struct{ ip, hostname string }{
		{"192.168.8.9\n192.168.8.1 router", "printer"},
		{"192.168.8.9 router", "printer"},
		{"192.168.8.9\trouter", "printer"},
		{"192.168.8.9#", "printer"},
		{"192.168.8.9\r", "printer"},
		{"192.168.8.9\n", "printer"},
		{"", "printer"},
		{"999.999.999.999", "printer"},
		{"192.168.8.9", "printer\n192.168.8.1 router"},
		{"192.168.8.9", "printer router"},
		{"192.168.8.9", "printer\trouter"},
		{"192.168.8.9", "printer#router"},
		{"192.168.8.9", "#printer"},
		{"192.168.8.9", "printer\r"},
		{"192.168.8.9", "printer\n"},
		{"192.168.8.9", ""},
	}
	for _, tc := range cases {
		for _, remove := range []bool{false, true} {
			path := writeHostsFixture(t, hostsFixture)
			rolledBack, err := setHostsFile(path, tc.ip, tc.hostname, remove, reloadOK)
			if err == nil || rolledBack {
				t.Errorf("setHostsFile(%q, %q, remove=%v): rolledBack=%v err=%v, want a plain rejection", tc.ip, tc.hostname, remove, rolledBack, err)
			}
			if got := readHostsFixture(t, path); got != hostsFixture {
				t.Errorf("setHostsFile(%q, %q, remove=%v) wrote the file:\n%q", tc.ip, tc.hostname, remove, got)
			}
		}
	}
}

// dnsmasq does not run as root: the file has to keep the mode it had.
func TestSetHostsFileKeepsMode(t *testing.T) {
	path := writeHostsFixture(t, hostsFixture)
	if err := os.Chmod(path, 0o664); err != nil {
		t.Fatal(err)
	}
	steps := []struct {
		ip, hostname string
		remove       bool
	}{
		{"192.168.8.9", "printer", false},
		{"192.168.8.50", "nas", false},
		{"192.168.8.9", "printer", true},
	}
	for _, s := range steps {
		mustSetHostsFile(t, path, s.ip, s.hostname, s.remove)
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != 0o664 {
			t.Errorf("mode after setHostsFile(%q, %q, remove=%v): %v, want -rw-rw-r--", s.ip, s.hostname, s.remove, got)
		}
	}
}

// The endpoint only takes IPv4, so setting an address never lands on the IPv6
// line of the same name, nor on the extra names that line carries.
func TestSetHostsFileSetLeavesIPv6Lines(t *testing.T) {
	path := writeHostsFixture(t, hostsFixture)
	mustSetHostsFile(t, path, "192.168.8.1", "localhost", false)
	want := strings.Replace(hostsFixture, "127.0.0.1 localhost\n", "192.168.8.1 localhost\n", 1)
	if got := readHostsFixture(t, path); got != want {
		t.Errorf("edit:\n%q\nwant:\n%q", got, want)
	}

	path = writeHostsFixture(t, "fd00::9 printer printer6\n")
	mustSetHostsFile(t, path, "192.168.8.9", "printer", false)
	if got, want := readHostsFixture(t, path), "fd00::9 printer printer6\n192.168.8.9 printer\n"; got != want {
		t.Errorf("add next to an IPv6 line:\n%q\nwant:\n%q", got, want)
	}
}

// The card lists IPv6 lines with a delete button. One row is one line: the
// same name with another address stays.
func TestSetHostsFileRemovesOneAddress(t *testing.T) {
	for ip, line := range map[string]string{
		"::1":       "::1     localhost ip6-localhost ip6-loopback\n",
		"127.0.0.1": "127.0.0.1 localhost\n",
	} {
		path := writeHostsFixture(t, hostsFixture)
		mustSetHostsFile(t, path, ip, "localhost", true)
		if got, want := readHostsFixture(t, path), strings.Replace(hostsFixture, line, "", 1); got != want {
			t.Errorf("remove %s:\n%q\nwant:\n%q", ip, got, want)
		}
	}
	path := writeHostsFixture(t, hostsFixture)
	if _, err := setHostsFile(path, "fd00::9", "printer", false, reloadOK); err == nil {
		t.Error("an IPv6 address must not be written")
	}
}

// A change dnsmasq did not load is undone, and a file that was not there is
// not left behind (#1673).
func TestSetHostsFileUndoesAFailedReload(t *testing.T) {
	path := writeHostsFixture(t, hostsFixture)
	missing := filepath.Join(t.TempDir(), "hosts")
	for _, p := range []string{path, missing} {
		reloads := 0
		rolledBack, err := setHostsFile(p, "192.168.8.9", "printer", false, func() error {
			if reloads++; reloads > 1 {
				return nil
			}
			return errors.New("reload failed")
		})
		if err == nil || !rolledBack || reloads != 2 {
			t.Errorf("%s: rolledBack=%v err=%v reloads=%d", p, rolledBack, err, reloads)
		}
	}
	if got := readHostsFixture(t, path); got != hostsFixture {
		t.Errorf("hosts file:\n%q", got)
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Errorf("the missing file was left behind: %v", err)
	}
}

// What cannot be read is not taken for an empty file and written over.
func TestSetHostsFileReportsAnUnreadablePath(t *testing.T) {
	if rolledBack, err := setHostsFile(t.TempDir(), "192.168.8.9", "printer", false, reloadOK); err == nil || rolledBack {
		t.Errorf("rolledBack=%v err=%v", rolledBack, err)
	}
}

func TestHostsInSeveralFiles(t *testing.T) {
	dir := t.TempDir()
	first, second := writeHostsFixture(t, "192.168.8.6 cam\n"), writeHostsFixture(t, "192.168.8.5 nas\nfd00::5 nas\n")
	SetUciExecForTest(t, func(...string) ([]byte, error) {
		return []byte(dir + " " + first + " " + second + "\n"), nil
	})
	paths := hostsPaths()
	if got := hostsEntries(paths); len(got) != 3 || got[0].Hostname != "cam" || got[1].IP != "192.168.8.5" {
		t.Errorf("entries: %v", got)
	}
	for _, c := range []struct {
		ip, name string
		remove   bool
		want     string
	}{
		{"192.168.8.9", "printer", false, first},
		{"192.168.8.50", "NAS", false, second},
		{"fd00::5", "nas", true, second},
	} {
		if got, err := hostsFileFor(paths, c.ip, c.name, c.remove); err != nil || got != c.want {
			t.Errorf("%s %s: %q, %v, want %q", c.ip, c.name, got, err, c.want)
		}
	}
	if got, err := hostsFileFor([]string{dir}, "192.168.8.9", "printer", false); err == nil {
		t.Errorf("only a directory: %q", got)
	}
}
