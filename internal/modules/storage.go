package modules

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/gnacho/netgrip/internal/executor"
)

// Deadlines for the storage probes and the service actions (#1046). A UCI
// read behind a lock or an init script that never returns used to hold the
// request that asked; vars so the tests can shorten them.
var (
	storageProbeTimeout  = 10 * time.Second
	storageActionTimeout = 60 * time.Second
)

// storageOutput returns stdout only: the value parsers below would otherwise
// read a warning as data.
func storageOutput(timeout time.Duration, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = 5 * time.Second
	return cmd.Output()
}

// storageCombined keeps stderr, for the loose checks (enabled, pidof) that
// only look at whether something was printed.
func storageCombined(timeout time.Duration, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = 5 * time.Second
	return cmd.CombinedOutput()
}

// diskUsage reads the usage of a mount point with statfs.
//
// The probe used to shell out to `df -B1`, and busybox df has no -B option:
// on every OpenWrt image the call failed and each mounted disk came back with
// its size and a zero usage. statfs needs no external binary.
func diskUsage(mountPoint string) (size, used, free uint64, err error) {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(mountPoint, &stat); err != nil {
		return 0, 0, 0, err
	}
	return usageFromStat(stat.Blocks, stat.Bfree, stat.Bavail, uint64(stat.Bsize))
}

// usageFromStat turns statfs counters into the bytes df prints: the size is the
// whole filesystem, the usage is what is taken and the free space is what a
// normal user can still write.
func usageFromStat(blocks, bfree, bavail, blockSize uint64) (size, used, free uint64, err error) {
	if blockSize == 0 {
		return 0, 0, 0, fmt.Errorf("block size is zero")
	}
	if bfree > blocks {
		bfree = blocks
	}
	return blocks * blockSize, (blocks - bfree) * blockSize, bavail * blockSize, nil
}

type StorageDevice struct {
	Name       string `json:"name"`
	Path       string `json:"path"`
	FSType     string `json:"fs_type"`
	SizeBytes  uint64 `json:"size_bytes"`
	UsedBytes  uint64 `json:"used_bytes"`
	FreeBytes  uint64 `json:"free_bytes"`
	MountPoint string `json:"mount_point,omitempty"`
	// Managed: la entrada de fstab la creó este panel, así que se puede
	// desmontar desde aquí sin pisar una configurada a mano (#739).
	Managed bool `json:"managed"`
}

type StorageService struct {
	Name    string `json:"name"`
	Running bool   `json:"running"`
	Enabled bool   `json:"enabled"`
	// Installed: el paquete está puesto (existe su init script). Sin él la
	// página ofrece instalarlo en vez de un interruptor muerto (#720).
	Installed bool `json:"installed"`
	// Available: el paquete existe en los repos del router. Sin esto la
	// página ofrecía instalar Samba en firmwares que no lo traen (#720).
	Available bool `json:"available"`
	// Paths: carpetas que comparte el servicio (media_dir de minidlna).
	Paths []string `json:"paths"`
}

// storageServiceUCI maps a service to the UCI switch its init script reads
// before starting. minidlna refuses to run with enabled=0 even when the init
// script itself is enabled, so toggling only the symlink left it "on" and
// dead (#747).
var storageServiceUCI = map[string]string{
	"minidlna": "minidlna.config.enabled",
}

// storageServiceProcesses lists the names to try with pidof: the PROG the
// init script launches (minidlnad), then the service name.
func storageServiceProcesses(name string) []string {
	// samba4 no declara PROG: sudaemon es /usr/sbin/samba y levanta smbd/nmbd.
	if name == "samba4" {
		return []string{"samba", "smbd", "nmbd"}
	}
	if data, err := os.ReadFile("/etc/init.d/" + name); err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			line = strings.TrimSpace(line)
			if !strings.HasPrefix(line, "PROG=") {
				continue
			}
			prog := strings.Trim(strings.TrimPrefix(line, "PROG="), "\"'")
			if base := filepath.Base(prog); base != "" && base != "." && base != "/" {
				return []string{base, name, name + "d"}
			}
		}
	}
	return []string{name, name + "d"}
}

