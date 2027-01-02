package modules

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
)

// releasePubKeyHex is the ed25519 public key embedded in the binary; its
// private half is the NETGRIP_RELEASE_KEY repo secret, which the release
// workflow uses to sign each binary's .sha256 (deploy/sign-release.go).
// Rotating the private key means bumping this constant and cutting a new
// release, or every device would reject the newly signed assets.
const releasePubKeyHex = "b42bff36dbb1cd6891a4f55e5858a7fa29fc5aa4cb5b431d0b6aeeba183fc13c"

func releasePubKey() (ed25519.PublicKey, error) {
	b, err := hex.DecodeString(releasePubKeyHex)
	if err != nil || len(b) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("invalid embedded release public key")
	}
	return ed25519.PublicKey(b), nil
}

const (
	githubRepo = "gnacho/netgrip"
	tmpPath    = "/tmp/netgrip.update"
)

// prevBinaryPath is the post-install rescue copy of the previous binary.
// It lives on tmpfs, never on the overlay: tiny-overlay devices cannot
// afford a second persistent copy of the binary, and no rollback path ever
// consumed the old on-overlay .bak, which just accumulated dead weight and
// eventually made every update fail with ENOSPC (#528). tmpfs survives a
// service restart, which is the risky moment right after an update.
var prevBinaryPath = "/tmp/netgrip.prev"

// binaryAssetName is the release asset for this build's architecture, so an
// unsupported arch (e.g. mipsel before #236) never matches an existing asset
// and the update is not offered/applied with a wrong-architecture binary (#237).
// releaseArch is injected by deploy/build-binaries.sh because runtime.GOARCH
// reports "arm" for the distinct armv5, armv6 and armv7 release binaries.
// It stays empty in local builds and tests, which use the runtime fallback.
var releaseArch string

// packager names who ships this build when it is not us, for example
// "openwrt". It is injected by the feed Makefile. The files then belong to
// the system's package manager, so the panel neither replaces its own binary
// nor rewrites the scripts installed next to it.
var packager string

func defaultReleaseArch() string {
	if runtime.GOARCH == "arm" {
		return "armv7"
	}
	return runtime.GOARCH
}

func binaryAssetName() string {
	arch := releaseArch
	if arch == "" {
		arch = defaultReleaseArch()
	}
	return "netgrip-linux-" + arch
}

// apkArchFile lists the package architectures apk accepts, the native one
// first. Overridable in tests.
var apkArchFile = "/etc/apk/arch"

// apkPackageArch reports the package architecture apk manages on this root
// ("aarch64_cortex-a53", "x86_64"...). Empty means apk is not the package
// manager here, which is the case on OpenWrt 24 and earlier (opkg). It reads
// the file OpenWrt ships because `apk --print-arch` answers with the CPU
// family ("aarch64"), and no release package is named after that (#1804).
// Overridable in tests.
var apkPackageArch = func() string {
	list, _ := os.ReadFile(apkArchFile)
	for arch := range strings.FieldsSeq(string(list)) {
		if arch != "all" && arch != "noarch" {
			return arch
		}
	}
	out, err := deadlineOutput("apk", "--print-arch")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// apkAsset is the release package for a package architecture, with the signed
// digest the self-update verifies before installing it.
type apkAsset struct {
	URL    string
	Size   int64
	Digest string
	Sig    string
}

// apkAssetForRelease finds the package for a package architecture. Assets are
// named after the package architecture since #809, so the self-update can pick
// the exact package instead of guessing a Go ABI.
func apkAssetForRelease(release *ghRelease, arch string) apkAsset {
	if arch == "" {
		return apkAsset{}
	}
	suffix := "-" + arch + ".apk"
	byName := make(map[string]ghAsset, len(release.Assets))
	for _, a := range release.Assets {
		byName[a.Name] = a
	}
	for _, a := range release.Assets {
		if !strings.HasPrefix(a.Name, "netgrip-") || !strings.HasSuffix(a.Name, suffix) {
			continue
		}
		digest, okDigest := byName[a.Name+".sha256"]
		sig, okSig := byName[a.Name+".sha256.sig"]
		if !okDigest || !okSig {
			// A package we cannot verify is not one we install: fall back to
			// the signed binary.
			return apkAsset{}
		}
		return apkAsset{
			URL:    a.BrowserDownloadURL,
			Size:   a.Size,
			Digest: digest.BrowserDownloadURL,
			Sig:    sig.BrowserDownloadURL,
		}
	}
	return apkAsset{}
}

// Overridable in tests.
var (
	githubAPIURL          = "https://api.github.com/repos/" + githubRepo + "/releases/latest"
	githubPagesReleaseURL = "https://gnacho.github.io/netgrip/latest.json"
	runSelfUpdateF        = runSelfUpdate
)

type ghRelease struct {
	TagName string    `json:"tag_name"`
	Body    string    `json:"body"`
	Assets  []ghAsset `json:"assets"`
}

type ghAsset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
	Size               int64  `json:"size"`
}

