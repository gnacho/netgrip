package server

import (
	"net/http"

	"github.com/gnacho/netgrip/internal/modules"
)

// handleUCIChanges lists the options another session (LuCI, a shell, another
// admin) staged in UCI and did not commit yet.
//
// NetGrip commits the config it writes, so a pending option here arrived from
// outside and would be committed along the next write of that same config.
// The panel surfaces it before that happens. Read only on purpose: reverting
// another admin's staged work from a status banner is not ours to decide.
func (s *Server) handleUCIChanges(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.ProbeUCIChanges())
}
