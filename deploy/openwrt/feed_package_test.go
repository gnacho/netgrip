package openwrt

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// The same panel is packaged twice: deploy/openwrt builds the release .apk
// from a prebuilt binary, and deploy/feed-packages is the tree meant for
// openwrt/packages, which compiles the binary in the buildroot (#592). Two
// trees means two file lists, and the second one was missing three files
// nobody noticed, because nothing compared them.
//
// It matters more than a packaging detail. The code takes those files for
// granted: storageServiceReallyInstalled says "the webdav init script ships
// inside the netgrip package, so it exists on every router that runs the
// panel", which simply was not true of a feed install.

var reInstallLine = regexp.MustCompile(`\$\(1\)(/[^\s)]*)`)

// installedPaths reads the destinations of a Package/netgrip/install block.
// The Go feed package installs its binary through a macro rather than a path,
// so that one is named here instead of being parsed.
func installedPaths(t *testing.T, makefile string) map[string]bool {
	t.Helper()
	raw, err := os.ReadFile(makefile)
	if err != nil {
		t.Fatalf("read %s: %v", makefile, err)
	}
	start := strings.Index(string(raw), "define Package/netgrip/install")
	if start < 0 {
		t.Fatalf("%s has no install block", makefile)
	}
	block := string(raw)[start:]
	if end := strings.Index(block, "\nendef"); end > 0 {
		block = block[:end]
	}
	paths := map[string]bool{}
	for _, line := range strings.Split(block, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		if strings.Contains(line, "GoPackage/Package/Install/Bin") {
			paths["/usr/sbin/netgrip"] = true
			continue
		}
		for _, m := range reInstallLine.FindAllStringSubmatch(line, -1) {
			// INSTALL_DIR creates the directory a file then lands in, so
			// counting it would compare directories, not contents.
			if strings.Contains(line, "INSTALL_DIR") {
				continue
			}
			paths[m[1]] = true
		}
	}
	return paths
}

func TestBothPackagesInstallTheSameFiles(t *testing.T) {
	release := installedPaths(t, "netgrip/Makefile")
	feed := installedPaths(t, "../feed-packages/netgrip/Makefile")

	if len(release) == 0 || len(feed) == 0 {
		t.Fatalf("nothing parsed: release=%d feed=%d", len(release), len(feed))
	}
	for path := range release {
		// Reinstalls our own .apk when a sysupgrade drops it. A package from
		// the official feed is kept by the upgrade itself.
		if path == "/usr/libexec/netgrip-heal-register" {
			continue
		}
		if !feed[path] {
			t.Errorf("the release package installs %s and the feed package does not", path)
		}
	}
	for path := range feed {
		if !release[path] {
			t.Errorf("the feed package installs %s and the release package does not", path)
		}
	}
}

// Shipping the same paths is half of it: a script that drifted in one tree
// and not the other would pass the list comparison and ship two different
// services with the same name.
func TestTheSharedScriptsAreByteIdentical(t *testing.T) {
	for feedFile, releaseFile := range map[string]string{
		"netgrip.init":          "netgrip/files/netgrip.init",
		"netgrip-restore-rules": "netgrip/files/netgrip-restore-rules",
		"webdav.init":           "netgrip/files/etc/init.d/webdav",
		"netgrip-parental.init": "netgrip/files/etc/init.d/netgrip-parental",
		"netgrip.config":        "netgrip/files/etc/config/netgrip",
	} {
		want, err := os.ReadFile(releaseFile)
		if err != nil {
			t.Fatalf("read %s: %v", releaseFile, err)
		}
		got, err := os.ReadFile("../feed-packages/netgrip/files/" + feedFile)
		if err != nil {
			t.Fatalf("read feed %s: %v", feedFile, err)
		}
		if string(got) != string(want) {
			t.Errorf("%s and %s have drifted apart (%d vs %d bytes)",
				feedFile, releaseFile, len(got), len(want))
		}
	}
}
