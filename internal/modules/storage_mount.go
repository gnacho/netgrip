package modules

import (
	"errors"
	"fmt"
	"os"
	"path"
	"regexp"
	"strings"
	"syscall"

	"github.com/gnacho/netgrip/internal/executor"
)

// Montaje de discos desde el panel (#739). La entrada de /etc/config/fstab
// se escribe con las ops allowlisted del executor (snapshot incluido) y el
// montaje inmediato se hace con mount(2): no hay shell de por medio y el
// sistema de ficheros no se toca.

var (
	reStorageDevice = regexp.MustCompile(`^/dev/sd[a-z][0-9]*$`)
	reStorageTarget = regexp.MustCompile(`^/mnt/[A-Za-z0-9._-]+$`)
	reBlockInfoLine = regexp.MustCompile(`^(\S+):.*UUID="([^"]*)".*TYPE="([^"]*)"`)
)

// validStorageTarget accepts a directory right under /mnt, and not "." or "..",
// which name /mnt itself and the root.
func validStorageTarget(target string) bool {
	return reStorageTarget.MatchString(target) && path.Clean(target) == target
}

// StorageMountRequest is what the panel sends to mount a detected disk.
type StorageMountRequest struct {
	Device   string `json:"device"`
	Target   string `json:"target"`
	ReadOnly bool   `json:"read_only"`
}

// StorageSectionName returns the stable UCI section for a mount target, so a
// second mount of the same target updates the entry instead of stacking one.
func StorageSectionName(target string) string {
	name := strings.TrimPrefix(target, "/mnt/")
	var b strings.Builder
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '_':
			b.WriteRune(r)
		case r >= 'A' && r <= 'Z':
			b.WriteRune(r + ('a' - 'A'))
		default:
			b.WriteRune('_')
		}
	}
	clean := strings.Trim(b.String(), "_")
	if clean == "" {
		clean = "usb"
	}
	return "netgrip_" + clean
}

// ParseBlockInfo pulls the UUID and filesystem type of one device out of the
// `block info` output (block-mount).
func ParseBlockInfo(out, device string) (uuid, fstype string) {
	for _, line := range strings.Split(out, "\n") {
		m := reBlockInfoLine.FindStringSubmatch(strings.TrimSpace(line))
		if m == nil || m[1] != device {
			continue
		}
		return m[2], m[3]
	}
	return "", ""
}

func blockInfoFor(device string) (uuid, fstype string, err error) {
	out, err := deadlineOutput("/sbin/block", "info")
	if err != nil {
		return "", "", fmt.Errorf("block info: %w", err)
	}
	uuid, fstype = ParseBlockInfo(string(out), device)
	if uuid == "" || fstype == "" {
		return "", "", fmt.Errorf("%s reports no UUID or filesystem", device)
	}
	return uuid, fstype, nil
}

// storageIocharsetFS lists the filesystems mounted with iocharset=utf8, by
// the type `block info` reports (NTFS is "ntfs" there, whichever driver
// mounts it). All of them accept the option, and FAT, ISO 9660 and JFS need
// it: their default charset is not UTF-8 and non-ASCII filenames come out
// wrong without it. ext2/3/4, f2fs and btrfs reject it as an unknown
// parameter and the mount fails, so a type missing here gets no such option:
// a filename charset left at its default is better than a disk that never
// mounts.
var storageIocharsetFS = map[string]bool{
	"vfat":    true,
	"exfat":   true,
	"ntfs":    true,
	"ntfs3":   true,
	"iso9660": true,
	"jfs":     true,
}

// storageMountOptions decides the options for one filesystem type: the fstab
// `options` value and the data string for mount(2). Both come from here so
// the entry written for the next boot and the mount done now cannot drift.
func storageMountOptions(fstype string, readOnly bool) (fstab, data string) {
	fstab = "rw"
	if readOnly {
		fstab = "ro"
	}
	if storageIocharsetFS[fstype] {
		data = "iocharset=utf8"
		fstab += "," + data
	}
	return fstab, data
}

// storageMountOps writes the fstab entry. Kept pure so the keys and values
// can be asserted in a test.
func storageMountOps(target, uuid, fstype string, readOnly bool) []executor.Op {
	sec := "fstab." + StorageSectionName(target)
	opts, _ := storageMountOptions(fstype, readOnly)
	return []executor.Op{
		{Kind: "uci_set", Args: []string{sec, "mount"}},
		{Kind: "uci_set", Args: []string{sec + ".target", target}},
		{Kind: "uci_set", Args: []string{sec + ".uuid", uuid}},
		{Kind: "uci_set", Args: []string{sec + ".enabled", "1"}},
		{Kind: "uci_set", Args: []string{sec + ".options", opts}},
		{Kind: "uci_commit", Args: []string{"fstab"}},
	}
}

func storageUnmountOps(target string) []executor.Op {
	return []executor.Op{
		{Kind: "uci_delete", Args: []string{"fstab." + StorageSectionName(target)}},
		{Kind: "uci_commit", Args: []string{"fstab"}},
	}
}

// storageMountManaged reports whether the fstab entry for target is one this
// panel created, so it never deletes a mount configured by hand.
func storageMountManaged(target string) bool {
	out, err := deadlineOutput("uci", "-q", "show", "fstab")
	if err != nil {
		return false
	}
	sec := "fstab." + StorageSectionName(target)
	for _, line := range strings.Split(string(out), "\n") {
		if strings.HasPrefix(line, sec+".target=") {
			return true
		}
	}
	return false
}

