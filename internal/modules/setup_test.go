package modules

import (
	"slices"
	"testing"
)

func TestMinimalSetupIncludesPasswordRPC(t *testing.T) {
	if !slices.Contains(SetupPackagesForMode(SetupModeMinimal, nil), "rpcd-mod-rpcsys") {
		t.Fatal("minimal setup must install the RPC method used to change the root password")
	}
}

// #825: the storage group must leave the disk shared, not only mounted.
func TestStorageGroupInstallsSharingServices(t *testing.T) {
	pkgs := SetupPackagesForMode(SetupModeFull, nil)
	for _, want := range []string{"samba4-server", "minidlna", "kmod-usb-storage"} {
		if !slices.Contains(pkgs, want) {
			t.Errorf("full setup is missing %q", want)
		}
	}
	storage := SetupPackagesForMode(SetupModeCustom, []string{"storage"})
	if !slices.Contains(storage, "samba4-server") || !slices.Contains(storage, "minidlna") {
		t.Errorf("storage group does not install the sharing services: %v", storage)
	}
}

// Picking storage alone must not drag the rest of the catalogue.
func TestStorageGroupStaysScoped(t *testing.T) {
	pkgs := SetupPackagesForMode(SetupModeCustom, []string{"storage"})
	if slices.Contains(pkgs, "tailscale") || slices.Contains(pkgs, "sqm-scripts") {
		t.Errorf("storage group pulled unrelated packages: %v", pkgs)
	}
}
