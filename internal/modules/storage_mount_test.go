package modules

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestStorageSectionName(t *testing.T) {
	cases := map[string]string{
		"/mnt/sda":      "netgrip_sda",
		"/mnt/Backup-1": "netgrip_backup_1",
		"/mnt/usb_disk": "netgrip_usb_disk",
	}
	for target, want := range cases {
		if got := StorageSectionName(target); got != want {
			t.Errorf("StorageSectionName(%q) = %q, want %q", target, got, want)
		}
	}
	if got := StorageSectionName("/mnt/"); got != "netgrip_usb" {
		t.Errorf("empty name should fall back to usb, got %q", got)
	}
}

func TestParseBlockInfo(t *testing.T) {
	out := `/dev/mtdblock21: UUID="118234562" VERSION="1" TYPE="ubi"
/dev/sda: UUID="78CC-80F9" VERSION="FAT32" TYPE="vfat"
/dev/sdb1: UUID="0f3a-1111" VERSION="FAT32" MOUNT="/mnt/b" TYPE="vfat"
`
	if uuid, fstype := ParseBlockInfo(out, "/dev/sda"); uuid != "78CC-80F9" || fstype != "vfat" {
		t.Fatalf("sda: got %q %q", uuid, fstype)
	}
	if uuid, fstype := ParseBlockInfo(out, "/dev/sdb1"); uuid != "0f3a-1111" || fstype != "vfat" {
		t.Fatalf("sdb1: got %q %q", uuid, fstype)
	}
	if uuid, fstype := ParseBlockInfo(out, "/dev/sdz"); uuid != "" || fstype != "" {
		t.Fatalf("unknown device should return blanks, got %q %q", uuid, fstype)
	}
}

func TestStorageMountOps(t *testing.T) {
	ops := storageMountOps("/mnt/usb", "78CC-80F9", "vfat", false)
	want := map[string]string{
		"fstab.netgrip_usb":         "mount",
		"fstab.netgrip_usb.target":  "/mnt/usb",
		"fstab.netgrip_usb.uuid":    "78CC-80F9",
		"fstab.netgrip_usb.enabled": "1",
		"fstab.netgrip_usb.options": "rw,iocharset=utf8",
	}
	seen := map[string]string{}
	for _, op := range ops {
		if op.Kind == "uci_set" {
			seen[op.Args[0]] = op.Args[1]
		}
	}
	for k, v := range want {
		if seen[k] != v {
			t.Errorf("%s = %q, want %q", k, seen[k], v)
		}
	}
	if ops[len(ops)-1].Kind != "uci_commit" || ops[len(ops)-1].Args[0] != "fstab" {
		t.Errorf("last op should commit fstab, got %+v", ops[len(ops)-1])
	}

	ro := storageMountOps("/mnt/usb", "78CC-80F9", "vfat", true)
	for _, op := range ro {
		if op.Kind == "uci_set" && op.Args[0] == "fstab.netgrip_usb.options" && op.Args[1] != "ro,iocharset=utf8" {
			t.Errorf("read-only options = %q", op.Args[1])
		}
	}
}

