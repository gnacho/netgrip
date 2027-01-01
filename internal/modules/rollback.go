package modules

import (
	"errors"
	"fmt"
	"io/fs"
	"log"
	"regexp"
	"time"

	"github.com/gnacho/netgrip/internal/executor"
)

// undoLog remembers what went wrong while a change was being undone, so the
// change does not end up reported as rolled back: the configs that could not be
// put back, and the services that did not take the restored ones.
type undoLog struct{ err, reloadErr error }

func (u *undoLog) restore(config, snap string) {
	err := executor.Restore(config, snap)
	if errors.Is(err, executor.ErrStagedNotDropped) {
		// The config is back: this is a note for the log, not a failure.
		log.Printf("netgrip: rollback: %v", err)
		return
	}
	if err != nil {
		u.err = errors.Join(u.err, fmt.Errorf("%s: %w", config, err))
	}
}

// reload runs the reload or restart that follows a restore.
func (u *undoLog) reload(op executor.Op) {
	err := execRun(op)
	if op.Kind == "initd" && op.Args[0] == "firewall" && !serviceEnabledFn("firewall") {
		return // an access point has no firewall loaded, and the reload fails
	}
	u.reloaded(err)
}

// reloaded takes the result of a reload that already ran. A service without an
// init script is not installed and has nothing to reload.
func (u *undoLog) reloaded(err error) {
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		u.reloadErr = errors.Join(u.reloadErr, err)
	}
}

// serviceRunningFn and serviceSettle, the wait between two looks at a service,
// are vars for the tests.
var (
	serviceRunningFn = executor.ServiceRunning
	serviceSettle    = time.Second
)

// serviceState is a service as it was before a change.
type serviceState struct {
	name             string
	enabled, running bool
	isRunning        func() bool
}

// noteService takes the state of a service. isRunning is nil when the init
// script can tell.
func noteService(name string, isRunning func() bool) serviceState {
	if isRunning == nil {
		isRunning = func() bool { return serviceRunningFn(name) }
	}
	return serviceState{name, serviceEnabledFn(name), isRunning(), isRunning}
}

// service puts a service back as it was: running on the restored config, or
// stopped. The init scripts answer well even when nothing came up, so it looks.
func (u *undoLog) service(was serviceState) {
	u.reloaded(restoreService(was.name, was.enabled, was.running))
	for range 5 {
		time.Sleep(serviceSettle)
		if was.isRunning() == was.running {
			return
		}
	}
	if was.running {
		u.reloaded(fmt.Errorf("%s did not start again", was.name))
	} else {
		u.reloaded(fmt.Errorf("%s is still running", was.name))
	}
}

// reRolledBack matches the end of the errors that already announce the undo.
var reRolledBack = regexp.MustCompile(`([,;] (configuration )?rolled back|; previous config(uration)? restored|, restored the previous firewall)$`)

// report corrects the results of a change whose undo failed. It is meant to be
// deferred with the named results; rolledBack is nil when there is no such
// result.
func (u *undoLog) report(rolledBack *bool, err *error) {
	var failed error
	switch {
	case u.err != nil:
		failed = fmt.Errorf("rollback incomplete: %w", errors.Join(u.err, u.reloadErr))
	case u.reloadErr != nil:
		failed = fmt.Errorf("previous settings restored, but the service was not reloaded: %w", u.reloadErr)
	default:
		return
	}
	log.Printf("netgrip: %v", failed)
	if rolledBack != nil {
		*rolledBack = false
	}
	if *err == nil {
		*err = failed
		return
	}
	cause := *err
	if msg := cause.Error(); reRolledBack.MatchString(msg) {
		cause = errors.New(reRolledBack.ReplaceAllString(msg, ""))
	}
	*err = fmt.Errorf("%w; %w", cause, failed)
}
