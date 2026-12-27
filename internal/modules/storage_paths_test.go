package modules

import (
	"reflect"
	"testing"

	"github.com/gnacho/netgrip/internal/executor"
)

// #720: la lista de carpetas se escribe como media_dir.
func TestStoragePathsOps(t *testing.T) {
	ops := mustOps(t)(storagePathsOps("minidlna", []string{"/mnt/sda", "/mnt/sda/Music"}))

	adds := 0
	for _, op := range ops {
		if op.Kind == "uci_add_list" {
			adds++
			if op.Args[0] != "minidlna.config.media_dir" {
				t.Errorf("add_list on %q", op.Args[0])
			}
		}
	}
	if adds != 2 {
		t.Errorf("expected 2 add_list ops, got %d", adds)
	}
	last := ops[len(ops)-1]
	if last.Kind != "initd" || last.Args[0] != "minidlna" || last.Args[1] != "restart" {
		t.Errorf("last op should restart minidlna, got %+v", last)
	}
}

// minidlna has no names to keep: the list is replaced as it comes, whatever
// was saved before.
func TestStoragePathsOpsMinidlnaIgnoresSaved(t *testing.T) {
	fakeStorageUCI(t, "minidlna", "minidlna.config=minidlna\nminidlna.config.media_dir='/mnt/b/Media'\n")
	got := mustOps(t)(storagePathsOps("minidlna", []string{"/mnt/a/Media", "/mnt/b/Media"}))
	want := []executor.Op{
		{Kind: "uci_delete", Args: []string{"minidlna.config.media_dir"}},
		{Kind: "uci_add_list", Args: []string{"minidlna.config.media_dir", "/mnt/a/Media"}},
		{Kind: "uci_add_list", Args: []string{"minidlna.config.media_dir", "/mnt/b/Media"}},
		{Kind: "uci_commit", Args: []string{"minidlna"}},
		{Kind: "initd", Args: []string{"minidlna", "restart"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ops = %v\nwant  %v", got, want)
	}
}

func TestSetStoragePathsValidation(t *testing.T) {
	if _, err := SetStoragePaths("nfs", []string{"/mnt/sda"}); err == nil {
		t.Fatal("nfs has no folder picker")
	}
	if _, err := SetStoragePaths("minidlna", nil); err == nil {
		t.Fatal("empty list must be rejected")
	}
	if _, err := SetStoragePaths("minidlna", []string{"/etc"}); err == nil {
		t.Fatal("paths outside /mnt must be rejected")
	}
	if _, err := SetStoragePaths("minidlna", []string{"/mnt/does-not-exist"}); err == nil {
		t.Fatal("missing folders must be rejected")
	}
}

// Samba: una sección sambashare por carpeta, invitada y escribible.
func TestSambaShareOps(t *testing.T) {
	fakeStorageUCI(t, "samba4", "")
	ops := mustOps(t)(sambaShareOps([]string{"/mnt/sda", "/mnt/sda/Music"}))
	sets := map[string]string{}
	for _, op := range ops {
		if op.Kind == "uci_set" {
			sets[op.Args[0]] = op.Args[1]
		}
	}
	if sets["samba4.netgrip_sda"] != "sambashare" || sets["samba4.netgrip_sda.path"] != "/mnt/sda" {
		t.Errorf("sda share missing: %v", sets)
	}
	if sets["samba4.netgrip_sda.guest_ok"] != "yes" || sets["samba4.netgrip_sda.read_only"] != "no" {
		t.Errorf("share should be guest and writable: %v", sets)
	}
	if sets["samba4.netgrip_music.path"] != "/mnt/sda/Music" {
		t.Errorf("music share missing: %v", sets)
	}
	last := ops[len(ops)-1]
	if last.Kind != "initd" || last.Args[0] != "samba4" {
		t.Errorf("last op should restart samba4, got %+v", last)
	}
}