// iocharset goes to the filesystems that accept it and were getting it
// before (FAT, exFAT, NTFS, ISO 9660, JFS): ext2/3/4, f2fs and btrfs reject
// it as an unknown parameter and the mount fails. The fstab entry and the
// mount(2) data must agree on that for every type `block info` reports.
func TestStorageMountOptionsPerFilesystem(t *testing.T) {
	cases := []struct {
		fstype    string
		iocharset bool
	}{
		{"vfat", true},
		{"exfat", true},
		{"ntfs", true},
		{"ntfs3", true},
		{"iso9660", true},
		{"jfs", true},
		{"ext4", false},
		{"ext3", false},
		{"ext2", false},
		{"f2fs", false},
		{"btrfs", false},
		{"someday-fs", false},
		{"", false},
	}
	for _, c := range cases {
		for _, readOnly := range []bool{false, true} {
			wantFstab, wantData := "rw", ""
			if readOnly {
				wantFstab = "ro"
			}
			if c.iocharset {
				wantFstab += ",iocharset=utf8"
				wantData = "iocharset=utf8"
			}

			fstab, data := storageMountOptions(c.fstype, readOnly)
			if fstab != wantFstab || data != wantData {
				t.Errorf("storageMountOptions(%q, ro=%v) = %q, %q, want %q, %q",
					c.fstype, readOnly, fstab, data, wantFstab, wantData)
			}

			var got string
			for _, op := range storageMountOps("/mnt/usb", "78CC-80F9", c.fstype, readOnly) {
				if op.Kind == "uci_set" && op.Args[0] == "fstab.netgrip_usb.options" {
					got = op.Args[1]
				}
			}
			if got != wantFstab {
				t.Errorf("fstab options for %q, ro=%v = %q, want %q", c.fstype, readOnly, got, wantFstab)
			}
		}
	}
}

// The mount done now has to agree with the fstab entry: same filesystem
// rule for iocharset, and read-only carried as MS_RDONLY.
func TestMountStorageDeviceArgs(t *testing.T) {
	cases := []struct {
		fstype   string
		readOnly bool
		flags    uintptr
		data     string
	}{
		{"vfat", false, 0, "iocharset=utf8"},
		{"vfat", true, syscall.MS_RDONLY, "iocharset=utf8"},
		{"ext4", false, 0, ""},
		{"ext4", true, syscall.MS_RDONLY, ""},
	}
	for _, c := range cases {
		var got string
		mount := func(source, target, fstype string, flags uintptr, data string) error {
			got = fmt.Sprintf("%s|%s|%s|%d|%s", source, target, fstype, flags, data)
			return nil
		}
		req := StorageMountRequest{Device: "/dev/sda1", Target: "/mnt/usb", ReadOnly: c.readOnly}
		if err := mountStorageDevice(mount, req, c.fstype); err != nil {
			t.Fatalf("%s ro=%v: %v", c.fstype, c.readOnly, err)
		}
		want := fmt.Sprintf("/dev/sda1|/mnt/usb|%s|%d|%s", c.fstype, c.flags, c.data)
		if got != want {
			t.Errorf("mount args for %s ro=%v: got %q want %q", c.fstype, c.readOnly, got, want)
		}
	}

	failed := errors.New("no such device")
	mount := func(string, string, string, uintptr, string) error { return failed }
	if err := mountStorageDevice(mount, StorageMountRequest{Device: "/dev/sda1", Target: "/mnt/usb"}, "ext4"); !errors.Is(err, failed) {
		t.Errorf("mount error should come back to the caller, got %v", err)
	}
}

// Los nombres raros se rechazan antes de tocar nada.
func TestMountStorageValidation(t *testing.T) {
	if _, err := MountStorage(StorageMountRequest{Device: "/dev/../etc/passwd", Target: "/mnt/x"}); err == nil {
		t.Fatal("expected a device validation error")
	}
	if _, err := MountStorage(StorageMountRequest{Device: "/dev/sda", Target: "/etc"}); err == nil {
		t.Fatal("expected a target validation error")
	}
	for _, target := range []string{"/mnt/.", "/mnt/.."} {
		if validStorageTarget(target) {
			t.Errorf("%s accepted as a mount point", target)
		}
	}
	if !validStorageTarget("/mnt/..data") {
		t.Error("/mnt/..data is an ordinary name")
	}
	if _, err := UnmountStorage("/etc"); err == nil {
		t.Fatal("expected an unmount target validation error")
	}
}

