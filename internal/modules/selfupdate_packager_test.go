package modules

import "testing"

// A package from the OpenWrt feed belongs to the package manager: no request
// to GitHub, no update offered and none started.
func TestPackagedBuildLeavesUpdatesToThePackageManager(t *testing.T) {
	packager = "openwrt"
	t.Cleanup(func() { packager = "" })

	if c := CheckSelfUpdate("0.1.0"); c.Packager != "openwrt" || c.Available || c.Latest != "" || c.CheckError != "" {
		t.Fatalf("check = %+v, want only the packager", c)
	}
	if err := StartSelfUpdate("0.1.0"); err == nil {
		t.Fatal("a packaged build must refuse to replace its own binary")
	}
}