// procMountsPath is a var so tests can point it elsewhere.
var procMountsPath = "/proc/mounts"

// mountTable returns the device and mount point of everything mounted now, in
// order. The kernel hands the file over in pieces of a page, whatever the size
// of the buffer, so one read misses what was mounted last (USB disks).
func mountTable() ([][2]string, error) {
	data, err := os.ReadFile(procMountsPath)
	if err != nil {
		return nil, err
	}
	var table [][2]string
	for _, line := range strings.Split(string(data), "\n") {
		if fields := strings.Fields(line); len(fields) >= 2 {
			table = append(table, [2]string{fields[0], fields[1]})
		}
	}
	return table, nil
}

// storageTargetFree refuses a mount point that is in use, and one whose fstab
// section belongs to another mount point: names that differ only in case or
// punctuation share it, and writing the entry would replace the other one.
func storageTargetFree(target string, table [][2]string, fstab map[string]uciSection) error {
	for _, m := range table {
		if m[1] == target {
			return fmt.Errorf("%s is already in use by %s", target, m[0])
		}
	}
	if other := fstab[StorageSectionName(target)].Option("target"); other != "" && other != target {
		return fmt.Errorf("%s is too similar to %s, which is already set up: choose another name", target, other)
	}
	return nil
}

// storageFSTypes is the order mount(2) is tried with for a probed type.
// blkid reports every NTFS volume as "ntfs", but a kernel with only ntfs3
// (OpenWrt's kmod-fs-ntfs3) registers "ntfs3": mount("ntfs") answers ENODEV
// there. block-mount already tries ntfs3 first for an "ntfs" entry (fs-ntfs3
// in fstools block.c), so the mount done now takes the same path (#1679).
func storageFSTypes(fstype string) []string {
	if fstype == "ntfs" {
		return []string{"ntfs3", "ntfs"}
	}
	return []string{fstype}
}

// mountStorageDevice does the mount(2) for a detected disk. The syscall is a
// parameter so the flags and data it receives can be asserted in a test.
func mountStorageDevice(mount func(source, target, fstype string, flags uintptr, data string) error, req StorageMountRequest, fstype string) error {
	flags := uintptr(0)
	if req.ReadOnly {
		flags = syscall.MS_RDONLY
	}
	_, data := storageMountOptions(fstype, req.ReadOnly)
	types := storageFSTypes(fstype)
	var err error
	for i, t := range types {
		err = mount(req.Device, req.Target, t, flags, data)
		if err == nil || !errors.Is(err, syscall.ENODEV) || i == len(types)-1 {
			break
		}
	}
	return err
}

// MountStorage mounts a detected disk now and leaves the fstab entry so it
// comes back after a reboot. Read-only is honoured on both.
func MountStorage(req StorageMountRequest) (StorageProbe, error) {
	if !reStorageDevice.MatchString(req.Device) {
		return ProbeStorage(), fmt.Errorf("invalid device %q", req.Device)
	}
	if !validStorageTarget(req.Target) {
		return ProbeStorage(), fmt.Errorf("invalid mount point %q", req.Target)
	}
	table, err := mountTable()
	if err != nil {
		return ProbeStorage(), err
	}
	for _, m := range table {
		if m[0] != req.Device {
			continue
		}
		if m[1] == req.Target {
			return ProbeStorage(), nil
		}
		return ProbeStorage(), fmt.Errorf("%s is already mounted at %s", req.Device, m[1])
	}
	// No fstab yet is an empty one.
	fstab, _ := deadlineOutput("uci", "-q", "show", "fstab")
	if err := storageTargetFree(req.Target, table, parseUCIShow(string(fstab), "fstab")); err != nil {
		return ProbeStorage(), err
	}
	uuid, fstype, err := blockInfoFor(req.Device)
	if err != nil {
		return ProbeStorage(), err
	}
	if err := os.MkdirAll(req.Target, 0755); err != nil {
		return ProbeStorage(), err
	}
	if err := executor.Apply(storageMountOps(req.Target, uuid, fstype, req.ReadOnly), nil); err != nil {
		return ProbeStorage(), err
	}

	if err := mountStorageDevice(syscall.Mount, req, fstype); err != nil {
		// The entry would fail again at boot: take it out.
		_ = executor.Apply(storageUnmountOps(req.Target), nil)
		return ProbeStorage(), fmt.Errorf("mount %s: %w", req.Target, err)
	}
	InvalidateKey("storage")
	return ProbeStorage(), nil
}

// UnmountStorage unmounts and removes the fstab entry, but only for mounts
// this panel created.
func UnmountStorage(target string) (StorageProbe, error) {
	if !validStorageTarget(target) {
		return ProbeStorage(), fmt.Errorf("invalid mount point %q", target)
	}
	if !storageMountManaged(target) {
		return ProbeStorage(), fmt.Errorf("%s was not mounted from this panel", target)
	}
	if err := syscall.Unmount(target, 0); err != nil {
		return ProbeStorage(), fmt.Errorf("unmount %s: %w", target, err)
	}
	if err := executor.Apply(storageUnmountOps(target), nil); err != nil {
		return ProbeStorage(), err
	}
	InvalidateKey("storage")
	return ProbeStorage(), nil
}