type SelfUpdateCheck struct {
	Current    string `json:"current"`
	Latest     string `json:"latest"`
	Available  bool   `json:"available"`
	Notes      string `json:"notes"`
	CheckError string `json:"check_error,omitempty"`
	// Packager is set when updates come from the system's package manager.
	Packager  string `json:"packager,omitempty"`
	AssetURL  string `json:"asset_url,omitempty"`
	AssetSize int64  `json:"asset_size,omitempty"`
	// DigestURL and SigURL point at the signed sha256 manifest of the
	// binary and its ed25519 signature, both published beside the asset.
	DigestURL string `json:"digest_url,omitempty"`
	SigURL    string `json:"sig_url,omitempty"`
	// AssetsPending is true when the tag is newer but the downloadable
	// asset has not been published yet (CI uploads assets a few minutes
	// after the release object appears).
	AssetsPending bool `json:"assets_pending,omitempty"`
	// ApkURL points at the release package for this device's package
	// architecture, empty when apk is not in use or the release has none.
	// Installing it keeps the apk database in sync with the binary (#809).
	// The package is verified against its own signed digest (ApkDigestURL
	// and ApkSigURL) before it is handed to apk.
	ApkURL       string `json:"apk_url,omitempty"`
	ApkSize      int64  `json:"apk_size,omitempty"`
	ApkDigestURL string `json:"apk_digest_url,omitempty"`
	ApkSigURL    string `json:"apk_sig_url,omitempty"`
}

// selfUpdateTarget is everything runSelfUpdate needs to fetch and verify a
// release binary: the asset itself plus its signed digest.
type selfUpdateTarget struct {
	// Version is the release tag being installed, which the next start
	// has to confirm it is actually running (#1274).
	Version      string
	AssetURL     string
	AssetSize    int64
	DigestURL    string
	SigURL       string
	ApkURL       string
	ApkSize      int64
	ApkDigestURL string
	ApkSigURL    string
}

type SelfUpdateStatus struct {
	Phase    string `json:"phase"`
	Progress int    `json:"progress"`
	Message  string `json:"message,omitempty"`
	// Unconfirmed is set when the last update installed a version that is
	// not the one that came back (#1274). Without it the panel kept
	// reporting an update as applied while running the old binary.
	Unconfirmed *UnconfirmedUpdate `json:"unconfirmed,omitempty"`
}

var (
	updateMu     sync.Mutex
	updateStatus = SelfUpdateStatus{Phase: "idle"}
	updateCheck  *SelfUpdateCheck
)

// selfUpdateOutcomeHook, when armed, receives the terminal outcome of the
// next self-update so a remote trigger (NetPulse's SSE "upgrade" command,
// #549) can show real progress instead of a silent hang. One-shot: the
// hook is consumed by the first terminal state (success before the
// restart, or any failure) and self-updates started from the panel or the
// scheduler never arm it, so they never report anywhere.
var (
	outcomeHookMu         sync.Mutex
	selfUpdateOutcomeHook func(ok bool, errMsg string)
)

func setSelfUpdateOutcomeHook(f func(ok bool, errMsg string)) {
	outcomeHookMu.Lock()
	defer outcomeHookMu.Unlock()
	selfUpdateOutcomeHook = f
}

// reportSelfUpdateOutcome entrega el resultado terminal al hook armado (si
// hay) y lo consume. Se llama desde el único punto de cada final: el path
// de éxito de runSelfUpdate (antes del restart) y failUpdate.
func reportSelfUpdateOutcome(ok bool, errMsg string) {
	outcomeHookMu.Lock()
	f := selfUpdateOutcomeHook
	selfUpdateOutcomeHook = nil
	outcomeHookMu.Unlock()
	if f != nil {
		f(ok, errMsg)
	}
}

func GetSelfUpdateStatus() SelfUpdateStatus {
	updateMu.Lock()
	out := updateStatus
	updateMu.Unlock()
	// Read outside the status lock: it touches the filesystem, and the
	// record is written by the start path, not by the updater.
	out.Unconfirmed = GetUnconfirmedUpdate()
	return out
}

// failUpdate logs and records a terminal self-update failure. Errors used
// to disappear into the status struct only, which made overlayfs failures
// look like silent hangs (#299).
func failUpdate(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	log.Printf("netgrip: self-update failed: %s", msg)
	setUpdateStatus("error", 0, msg)
	reportSelfUpdateOutcome(false, msg)
	notifyAll("NetGrip",
		"🔴 <b>NetGrip</b>\nSelf-update failed: "+htmlEsc(msg),
		"🔴 NetGrip\nSelf-update failed: "+msg,
		true)
}

func setUpdateStatus(phase string, progress int, msg string) {
	updateMu.Lock()
	updateStatus = SelfUpdateStatus{Phase: phase, Progress: progress, Message: msg}
	updateMu.Unlock()
}

func fetchRelease(client *http.Client, url, currentVersion string) (*ghRelease, error) {
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "netgrip/"+currentVersion)

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("release check returned HTTP %d", resp.StatusCode)
	}

	var release ghRelease
	if err := json.NewDecoder(resp.Body).Decode(&release); err != nil {
		return nil, err
	}
	return &release, nil
}