// storagePackageAvailable reports whether the router feeds carry at least one
// of the packages. samba4 ships as samba4-server, so the exact name matters.
func storagePackageAvailable(pkgs []string) bool {
	for _, pkg := range pkgs {
		if storageOnePackageAvailable(pkg) {
			return true
		}
	}
	return false
}

func storageOnePackageAvailable(pkg string) bool {
	if pkg == "" {
		return false
	}
	if _, err := exec.LookPath("apk"); err == nil {
		out, err := storageOutput(storageProbeTimeout, "apk", "search", "-x", pkg)
		return err == nil && strings.TrimSpace(string(out)) != ""
	}
	out, err := storageOutput(storageProbeTimeout, "opkg", "list", pkg)
	return err == nil && strings.Contains(string(out), pkg)
}

// storageServicePaths returns the folders a service shares.
func storageServicePaths(name string) []string {
	switch name {
	case "minidlna":
		out, err := storageOutput(storageProbeTimeout, "uci", "-q", "get", "minidlna.config.media_dir")
		if err != nil {
			return []string{}
		}
		return strings.Fields(strings.ReplaceAll(string(out), "\n", " "))
	case "samba4":
		out := []string{}
		for _, sec := range sambaNetgripSections() {
			if p := uciGet("samba4." + sec + ".path"); p != "" {
				out = append(out, p)
			}
		}
		return out
	}
	return []string{}
}

// sambaNetgripSections lists the sambashare sections this panel created.
// Hand-made shares are never touched.
func sambaNetgripSections() []string {
	out, err := storageOutput(storageProbeTimeout, "uci", "-q", "show", "samba4")
	if err != nil {
		return nil
	}
	return netgripShareSections(string(out))
}

// netgripShareSections is sambaNetgripSections over a config already read, in
// the order of the file.
func netgripShareSections(show string) []string {
	var secs []string
	for _, line := range strings.Split(show, "\n") {
		if !strings.HasSuffix(line, "=sambashare") {
			continue
		}
		name := strings.TrimPrefix(strings.SplitN(line, "=", 2)[0], "samba4.")
		if strings.HasPrefix(name, "netgrip_") {
			secs = append(secs, name)
		}
	}
	return secs
}

// sambaSectionName derives the section for a shared folder.
func sambaSectionName(path string) string {
	base := path[strings.LastIndex(path, "/")+1:]
	var b strings.Builder
	for _, r := range strings.ToLower(base) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '_':
			b.WriteRune(r)
		default:
			b.WriteRune('_')
		}
	}
	name := strings.Trim(b.String(), "_")
	if name == "" {
		name = "share"
	}
	return "netgrip_" + name
}

// sambaShare is one folder with the section and the share name it gets.
type sambaShare struct {
	section, name, path string
}

// sambaSavedShares reads the shares in the config: the ones of this panel, and
// the names taken by the ones made by hand. Both come from one read, and a
// read that fails is an error: taken for "no shares", it renamed them all.
func sambaSavedShares() (own []sambaShare, foreign []string, err error) {
	out, err := storageOutput(storageProbeTimeout, "uci", "show", "samba4")
	if err != nil {
		return nil, nil, fmt.Errorf("read the saved shares: %w", err)
	}
	saved := parseUCIShow(string(out), "samba4")
	for _, sec := range netgripShareSections(string(out)) {
		own = append(own, sambaShare{section: sec, name: saved[sec].Option("name"), path: saved[sec].Option("path")})
	}
	for sec, s := range saved {
		if s.Type == "sambashare" && !strings.HasPrefix(sec, "netgrip_") {
			foreign = append(foreign, s.Option("name"))
		}
	}
	return own, foreign, nil
}

