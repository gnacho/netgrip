package modules

import (
	"errors"
	"fmt"
	"log"
	"regexp"

	"github.com/gnacho/netgrip/internal/executor"
)

// undoLog remembers the configs that could not be put back while a change is
// being undone, so the change does not end up reported as rolled back.
type undoLog struct{ err error }

func (u *undoLog) restore(config, snap string) {
	if err := executor.Restore(config, snap); err != nil {
		u.err = errors.Join(u.err, fmt.Errorf("%s: %w", config, err))
	}
}

// reRolledBack matches the end of the errors that already announce the undo.
var reRolledBack = regexp.MustCompile(`([,;] (configuration )?rolled back|; previous config(uration)? restored|, restored the previous firewall)$`)

// report corrects the results of a change whose undo failed. It is meant to be
// deferred with the named results; rolledBack is nil when there is no such
// result.
func (u *undoLog) report(rolledBack *bool, err *error) {
	if u.err == nil {
		return
	}
	log.Printf("netgrip: rollback incomplete: %v", u.err)
	if rolledBack != nil {
		*rolledBack = false
	}
	if *err == nil {
		*err = fmt.Errorf("rollback incomplete: %w", u.err)
		return
	}
	cause := *err
	if msg := cause.Error(); reRolledBack.MatchString(msg) {
		cause = errors.New(reRolledBack.ReplaceAllString(msg, ""))
	}
	*err = undone(cause, u.err)
}
