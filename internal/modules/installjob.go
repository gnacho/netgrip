package modules

import (
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"sync"

	"github.com/gnacho/netgrip/internal/executor"
)

// InstallPhase is the lifecycle phase of the async package install job.
type InstallPhase string

const (
	InstallPhaseIdle       InstallPhase = "idle"
	InstallPhaseUpdating   InstallPhase = "updating"
	InstallPhaseInstalling InstallPhase = "installing"
	InstallPhaseDone       InstallPhase = "done"
	InstallPhaseError      InstallPhase = "error"
)

// InstallProgress is a point-in-time snapshot of the install job (polled by
// the UI). One job is active at a time (single-router panel).
type InstallProgress struct {
	Phase     InstallPhase `json:"phase"`
	Total     int          `json:"total"`
	Done      int          `json:"done"`
	Current   string       `json:"current,omitempty"`
	Installed []string     `json:"installed,omitempty"`
	Error     string       `json:"error,omitempty"`
}

var installJob struct {
	mu    sync.Mutex
	state InstallProgress
	// busy is the turn: held by the job, or by a request that installs,
	// removes or upgrades while it answers.
	busy bool
}

// ErrPackagesBusy refuses a package operation while another one runs.
var ErrPackagesBusy = errors.New("an install is already in progress")

// PackagesBusy returns ErrPackagesBusy while an operation has the turn. It is
// an early exit for callers that ask the package manager or write something
// before they start a job. Whoever goes on still has to take the turn.
func PackagesBusy() error {
	installJob.mu.Lock()
	defer installJob.mu.Unlock()
	if installJob.busy {
		return ErrPackagesBusy
	}
	return nil
}

func takePackageTurn() error {
	installJob.mu.Lock()
	defer installJob.mu.Unlock()
	if installJob.busy {
		return ErrPackagesBusy
	}
	installJob.busy = true
	return nil
}

func releasePackageTurn() {
	installJob.mu.Lock()
	installJob.busy = false
	installJob.mu.Unlock()
}

// JobStatus returns a copy of the current install progress.
func JobStatus() InstallProgress {
	installJob.mu.Lock()
	defer installJob.mu.Unlock()
	s := installJob.state
	s.Installed = append([]string(nil), installJob.state.Installed...)
	return s
}

func setInstallJob(s InstallProgress) {
	installJob.mu.Lock()
	installJob.state = s
	installJob.mu.Unlock()
}

// endInstallJob sets the final state and gives the turn back in one step, so
// whoever reads that the job ended can start the next one.
func endInstallJob(s InstallProgress) {
	installJob.mu.Lock()
	installJob.state = s
	installJob.busy = false
	installJob.mu.Unlock()
}

// StartInstallPackages launches an async install of the given packages (one at
// a time) and returns immediately. On opkg it refreshes the indexes first.
// It returns ErrPackagesBusy while another operation has the turn. Every
// command of the job has a deadline, so a hung one ends as a failed job.
func StartInstallPackages(pkgs []string) (InstallProgress, error) {
	if err := takePackageTurn(); err != nil {
		return InstallProgress{}, err
	}
	total := len(pkgs)
	setInstallJob(InstallProgress{Phase: InstallPhaseUpdating, Total: total, Installed: []string{}})

	go func() {
		// opkg needs fresh feed indexes; apk does not.
		if _, err := exec.LookPath("apk"); err != nil {
			setInstallJob(InstallProgress{Phase: InstallPhaseUpdating, Total: total, Current: "opkg update", Installed: []string{}})
			if out, err := deadlineCombined(deadlineAction, "opkg", "update"); err != nil {
				failInstall(fmt.Sprintf("opkg update: %s", strings.TrimSpace(string(out))))
				return
			}
		}

		setInstallJob(InstallProgress{Phase: InstallPhaseInstalling, Total: total, Installed: []string{}})
		for i, pkg := range pkgs {
			setInstallJob(InstallProgress{Phase: InstallPhaseInstalling, Total: total, Done: i, Current: pkg, Installed: installedSnapshot()})
			if err := executor.Run(executor.Op{Kind: "pkg_add", Args: []string{pkg}}); err != nil {
				failInstall(fmt.Sprintf("install %s: %s", pkg, err))
				return
			}
			if hook, ok := installHooks[pkg]; ok {
				hook()
			}
			if pkgInstalled(pkg) {
				installJob.mu.Lock()
				installJob.state.Done = i + 1
				installJob.state.Installed = append(installJob.state.Installed, pkg)
				installJob.mu.Unlock()
			} else {
				setInstallJob(InstallProgress{Phase: InstallPhaseInstalling, Total: total, Done: i + 1, Current: pkg, Installed: installedSnapshot()})
			}
		}

		restartNetworkIfProtoStale()
		endInstallJob(InstallProgress{Phase: InstallPhaseDone, Total: total, Done: total, Installed: installedSnapshot()})
	}()

	return JobStatus(), nil
}

// installHooks run right after their package is installed. Only packages
// whose postinst starts something the panel replaces belong here: lighttpd's
// own service binds port 80 and takes the web UI with it (#884).
var installHooks = map[string]func(){
	"lighttpd": disableStockLighttpd,
}

func installedSnapshot() []string {
	installJob.mu.Lock()
	defer installJob.mu.Unlock()
	return append([]string(nil), installJob.state.Installed...)
}

func failInstall(msg string) {
	endInstallJob(InstallProgress{Phase: InstallPhaseError, Error: msg, Installed: installedSnapshot()})
}
