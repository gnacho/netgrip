package modules

import (
	"os"
	"path/filepath"
	"testing"
)

// Real package names end in a dash and a number, and `apk info` prints names
// without a version, so cutting at the first "-<digit>" ate part of the name
// and the package read as not installed (#1593). The same ids with a version
// (`apk info -v`, `apk list`) must still come back as the name alone.
func TestPkgBaseNameKeepsNamesThatEndInANumber(t *testing.T) {
	names := []string{
		"libpcre2-16",
		"kmod-nls-iso8859-1",
		"kmod-nls-cp437",
		"libustream-mbedtls20201210",
		"kmod-usb-net-cdc-ncm",
		"python3-light",
		"iw-full",
		"wpad-mbedtls",
		"kmod-8021q",
		"kmod-fs-9p",
		"luci-proto-3g",
		"nginx",
	}
	versions := []string{
		"10.42-r1",
		"1.2.3-r4",
		"6.12.71-r1",
		"2024.07.28~99bd3d2b-r1",
		"3.11.14-r12",
		"2.10_p1-r0",
	}
	for _, name := range names {
		if got := pkgBaseName(name); got != name {
			t.Errorf("pkgBaseName(%q) = %q, want the name untouched", name, got)
		}
		for _, v := range versions {
			id := name + "-" + v
			if got := pkgBaseName(id); got != name {
				t.Errorf("pkgBaseName(%q) = %q, want %q", id, got, name)
			}
		}
	}
}

// The search tab marks a row installed by looking its name up in what
// `apk info` printed: both sides are bare names, so a name that ends in a
// number has to survive the trip whole (#1593).
func TestSearchPackagesFindsInstalledNamesThatEndInANumber(t *testing.T) {
	bin := t.TempDir()
	script := `#!/bin/sh
case "$1" in
	info) printf 'kmod-nls-iso8859-1\nlibpcre2-16\nnginx\n' ;;
	search) printf 'libpcre2-16\nlibpcre2-32\n' ;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "apk"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)

	installed := installedSet()
	for _, name := range []string{"kmod-nls-iso8859-1", "libpcre2-16", "nginx"} {
		if !installed[name] {
			t.Errorf("installedSet() lacks %q, got %v", name, installed)
		}
	}
	if len(installed) != 3 {
		t.Errorf("installedSet() = %v, want the three names apk printed", installed)
	}

	got := map[string]bool{}
	for _, r := range SearchPackages("libpcre2").Results {
		got[r.Name] = r.Installed
	}
	if !got["libpcre2-16"] {
		t.Errorf("libpcre2-16 is installed and the search says it is not: %v", got)
	}
	if got["libpcre2-32"] {
		t.Errorf("libpcre2-32 is not installed and the search says it is: %v", got)
	}
}