// sambaShares names every folder of the list. A folder that is already shared
// keeps its section and name: the page reorders the list, and these shares are
// writable, so a name must not move to another disk. A new folder gets its last
// path element, or that with _2, _3... when the section or the name is in use:
// two folders can end up in the same section (/mnt/sda1/Media and
// /mnt/sdb1/Media, but also My.Docs and my_docs), and the last one used to win.
// The suffix skips the names other new folders have by themselves. SMB ignores
// case in share names.
func sambaShares(paths []string, own []sambaShare, foreign []string) []sambaShare {
	sections, names := map[string]bool{}, map[string]bool{}
	kept := map[string]sambaShare{}
	for _, s := range own {
		// A name edited by hand can be missing, repeated or one that the
		// executor rejects; that folder is named again. The quote is asked
		// for apart: `uci show` hands it over escaped, not as it is stored.
		key := strings.ToLower(s.name)
		unusable := s.name == "" || strings.Contains(s.name, "'") ||
			executor.Validate(executor.Op{Kind: "uci_set", Args: []string{"samba4." + s.section + ".name", s.name}}) != nil
		if _, dup := kept[s.path]; dup || names[key] || unusable || !slices.Contains(paths, s.path) {
			continue
		}
		kept[s.path] = s
		sections[s.section], names[key] = true, true
	}
	for _, name := range foreign {
		names[strings.ToLower(name)] = true
	}
	plain := map[string]bool{}
	for _, p := range paths {
		if _, ok := kept[p]; !ok {
			plain[sambaSectionName(p)] = true
		}
	}
	seen := map[string]bool{}
	var shares []sambaShare
	for _, p := range paths {
		if seen[p] {
			continue
		}
		seen[p] = true
		if s, ok := kept[p]; ok {
			shares = append(shares, s)
			continue
		}
		base := p[strings.LastIndex(p, "/")+1:]
		name, sec := base, sambaSectionName(base)
		for n := 2; sections[sec] || names[strings.ToLower(name)]; n++ {
			candidate := fmt.Sprintf("%s_%d", base, n)
			if s := sambaSectionName(candidate); !plain[s] {
				name, sec = candidate, s
			}
		}
		sections[sec], names[strings.ToLower(name)] = true, true
		shares = append(shares, sambaShare{section: sec, name: name, path: p})
	}
	return shares
}

// storageServicePackages maps the services the page manages to the package
// that provides them.
var storageServicePackages = map[string][]string{
	"samba4":   {"samba4-server"},
	"minidlna": {"minidlna"},
	// #826: WebDAV son cinco paquetes (lighttpd y sus módulos). Lleva la
	// lista entera porque el servicio se llama como el protocolo y no como
	// un paquete.
	"webdav": webdavPackages,
}

// StorageServicePackages returns the packages to install for name, validating
// it against the services the page manages.
func StorageServicePackages(name string) ([]string, error) {
	pkgs, ok := storageServicePackages[name]
	if !ok {
		return nil, fmt.Errorf("unknown storage service %q", name)
	}
	// El init script no basta: el de webdav viaja en el paquete de netgrip y
	// existe aunque no haya lighttpd, así que se comprueba el binario (#836).
	if storageServiceReallyInstalled(name) {
		return nil, nil
	}
	return pkgs, nil
}

type StorageProbe struct {
	Applicable bool `json:"applicable"`
	// Supported: el equipo tiene buses USB, aunque no haya nada enchufado.
	// Antes Applicable exigía un disco y la página decía "no gestionable" en
	// un router con puerto USB, sin llegar a invitar a conectar nada (#636).
	Supported bool `json:"supported"`
	// USBPresent: hay un dispositivo USB conectado (no un hub).
	USBPresent bool `json:"usb_present"`
	// USBStorageLoaded: el kernel tiene el controlador de almacenamiento USB.
	// Sin él el disco no aparece como /dev/sd*, y la página lo dice en vez de
	// fingir que no hay nada enchufado (#737).
	USBStorageLoaded bool             `json:"usb_storage_loaded"`
	Devices          []StorageDevice  `json:"devices"`
	Services         []StorageService `json:"services"`
	// WebDAV (#826) no es un StorageService más: lleva credenciales, puerto
	// y lista de carpetas, y la página lo pinta en su propia tarjeta.
	WebDAV *WebDAVProbe `json:"webdav"`
}