func CheckSelfUpdate(currentVersion string) *SelfUpdateCheck {
	result := &SelfUpdateCheck{Current: currentVersion, Packager: packager}
	if packager != "" {
		return result
	}
	if currentVersion == "" || currentVersion == "dev" {
		return result
	}

	client := &http.Client{Timeout: 10 * time.Second}
	release, apiErr := fetchRelease(client, githubAPIURL, currentVersion)
	if apiErr != nil {
		var pagesErr error
		release, pagesErr = fetchRelease(client, githubPagesReleaseURL, currentVersion)
		if pagesErr != nil {
			log.Printf("netgrip: self-update check failed: api=%v pages=%v", apiErr, pagesErr)
			result.CheckError = "release check failed"
			return result
		}
	}

	result.Latest = release.TagName
	result.Notes = release.Body
	newer := isNewerVersion(release.TagName, currentVersion)

	for _, a := range release.Assets {
		switch a.Name {
		case binaryAssetName():
			result.AssetURL = a.BrowserDownloadURL
			result.AssetSize = a.Size
		case binaryAssetName() + ".sha256":
			result.DigestURL = a.BrowserDownloadURL
		case binaryAssetName() + ".sha256.sig":
			result.SigURL = a.BrowserDownloadURL
		}
	}

	// Prefer the package manager when apk is in use: installing the release
	// package keeps the database in sync, which the raw binary replace never
	// did (#809).
	if pkg := apkAssetForRelease(release, apkPackageArch()); pkg.URL != "" {
		result.ApkURL = pkg.URL
		result.ApkSize = pkg.Size
		result.ApkDigestURL = pkg.Digest
		result.ApkSigURL = pkg.Sig
	}

	// Only advertise an update once the binary and its signature are
	// actually downloadable: the CI attaches release assets a few minutes
	// after the release object shows up, and an update we cannot verify is
	// not one we will install.
	result.AssetsPending = newer && (result.AssetURL == "" || result.DigestURL == "" || result.SigURL == "")
	result.Available = newer && result.AssetURL != "" && result.DigestURL != "" && result.SigURL != ""

	updateMu.Lock()
	updateCheck = result
	updateMu.Unlock()

	return result
}

// errUpdateRunning refuses a start while another update has the turn.
var errUpdateRunning = errors.New("update already in progress")

// updateBusy reports whether an update in that phase still has the turn. It
// keeps it until the restart: the new binary is in place by then, and a second
// update would replace the rescue copy with it.
func updateBusy(phase string) bool {
	return phase == "downloading" || phase == "installing" || phase == "restarting"
}

// joinRunningUpdate hands onOutcome the result of the update that has the
// turn. An outcome is only reported after its phase is set, so with updateMu
// held (the caller has it) a hook armed here is not too late. One already
// armed stays: it belongs to whoever asked first.
func joinRunningUpdate(phase string, onOutcome func(ok bool, errMsg string)) {
	if onOutcome == nil {
		return
	}
	if phase == "restarting" {
		// Installed, and already reported to whoever was waiting.
		go onOutcome(true, "")
		return
	}
	outcomeHookMu.Lock()
	defer outcomeHookMu.Unlock()
	if selfUpdateOutcomeHook == nil {
		selfUpdateOutcomeHook = onOutcome
	}
}

func StartSelfUpdate(currentVersion string) error {
	return startSelfUpdate(currentVersion, nil)
}

// startSelfUpdate starts an update, and onOutcome gets how it ends. When one
// is already running it answers errUpdateRunning and onOutcome gets the end of
// that one. On any other error onOutcome is never called.
func startSelfUpdate(currentVersion string, onOutcome func(ok bool, errMsg string)) error {
	if packager != "" {
		return fmt.Errorf("this build is packaged by %s: update it with the package manager", packager)
	}
	updateMu.Lock()
	if updateBusy(updateStatus.Phase) {
		joinRunningUpdate(updateStatus.Phase, onOutcome)
		updateMu.Unlock()
		return errUpdateRunning
	}
	ck := updateCheck
	updateMu.Unlock()

	if ck == nil || !ck.Available || ck.AssetURL == "" || ck.DigestURL == "" || ck.SigURL == "" {
		// The cached check may be empty (service restarted after the page
		// loaded) or may predate asset publication; re-check before
		// refusing so a retry from the same page works.
		ck = CheckSelfUpdate(currentVersion)
	}
	if ck == nil || !ck.Available || ck.AssetURL == "" || ck.DigestURL == "" || ck.SigURL == "" {
		if ck != nil && ck.AssetsPending {
			return fmt.Errorf("release assets not published yet, retry shortly")
		}
		return fmt.Errorf("no update available")
	}

	// Take the turn in the same critical section that checks it: the look
	// above is only an early exit, and other starts may have passed it too.
	updateMu.Lock()
	if updateBusy(updateStatus.Phase) {
		joinRunningUpdate(updateStatus.Phase, onOutcome)
		updateMu.Unlock()
		return errUpdateRunning
	}
	updateStatus = SelfUpdateStatus{Phase: "downloading"}
	setSelfUpdateOutcomeHook(onOutcome)
	updateMu.Unlock()

	go runSelfUpdateF(selfUpdateTarget{
		Version:      ck.Latest,
		AssetURL:     ck.AssetURL,
		AssetSize:    ck.AssetSize,
		DigestURL:    ck.DigestURL,
		SigURL:       ck.SigURL,
		ApkURL:       ck.ApkURL,
		ApkSize:      ck.ApkSize,
		ApkDigestURL: ck.ApkDigestURL,
		ApkSigURL:    ck.ApkSigURL,
	}, currentVersion)
	return nil
}