// blkid calls an NTFS volume "ntfs"; a kernel with only ntfs3 (OpenWrt's
// kmod-fs-ntfs3) registers "ntfs3", so mount(2) has to try that first, the
// way block-mount does, and fall back to ntfs only when ntfs3 is not there
// (#1679).
func TestMountStorageDeviceTriesNTFS3ForNTFS(t *testing.T) {
	req := StorageMountRequest{Device: "/dev/sda1", Target: "/mnt/usb"}
	newMount := func(errByType map[string]error, tries *[]string) func(string, string, string, uintptr, string) error {
		return func(_, _, fstype string, _ uintptr, _ string) error {
			*tries = append(*tries, fstype)
			return errByType[fstype]
		}
	}

	var tries []string
	if err := mountStorageDevice(newMount(nil, &tries), req, "ntfs"); err != nil {
		t.Fatalf("ntfs: %v", err)
	}
	if len(tries) != 1 || tries[0] != "ntfs3" {
		t.Errorf("tried %v, want ntfs3 first and only", tries)
	}

	tries = nil
	if err := mountStorageDevice(newMount(map[string]error{"ntfs3": syscall.ENODEV}, &tries), req, "ntfs"); err != nil {
		t.Fatalf("ntfs fallback: %v", err)
	}
	if len(tries) != 2 || tries[0] != "ntfs3" || tries[1] != "ntfs" {
		t.Errorf("tried %v, want ntfs3 then ntfs", tries)
	}

	tries = nil
	if err := mountStorageDevice(newMount(map[string]error{"ntfs3": syscall.EACCES}, &tries), req, "ntfs"); !errors.Is(err, syscall.EACCES) {
		t.Errorf("ntfs3 EACCES: err = %v", err)
	}
	if len(tries) != 1 {
		t.Errorf("tried %v after EACCES, want no second attempt", tries)
	}

	tries = nil
	if err := mountStorageDevice(newMount(nil, &tries), req, "ext4"); err != nil {
		t.Fatalf("ext4: %v", err)
	}
	if len(tries) != 1 || tries[0] != "ext4" {
		t.Errorf("ext4 tried %v, want only ext4", tries)
	}
}

// Mounting over a disk in use hides it, and taking its fstab section leaves it
// out at the next boot.
func TestStorageTargetFree(t *testing.T) {
	table := [][2]string{{"/dev/sda1", "/mnt/disk"}}
	fstab := parseUCIShow("fstab.netgrip_disk=mount\nfstab.netgrip_disk.target='/mnt/disk'\n"+
		"fstab.netgrip_old=mount\nfstab.netgrip_old.target='/mnt/old'\n", "fstab")
	for target, free := range map[string]bool{
		"/mnt/disk":  false, // mounted
		"/mnt/Disk":  false, // same section as /mnt/disk
		"/mnt/old":   true,  // set up before, nothing mounted: the entry is updated
		"/mnt/old-":  false, // same section as /mnt/old
		"/mnt/other": true,
	} {
		if err := storageTargetFree(target, table, fstab); (err == nil) != free {
			t.Errorf("%s: err = %v, want free=%v", target, err, free)
		}
	}
}

// The kernel gives /proc/mounts a page at a time, and a USB disk is at the
// end of it. A pipe gives short reads the same way.
func TestMountTableReadsPastTheFirstChunk(t *testing.T) {
	fifo := filepath.Join(t.TempDir(), "mounts")
	if err := syscall.Mkfifo(fifo, 0600); err != nil {
		t.Skip(err)
	}
	old := procMountsPath
	procMountsPath = fifo
	t.Cleanup(func() { procMountsPath = old })
	go func() {
		f, err := os.OpenFile(fifo, os.O_WRONLY, 0)
		if err != nil {
			return
		}
		defer f.Close()
		for i := range 200 {
			fmt.Fprintf(f, "overlay /mnt/layer-with-a-long-name-%d overlay rw,relatime 0 0\n", i)
		}
		fmt.Fprintln(f, "/dev/sdb1 /mnt/disk ext4 rw 0 0")
	}()
	table, err := mountTable()
	if err != nil {
		t.Fatal(err)
	}
	if len(table) != 201 || table[200] != [2]string{"/dev/sdb1", "/mnt/disk"} {
		t.Fatalf("read %d mounts, want 201 ending in the USB disk", len(table))
	}
}