// usbHostPresent reports whether the kernel registered any USB bus: un router
// con puerto USB los tiene aunque esté vacío.
func usbHostPresent() bool {
	entries, err := os.ReadDir("/sys/bus/usb/devices")
	if err != nil {
		return false
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "usb") {
			return true
		}
	}
	return false
}

// usbDevicePresent reports a real USB device (not a root hub) plugged in.
func usbDevicePresent() bool {
	entries, err := os.ReadDir("/sys/bus/usb/devices")
	if err != nil {
		return false
	}
	for _, e := range entries {
		if !strings.Contains(e.Name(), "-") || strings.Contains(e.Name(), ":") {
			continue
		}
		if _, err := os.Stat(filepath.Join("/sys/bus/usb/devices", e.Name(), "idVendor")); err == nil {
			return true
		}
	}
	return false
}

// usbStorageLoaded reports whether the kernel has the USB mass storage driver.
func usbStorageLoaded() bool {
	_, err := os.Stat("/sys/module/usb_storage")
	return err == nil
}

// reStoragePath acepta carpetas dentro de /mnt, con subcarpetas.
var reStoragePath = regexp.MustCompile(`^/mnt(/[A-Za-z0-9._-]+)+$`)

// SetStoragePaths replaces the folders a service shares (#720). Today only
// minidlna exposes a folder list (media_dir).
func SetStoragePaths(name string, paths []string) (StorageProbe, error) {
	if name != "minidlna" && name != "samba4" {
		return ProbeStorage(), fmt.Errorf("folder selection is not available for %q", name)
	}
	if len(paths) == 0 {
		return ProbeStorage(), fmt.Errorf("pick at least one folder")
	}
	for _, p := range paths {
		if !reStoragePath.MatchString(p) {
			return ProbeStorage(), fmt.Errorf("invalid folder %q", p)
		}
		if fi, err := os.Stat(p); err != nil || !fi.IsDir() {
			return ProbeStorage(), fmt.Errorf("%s is not a folder on this router", p)
		}
	}

	err := applyStoragePaths(name, paths)
	return ProbeStorage(), err
}

// storageSettle is how long a service gets to come back after the restart; a
// var so the tests do not wait.
var storageSettle = 2 * time.Second

// applyStoragePaths writes the folder list and restarts the service. If either
// fails, or the service does not come back, the previous config is restored.
func applyStoragePaths(name string, paths []string) error {
	snap, err := executor.Snapshot(name)
	if err != nil {
		return fmt.Errorf("snapshot %s: %w", name, err)
	}
	ops, err := storagePathsOps(name, paths)
	if err != nil {
		return fmt.Errorf("nothing was changed: %w", err)
	}
	wasRunning := storageRunning(name)
	restore := func() error {
		err := executor.Restore(name, snap)
		restartErr := execRun(executor.Op{Kind: "initd", Args: []string{name, "restart"}})
		InvalidateKey("storage")
		if err != nil || restartErr != nil {
			return errors.Join(err, restartErr)
		}
		if wasRunning {
			time.Sleep(storageSettle)
			if !storageRunning(name) {
				return fmt.Errorf("%s did not start again", name)
			}
		}
		return nil
	}

	if err := execOps(ops, nil); err != nil {
		return undone(err, restore())
	}
	InvalidateKey("storage")

	// minidlna no arranca si una carpeta no existe: si no volvió, se restaura.
	time.Sleep(storageSettle)
	if !storageRunning(name) {
		return undone(fmt.Errorf("%s did not come back with those folders", name), restore())
	}
	return nil
}