func runSelfUpdate(target selfUpdateTarget, currentVersion string) {
	setUpdateStatus("downloading", 0, "")

	// The binary is the big download, and the one that used to die on a
	// single dropped connection (#811). Retry the request itself; a failure
	// mid-stream restarts the file, which is cheaper than losing the update.
	var (
		resp *http.Response
		err  error
	)
	delay := 2 * time.Second
	for attempt := 1; attempt <= downloadAttempts; attempt++ {
		client := &http.Client{Timeout: 120 * time.Second}
		resp, err = client.Get(target.AssetURL)
		if err == nil && resp.StatusCode == 200 {
			break
		}
		if err == nil {
			err = fmt.Errorf("HTTP %d", resp.StatusCode)
			resp.Body.Close()
		}
		if attempt == downloadAttempts {
			failUpdate("cannot download the release asset after %d attempts, check outbound HTTPS from the router: %v", downloadAttempts, err)
			return
		}
		setUpdateStatus("downloading", 0, "")
		time.Sleep(delay)
		delay *= 2
	}
	defer resp.Body.Close()

	total := target.AssetSize
	if total <= 0 {
		total = resp.ContentLength
	}

	f, err := os.Create(tmpPath)
	if err != nil {
		failUpdate("create temp: %v", err)
		return
	}

	var downloaded int64
	buf := make([]byte, 32*1024)
	for {
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			if _, writeErr := f.Write(buf[:n]); writeErr != nil {
				f.Close()
				os.Remove(tmpPath)
				failUpdate("write: %v", writeErr)
				return
			}
			downloaded += int64(n)
			if total > 0 {
				pct := int(downloaded * 100 / total)
				if pct > 100 {
					pct = 100
				}
				setUpdateStatus("downloading", pct, "")
			}
		}
		if readErr != nil {
			f.Close()
			if readErr != io.EOF {
				os.Remove(tmpPath)
				failUpdate("read: %v", readErr)
				return
			}
			break
		}
	}
	f.Close()
	os.Chmod(tmpPath, 0755)

	// Fail safe: never replace a working binary with one built for another
	// architecture. Check the ELF e_machine against this build's GOARCH.
	if ok, err := elfArchMatches(runtime.GOARCH, tmpPath); err != nil || !ok {
		os.Remove(tmpPath)
		failUpdate("arch mismatch: ok=%v err=%v", ok, err)
		return
	}

	// Verify the signed release digest before installing (#561). A missing
	// or invalid signature is a terminal failure: never install unsigned.
	if target.DigestURL == "" || target.SigURL == "" {
		os.Remove(tmpPath)
		failUpdate("release has no .sha256 signature, refusing to install")
		return
	}
	digestContent, err := downloadBytes(target.DigestURL)
	if err != nil {
		os.Remove(tmpPath)
		failUpdate("download .sha256: %v", err)
		return
	}
	sig, err := downloadBytes(target.SigURL)
	if err != nil {
		os.Remove(tmpPath)
		failUpdate("download .sha256.sig: %v", err)
		return
	}
	if err := verifyReleaseDigest(tmpPath, digestContent, sig); err != nil {
		os.Remove(tmpPath)
		failUpdate("verify: %v", err)
		return
	}
	// Genuine is not the same as newer: see refuseDowngrade (#1332).
	if err := refuseDowngrade(tmpPath, currentVersion); err != nil {
		os.Remove(tmpPath)
		failUpdate("%v", err)
		return
	}

	setUpdateStatus("installing", 100, "")

	currentBin, err := os.Executable()
	if err != nil {
		currentBin = "/usr/sbin/netgrip"
	}
	currentBin = strings.TrimSuffix(currentBin, " (deleted)")

	// Prefer installing the release package when apk is the package manager:
	// the database then records the version actually running, instead of
	// drifting behind a raw binary replace (#809). The raw replace stays as
	// the fallback for opkg devices and for releases without a package.
	installed := false
	if target.ApkURL != "" && target.ApkDigestURL != "" && target.ApkSigURL != "" {
		if err := installViaApk(target, currentBin, currentVersion); err != nil {
			log.Printf("netgrip: self-update: apk install failed: %v (falling back to binary replace)", err)
		} else {
			installed = true
			if err := EnsureSurvival(); err != nil {
				log.Printf("netgrip: self-update: sysupgrade.conf: %v (continuing)", err)
			}
		}
	}
	if !installed {
		// Unlink the running binary, then copy the new one into the freed
		// space. Peak overlay usage stays at one copy, which is what makes
		// self-update fit on tiny ubifs/jffs2 overlays (#528). The unlinked
		// inode stays alive for the running process, so the service keeps
		// working until the restart below; writing over a running binary
		// fails with ETXTBSY and renaming it gives ESTALE on overlayfs
		// (#299), which is why the copy is a remove + create.
		if err := installSelfUpdate(tmpPath, currentBin); err != nil {
			os.Remove(tmpPath)
			failUpdate("install: %v", err)
			return
		}
	}
	os.Remove(tmpPath)

	notifyAll("NetGrip",
		"✅ <b>NetGrip</b>\nSelf-update applied - restarting",
		"✅ NetGrip\nSelf-update applied - restarting",
		true)

	// Refresh the init script (best effort) before restarting, so the new
	// binary is also launched by the current script (#433), and the helper
	// scripts the package ships, which self-update never replaces (#577).
	syncInitScript(currentVersion)
	syncHelperScripts("self-update", currentVersion)

	// Record what the next start has to confirm, before the restart that
	// kills this process. Without it, a binary that installs and then
	// fails to start is remembered as applied (#1274).
	markUpdatePending(PendingUpdate{
		From:   currentVersion,
		To:     target.Version,
		Rescue: prevBinaryPath,
		Binary: currentBin,
		At:     time.Now().Unix(),
	})
	// And arm the one-shot watchdog that restores the rescue copy if the
	// new binary never starts. Best effort: without it the update still
	// applies, it just cannot rescue itself (#1274, part A).
	if err := armUpdateWatchdog(currentBin, prevBinaryPath, target.Version); err != nil {
		log.Printf("netgrip: self-update: watchdog could not be armed, continuing without rollback: %v", err)
	}

	setUpdateStatus("restarting", 100, "")
	reportSelfUpdateOutcome(true, "")
	// Deliberately no deadline: this starts the restart of the panel that
	// is running this code, so a CommandContext would kill it (#1046).
	restartIntoUpdate(exec.Command("/etc/init.d/netgrip", "restart"))
}