// storagePathsOps builds the ops for the folder list.
func storagePathsOps(name string, paths []string) ([]executor.Op, error) {
	if name == "samba4" {
		return sambaShareOps(paths)
	}
	ops := []executor.Op{{Kind: "uci_delete", Args: []string{"minidlna.config.media_dir"}}}
	for _, p := range paths {
		ops = append(ops, executor.Op{Kind: "uci_add_list", Args: []string{"minidlna.config.media_dir", p}})
	}
	return append(ops,
		executor.Op{Kind: "uci_commit", Args: []string{"minidlna"}},
		executor.Op{Kind: "initd", Args: []string{"minidlna", "restart"}},
	), nil
}

// sambaShareOps recreates the NetGrip shares for the given folders. Shares
// are guest (no password) and writable: the panel has no Samba user base.
func sambaShareOps(paths []string) ([]executor.Op, error) {
	var ops []executor.Op
	own, foreign, err := sambaSavedShares()
	if err != nil {
		return nil, err
	}
	for _, share := range own {
		ops = append(ops, executor.Op{Kind: "uci_delete", Args: []string{"samba4." + share.section}})
	}
	for _, share := range sambaShares(paths, own, foreign) {
		sec := "samba4." + share.section
		ops = append(ops,
			executor.Op{Kind: "uci_set", Args: []string{sec, "sambashare"}},
			executor.Op{Kind: "uci_set", Args: []string{sec + ".name", share.name}},
			executor.Op{Kind: "uci_set", Args: []string{sec + ".path", share.path}},
			executor.Op{Kind: "uci_set", Args: []string{sec + ".browseable", "yes"}},
			executor.Op{Kind: "uci_set", Args: []string{sec + ".guest_ok", "yes"}},
			executor.Op{Kind: "uci_set", Args: []string{sec + ".read_only", "no"}},
			executor.Op{Kind: "uci_set", Args: []string{sec + ".create_mask", "0666"}},
			executor.Op{Kind: "uci_set", Args: []string{sec + ".dir_mask", "0777"}},
		)
	}
	return append(ops,
		executor.Op{Kind: "uci_commit", Args: []string{"samba4"}},
		executor.Op{Kind: "initd", Args: []string{"samba4", "restart"}},
	), nil
}

func ProbeStorage() StorageProbe {
	devices := detectUSBStorage()
	supported := usbHostPresent()

	// #937: los servicios no dependen de que haya un disco. En esta página se
	// instalan, se encienden y se inspeccionan, y el feed los trae aunque no
	// haya nada enchufado. Devolver la lista vacía hacía que la página dijera
	// "no hay servicios de archivos" cuando lo que faltaba era un disco.
	services := []StorageService{
		probeStorageService("samba4"),
		probeStorageService("minidlna"),
	}

	if len(devices) == 0 {
		return StorageProbe{
			Applicable:       supported, // con puerto USB la página se muestra e invita a conectar
			Supported:        supported,
			USBPresent:       usbDevicePresent(),
			USBStorageLoaded: usbStorageLoaded(),
			Devices:          []StorageDevice{},
			Services:         services,
			WebDAV:           ProbeWebDAV(),
		}
	}

	return StorageProbe{
		Applicable:       true,
		Supported:        true,
		USBPresent:       true,
		USBStorageLoaded: usbStorageLoaded(),
		Devices:          devices,
		Services:         services,
		WebDAV:           ProbeWebDAV(),
	}
}