// updateRestartGrace is how long the restart gets to replace this process.
var updateRestartGrace = time.Minute

// restartIntoUpdate runs the restart that ends this process. Still being here
// after the grace means it did not work, and the turn is given back: kept, no
// update could start until someone restarted the panel by hand.
func restartIntoUpdate(cmd *exec.Cmd) {
	err := cmd.Run()
	time.Sleep(updateRestartGrace)
	msg := "the update is installed, but the panel did not restart"
	if err != nil {
		msg += ": " + err.Error()
	}
	log.Printf("netgrip: self-update: %s", msg)
	setUpdateStatus("error", 0, msg)
}

// elfMachineByGOARCH maps a Go arch to the ELF e_machine value it expects.
var elfMachineByGOARCH = map[string]uint16{
	"amd64":   62,  // EM_X86_64
	"arm64":   183, // EM_AARCH64
	"arm":     40,  // EM_ARM
	"386":     3,   // EM_386
	"mipsle":  8,   // EM_MIPS (soft-float)
	"mips":    8,   // EM_MIPS
	"riscv64": 243, // EM_RISCV
	"ppc64le": 21,  // EM_PPC64
	"loong64": 258, // EM_LOONGARCH
}

// elfArchMatches verifies the ELF e_machine of a downloaded binary matches the
// given Go architecture, refusing cross-architecture installs (#237).
func elfArchMatches(goarch, path string) (bool, error) {
	want, ok := elfMachineByGOARCH[goarch]
	if !ok {
		// Unknown arch: fail closed (refuse) to avoid bricking.
		return false, fmt.Errorf("unknown architecture %q", goarch)
	}
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer f.Close()
	hdr := make([]byte, 20)
	if _, err := io.ReadFull(f, hdr); err != nil {
		return false, err
	}
	if hdr[0] != 0x7f || hdr[1] != 'E' || hdr[2] != 'L' || hdr[3] != 'F' {
		return false, fmt.Errorf("not an ELF file")
	}
	// e_machine is at offset 18 (2 bytes), in the endianness declared by
	// EI_DATA (offset 5): 1 = LSB (little-endian), 2 = MSB (big-endian).
	// Big-endian targets (GOARCH=mips) ship big-endian ELF headers, so a
	// fixed little-endian read rejects the correct binary (#513).
	var order binary.ByteOrder = binary.LittleEndian
	if hdr[5] == 2 {
		order = binary.BigEndian
	}
	return order.Uint16(hdr[18:20]) == want, nil
}

// apkAddInstall runs the package install. It is a var so tests can stub the
// package manager.
var apkAddInstall = func(apkPath string) ([]byte, error) {
	return deadlineCombined(deadlineAction, "apk", "add", "--no-scripts", "--allow-untrusted", "--force-overwrite", apkPath)
}

// apkUnpin turns the entry `apk add <file>` leaves in /etc/apk/world, which
// names that exact package by its hash, back into a plain "netgrip". With the
// hash there, `apk upgrade` never moves NetGrip again on a router that uses
// the package feed (#1804). The installed version satisfies the plain name,
// so nothing is downloaded or reinstalled. A var so tests can stub it.
var apkUnpin = func() ([]byte, error) {
	return deadlineCombined(deadlineAction, "apk", "add", "--no-scripts", "--no-network", "netgrip")
}

// verifyPackageRelease checks a downloaded release asset against its signed
// digest. A var so tests can inject a failure.
var verifyPackageRelease = verifyReleaseDigest