func detectUSBStorage() []StorageDevice {
	var devices []StorageDevice

	entries, err := os.ReadDir("/sys/block")
	if err != nil {
		return devices
	}

	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasPrefix(name, "sd") {
			continue
		}

		devPath := filepath.Join("/sys/block", name, "device")
		if _, err := os.Stat(devPath); err != nil {
			continue
		}

		dev := StorageDevice{Name: name, Path: "/dev/" + name}

		sizePath := filepath.Join("/sys/block", name, "size")
		if data, err := os.ReadFile(sizePath); err == nil {
			sectors, err := strconv.ParseUint(strings.TrimSpace(string(data)), 10, 64)
			if err == nil {
				dev.SizeBytes = sectors * 512
			}
		}

		partName := name + "1"
		partPath := filepath.Join("/sys/block", name, partName)
		if _, err := os.Stat(partPath); err == nil {
			dev.Name = partName
			dev.Path = "/dev/" + partName
		}

		mounts, _ := os.Open("/proc/mounts")
		if mounts != nil {
			scanner := bufio.NewScanner(mounts)
			for scanner.Scan() {
				fields := strings.Fields(scanner.Text())
				if len(fields) >= 3 && fields[0] == dev.Path {
					dev.MountPoint = fields[1]
					dev.FSType = fields[2]
					break
				}
			}
			mounts.Close()
		}

		if dev.MountPoint != "" {
			dev.Managed = storageMountManaged(dev.MountPoint)
			if size, used, free, err := diskUsage(dev.MountPoint); err == nil {
				dev.SizeBytes = size
				dev.UsedBytes = used
				dev.FreeBytes = free
			}
		}

		devices = append(devices, dev)
	}

	return devices
}

func probeStorageService(name string) StorageService {
	svc := StorageService{Name: name}

	svc.Installed = storageServiceReallyInstalled(name)
	svc.Available = svc.Installed || storagePackageAvailable(storageServicePackages[name])
	svc.Paths = storageServicePaths(name)

	out, err := storageCombined(storageProbeTimeout, "/etc/init.d/"+name, "enabled")
	initEnabled := err == nil && strings.TrimSpace(string(out)) == ""
	if key, ok := storageServiceUCI[name]; ok {
		// Arrancará al bootear solo si el switch propio también está a 1.
		svc.Enabled = initEnabled && uciGet(key) == "1"
	} else {
		svc.Enabled = initEnabled
	}

	svc.Running = storageRunning(name)

	return svc
}

// storageRunning reports whether one of the processes of the service is there.
func storageRunning(name string) bool {
	for _, proc := range storageServiceProcesses(name) {
		out, err := storageCombined(storageProbeTimeout, "pidof", proc)
		if err == nil && strings.TrimSpace(string(out)) != "" {
			return true
		}
	}
	return false
}

func SetStorageService(name string, action string) error {
	InvalidateKey("storage")
	if action != "enable" && action != "disable" {
		return nil
	}
	// Only the services this page manages (#1484). The name used to go
	// straight into /etc/init.d/<name>: "disable" on firewall or network
	// stopped them, and a "../" path ran another binary.
	if _, ok := storageServicePackages[name]; !ok {
		return fmt.Errorf("unknown storage service %q", name)
	}

	initPath := "/etc/init.d/" + name
	if _, err := os.Stat(initPath); err != nil {
		return err
	}

	// Sin este switch el servicio queda "encendido" y muerto (#747).
	if key, ok := storageServiceUCI[name]; ok {
		val := "0"
		if action == "enable" {
			val = "1"
		}
		cfg := strings.SplitN(key, ".", 2)[0]
		ops := []executor.Op{
			{Kind: "uci_set", Args: []string{key, val}},
			{Kind: "uci_commit", Args: []string{cfg}},
		}
		if err := executor.Apply(ops, nil); err != nil {
			return err
		}
	}

	_, _ = storageCombined(storageActionTimeout, initPath, action)

	if action == "enable" {
		_, _ = storageCombined(storageActionTimeout, initPath, "restart")
	} else {
		_, _ = storageCombined(storageActionTimeout, initPath, "stop")
	}

	return nil
}