// installViaApk records the release in the apk database, so the package
// version reported by apk matches the binary actually running (#809).
//
// Packages are not signed by apk itself (the OpenWrt SDK cannot sign them,
// #296), so the install goes in with --allow-untrusted and trust comes from
// the release digest instead: the .apk is checked against its own signed
// sha256 before apk sees it. The packaged binary is not byte-identical to the
// release binary (the SDK packs it separately), which is why the package, not
// the unpacked file, is what gets verified.
//
// --no-scripts keeps the package post-install from restarting the service in
// the middle of the update, which would kill the progress/outcome hooks; the
// init script is refreshed and the service restarted by the caller.
func installViaApk(target selfUpdateTarget, currentBin, currentVersion string) error {
	apkPath := tmpPath + ".apk"
	if err := downloadToFile(target.ApkURL, apkPath); err != nil {
		return fmt.Errorf("download apk: %w", err)
	}
	defer os.Remove(apkPath)

	digestContent, err := downloadBytes(target.ApkDigestURL)
	if err != nil {
		return fmt.Errorf("download apk .sha256: %w", err)
	}
	sig, err := downloadBytes(target.ApkSigURL)
	if err != nil {
		return fmt.Errorf("download apk .sha256.sig: %w", err)
	}
	if err := verifyPackageRelease(apkPath, digestContent, sig); err != nil {
		return fmt.Errorf("verify apk: %w", err)
	}

	if err := copyFile(currentBin, prevBinaryPath); err != nil {
		log.Printf("netgrip: self-update: rescue copy to %s: %v (continuing)", prevBinaryPath, err)
	}

	if out, err := apkAddInstall(apkPath); err != nil {
		return fmt.Errorf("apk add: %w: %s", err, strings.TrimSpace(string(out)))
	}
	if out, err := apkUnpin(); err != nil {
		log.Printf("netgrip: self-update: apk keeps NetGrip pinned to this package, run \"apk add netgrip\" to let apk upgrade it again: %v: %s", err, strings.TrimSpace(string(out)))
	}
	// The .apk carries its own signed digest, and that signature says as
	// little about which release it is as the binary's does: an old genuine
	// package passes the same way. The binary in tmpPath has already been
	// checked and is known to be newer, so what the package left behind has
	// to agree with it (#1332).
	if err := refuseDowngrade(currentBin, currentVersion); err != nil {
		log.Printf("netgrip: self-update: the package installed an older build, putting the verified one in its place: %v", err)
		if err := installSelfUpdate(tmpPath, currentBin); err != nil {
			return fmt.Errorf("the package was a downgrade and the verified binary could not replace it: %w", err)
		}
	}
	return nil
}

// installSelfUpdate replaces currentBin with the downloaded binary in
// tmpPath, using at most one copy's worth of space on the target
// filesystem: the previous binary is unlinked first, which frees its
// space for the new copy. Tiny overlays (tens of MB) cannot hold the old
// binary, a staged copy and a backup at the same time, and that triple
// accounting is what used to fail with ENOSPC (#528).
//
// The rescue copy of the old binary goes to tmpfs, best effort: it is what
// the detached watchdog restores when the new binary never starts (#1274,
// part A), and what the panel names in the unconfirmed record's recovery
// command while it is still there.
func installSelfUpdate(tmpPath, currentBin string) error {
	// No rescue copy, no update: the current binary is unlinked below, and
	// without the copy a failed write (ENOSPC halfway, a flash error) left
	// the router with no panel on disk at the next restart and nothing for
	// the watchdog to put back.
	//
	// The one exception is a current binary that is already gone (a
	// previous partial install): there is nothing to lose, and refusing
	// would block the very update that repairs it.
	hadCurrent := true
	if err := copyFile(currentBin, prevBinaryPath); err != nil {
		if _, statErr := os.Stat(currentBin); !errors.Is(statErr, os.ErrNotExist) {
			os.Remove(prevBinaryPath)
			return fmt.Errorf("rescue copy to %s: %w (update aborted, nothing changed)", prevBinaryPath, err)
		}
		hadCurrent = false
		log.Printf("netgrip: self-update: no current binary at %s to rescue (continuing)", currentBin)
	}
	fail := func(cause error) error {
		if !hadCurrent {
			return cause
		}
		return restorePrevBinary(currentBin, cause)
	}

	info, err := os.Stat(tmpPath)
	if err != nil {
		return fmt.Errorf("stat downloaded binary: %w", err)
	}

	dir := filepath.Dir(currentBin)

	// The current binary is unlinked below before the new copy lands. Its
	// space only counts towards the budget when the unlink really frees it
	// (see freedByUnlink, #1931).
	// The rescue copy is no longer only for hand recovery: right before
	// the restart the updater arms a detached watchdog that restores this
	// copy when the new binary never starts (#1274, part A).
	freed := freedByUnlink(currentBin)

	if !spaceFor(dir, uint64(info.Size()), freed) {
		// Best effort: drop the package cache to make room on tiny
		// overlays. No-op where the directory does not exist.
		os.RemoveAll(apkCachePath)
		if !spaceFor(dir, uint64(info.Size()), freed) {
			return fmt.Errorf("not enough space on %s for the new binary (need ~%d bytes)", dir, info.Size())
		}
	}

	// The running process keeps the unlinked inode alive, so the service
	// is unaffected until the post-update restart.
	if err := os.Remove(currentBin); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove current binary: %w", err)
	}
	if err := copyFile(tmpPath, currentBin); err != nil {
		return fail(fmt.Errorf("write new binary: %w", err))
	}
	// What landed on flash must be what was verified: the signature was
	// checked on tmpPath, not on the copy.
	if same, err := sameContent(tmpPath, currentBin); err != nil || !same {
		if err == nil {
			err = errors.New("content differs from the verified download")
		}
		return fail(fmt.Errorf("verify new binary: %w", err))
	}
	if err := os.Chmod(currentBin, 0755); err != nil {
		return fail(fmt.Errorf("chmod new binary: %w", err))
	}
	return nil
}

// restorePrevBinary puts the rescue copy back after a failed install, so the
// next restart still finds a working panel, and reports cause together with
// any failure to restore.
func restorePrevBinary(currentBin string, cause error) error {
	os.Remove(currentBin)
	if err := copyFile(prevBinaryPath, currentBin); err != nil {
		return fmt.Errorf("%w; restoring the previous binary ALSO failed: %v (recover with: cp %s %s)", cause, err, prevBinaryPath, currentBin)
	}
	if err := os.Chmod(currentBin, 0755); err != nil {
		return fmt.Errorf("%w; previous binary restored but chmod failed: %v", cause, err)
	}
	return fmt.Errorf("%w; previous binary restored", cause)
}

// sameContent compares two files by sha256.
func sameContent(a, b string) (bool, error) {
	ha, err := fileSHA256(a)
	if err != nil {
		return false, err
	}
	hb, err := fileSHA256(b)
	if err != nil {
		return false, err
	}
	return ha == hb, nil
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// apkCachePath is the package cache the install drops to make room. A
// variable so a test that reaches that branch does not touch the host's.
var apkCachePath = "/etc/apk/cache"

// runningExePath names the binary of this process. A variable so tests can
// point it elsewhere.
var runningExePath = "/proc/self/exe"

// freedByUnlink is what unlinking currentBin gives back to the filesystem
// before the new binary is written.
//
// Counting the old binary lets a tiny overlay take an update whose swap fits
// even though the new binary alone does not (#547). But the path normally is
// this very process, and a running binary keeps its blocks until it exits:
// the unlink frees nothing until the restart. Counting it then let the check
// pass on a nearly full overlay and the copy run out of space, with the
// rescue copy needing that same space to come back (#1931).
//
// So it only counts when the path is no longer the running binary (an
// earlier update already swapped it and the restart never came). When that
// cannot be told, it does not count, which errs towards refusing: a false
// "not enough"
// only fails the update cleanly, before anything is touched. Apparent size
// overestimates what ubifs frees, the safe direction as well.
func freedByUnlink(currentBin string) uint64 {
	cur, err := os.Stat(currentBin)
	if err != nil || cur.Size() <= 0 {
		return 0
	}
	self, err := os.Stat(runningExePath)
	if err != nil || os.SameFile(cur, self) {
		return 0
	}
	return uint64(cur.Size())
}

// spaceFor reports whether dir has at least needed bytes available plus a
// small headroom, counting freed bytes that the install is about to
// release (the current binary being replaced). Unknown filesystems (statfs
// failure) are treated as having room so the update is never blocked by an
// exotic mount.
func spaceFor(dir string, needed, freed uint64) bool {
	free, ok := statfsAvail(dir)
	if !ok {
		return true
	}
	return free+freed >= needed+(1<<20)
}

// statfsAvail is the space an unprivileged write can use on dir's
// filesystem; ok is false when statfs cannot tell. A variable so tests can
// stage a nearly full overlay.
var statfsAvail = func(dir string) (uint64, bool) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil || st.Bsize <= 0 {
		return 0, false
	}
	return uint64(st.Bavail) * uint64(st.Bsize), true
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer out.Close()

	if _, err := io.Copy(out, in); err != nil {
		return err
	}
	// The process is restarted right after an install; without a sync a
	// power cut in that window can leave a truncated binary on flash.
	if err := out.Sync(); err != nil {
		return err
	}
	return out.Close()
}

// isNewerVersion reports whether tag is strictly newer than current.
// Both accept an optional "v" prefix; comparison is numeric per semver
// field (major.minor.patch). Unparseable versions fall back to
// inequality so dev builds still see updates. The old inequality-only
// check nagged forever after updating (v0.23.0 vs "v0.23.0") and
// reported downgrades as updates (0.23.0 vs v0.22.1).
func isNewerVersion(tag, current string) bool {
	if tag == "" {
		return false
	}
	nt, okT := parseSemver(tag)
	nc, okC := parseSemver(current)
	if !okT || !okC {
		return normalizeVer(tag) != normalizeVer(current)
	}
	for i := 0; i < 3; i++ {
		if nt.num[i] != nc.num[i] {
			return nt.num[i] > nc.num[i]
		}
	}
	// Same numbers: a pre-release precedes the release it leads up to (semver
	// 11), so a box on 0.92.0-preview5 is offered 0.92.0. Without this the
	// updater went quiet for anyone running a build of a version that had
	// since shipped (#1442).
	if nt.pre != nc.pre {
		return nc.pre
	}
	return false
}

func normalizeVer(v string) string {
	return strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(v), "v"), "V")
}

// semver is major.minor.patch plus whether a pre-release suffix follows them.
// The suffix is not ordered against other suffixes: the only question that
// comes up here is whether a build leading up to a version loses to that
// version, and ranking preview5 against rc2 would be inventing a policy
// nothing publishes.
type semver struct {
	num [3]int
	pre bool
}

// packageIteration matches the -r<N> that OpenWrt appends when a package is
// rebuilt without the program changing. It is NOT a pre-release: 0.23.0-r1 is
// the same application as 0.23.0, and treating it as earlier would offer that
// box an update to the version it is already running, forever.
var packageIteration = regexp.MustCompile(`^r[0-9]+$`)

// parseSemver extracts major.minor.patch and notes a pre-release suffix;
// ok=false when the numbers do not parse.
func parseSemver(v string) (out semver, ok bool) {
	s := normalizeVer(v)
	// Build metadata (+sha) is ignored for precedence per semver 10; a dash
	// introduces a suffix that may or may not count.
	if i := strings.IndexByte(s, '+'); i >= 0 {
		s = s[:i]
	}
	if i := strings.IndexByte(s, '-'); i >= 0 {
		out.pre = !packageIteration.MatchString(s[i+1:])
		s = s[:i]
	}
	var a, b, c int
	if n, _ := fmt.Sscanf(s, "%d.%d.%d", &a, &b, &c); n != 3 {
		return semver{}, false
	}
	out.num = [3]int{a, b, c}
	return out, true
}

// downloadAttempts is how many times a release asset fetch is tried. The check
// itself (api.github.com) and the asset host (github.com, raw.githubusercontent.com)
// are different endpoints, and on some networks the first one answers while the
// others drop the connection: a single attempt lost the whole update (#811).
const downloadAttempts = 4

// downloadBytesWithRetry fetches a small asset, retrying transient failures
// with a short backoff. The final error says how many attempts were made, so
// the panel can tell the user what to look at instead of one raw dial error.
func downloadBytesWithRetry(url string, attempts int, baseDelay time.Duration) ([]byte, error) {
	if attempts < 1 {
		attempts = 1
	}
	var lastErr error
	delay := baseDelay
	for i := 0; i < attempts; i++ {
		if i > 0 && delay > 0 {
			time.Sleep(delay)
			delay *= 2
		}
		body, err := downloadBytesOnce(url)
		if err == nil {
			return body, nil
		}
		lastErr = err
	}
	return nil, fmt.Errorf("cannot download the release asset after %d attempts, check outbound HTTPS from the router: %w", attempts, lastErr)
}

func downloadBytesOnce(url string) ([]byte, error) {
	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(resp.Body)
}

// downloadToFile streams a release asset to path.
func downloadToFile(url, path string) error {
	client := &http.Client{Timeout: 120 * time.Second}
	resp, err := client.Get(url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, resp.Body); err != nil {
		f.Close()
		os.Remove(path)
		return err
	}
	return f.Close()
}

// downloadBytes fetches a small release asset (digest/signature) into memory,
// retrying a transient failure.
func downloadBytes(url string) ([]byte, error) {
	return downloadBytesWithRetry(url, downloadAttempts, 2*time.Second)
}

// verifyReleaseDigest checks the ed25519 signature over the .sha256 file
// contents and that the downloaded binary matches that digest, using the
// embedded release public key. Fail-closed: any mismatch refuses the update.
func verifyReleaseDigest(binaryPath string, digestContent, sig []byte) error {
	pub, err := releasePubKey()
	if err != nil {
		return err
	}
	return verifyDigestWithKey(pub, binaryPath, digestContent, sig)
}

// askBinaryVersion runs a verified release binary to find out what it is. A
// var so tests do not need a real one.
//
// Running it is safe at this point and nowhere earlier: the signature and the
// digest have already been checked, so this is a genuine netgrip build - the
// only open question is which one.
var askBinaryVersion = func(path string) (string, error) {
	out, err := deadlineCombined(deadlineAction, path, "-version")
	if err != nil {
		return "", fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out)))
	}
	// -version prints the bare version and nothing else.
	v := strings.TrimSpace(string(out))
	if i := strings.IndexAny(v, " \n\t"); i > 0 {
		v = v[:i]
	}
	if v == "" {
		return "", fmt.Errorf("the binary did not say what version it is")
	}
	return v, nil
}

// refuseDowngrade is the answer to a signature that says nothing about which
// release it belongs to.
//
// The signed message is the bare hex digest: no version, no asset name, no
// architecture. So every digest ever signed stays valid forever, and anyone
// who can steer the download - DNS, a proxy, a compromised mirror - can serve
// an older release with its genuine signature and have it accepted. A
// downgrade to a build with a known, already-fixed bug needs no forgery at
// all (#1332).
//
// Signing a manifest would fix it at the root, but it changes the release
// format for every published version at once. This closes the hole with what
// is already there: ask the verified binary what it is, and refuse anything
// that is not newer than what is running. The answer comes from the artifact
// itself, so it does not matter what the release metadata claimed - that part
// an attacker controls.
func refuseDowngrade(binaryPath, currentVersion string) error {
	if currentVersion == "" || currentVersion == "dev" {
		return nil // a development build has no version to compare against
	}
	got, err := askBinaryVersion(binaryPath)
	if err != nil {
		return fmt.Errorf("cannot tell which version was downloaded: %w", err)
	}
	if !isNewerVersion(got, currentVersion) {
		return fmt.Errorf("the download is %s, which is not newer than the running %s: refusing it as a downgrade", got, currentVersion)
	}
	return nil
}

// verifyDigestWithKey is the key-injected core of verifyReleaseDigest, kept
// separate so tests can sign with a throwaway key.
func verifyDigestWithKey(pub ed25519.PublicKey, binaryPath string, digestContent, sig []byte) error {
	if !ed25519.Verify(pub, digestContent, sig) {
		return fmt.Errorf("release signature verification failed")
	}

	f, err := os.Open(binaryPath)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return err
	}
	got := hex.EncodeToString(h.Sum(nil))
	want := strings.TrimSpace(string(digestContent))
	if !strings.EqualFold(got, want) {
		return fmt.Errorf("binary sha256 mismatch: expected %s, got %s", want, got)
	}
	return nil
}
