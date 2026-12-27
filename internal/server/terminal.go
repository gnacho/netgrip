package server

import (
	"context"
	"net/http"
	"time"

	"github.com/gnacho/netgrip/internal/auth"
	"github.com/gnacho/netgrip/internal/modules"
)

// terminalRecheckEvery bounds how long a terminal outlives its login. The
// check reads two small files and starts no process.
const terminalRecheckEvery = 30 * time.Second

// openTerminal records that a terminal opened and watches its login until
// ctx ends, calling hangUp if the login goes first. The function it returns
// waits for the watch to stop and records the close.
//
// The audit skips reads and this is a GET, but a shell is not a read. Only
// who, from where and when are recorded, never what is typed.
func (s *Server) openTerminal(ctx context.Context, r *http.Request, hangUp func()) func() {
	subject := tokenSubject(r)
	if subject == "" {
		subject = "owner"
	}
	s.terminals.Add(1)
	s.auditTerminal(r, subject, "OPEN", http.StatusSwitchingProtocols)
	ended := make(chan int, 1)
	go func() {
		tick := time.NewTicker(s.terminalRecheck)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				ended <- http.StatusOK
				return
			case <-s.terminalsClosing:
				hangUp()
				ended <- http.StatusOK
				return
			case <-tick.C:
				if !s.terminalLoginHolds(r, subject) {
					hangUp()
					ended <- http.StatusUnauthorized
					return
				}
			}
		}
	}()
	return func() {
		hangUp()
		s.auditTerminal(r, subject, "CLOSE", <-ended)
		s.terminals.Add(-1)
	}
}

// terminalLoginHolds checks the login the request came with, from scratch:
// the session or the token may have ended anywhere, the CLI included. It has
// to be the same one, in case the request carried two.
func (s *Server) terminalLoginHolds(r *http.Request, subject string) bool {
	role, now, _, ok := s.authenticate(r)
	return ok && role == auth.RoleOwner && now == subject
}

func (s *Server) auditTerminal(r *http.Request, subject, event string, status int) {
	modules.RecordAudit(modules.AuditEntry{
		Time:    time.Now().Unix(),
		Subject: subject,
		Method:  event,
		Path:    r.URL.Path,
		Status:  status,
		IP:      clientAddr(r),
	})
}

// CloseTerminals ends the web terminal for good when the panel stops: ttyd
// is a child process and nothing else would end it. It waits a moment for
// the last audit rows, because the process exits next.
func (s *Server) CloseTerminals() {
	s.closeTerminals.Do(func() { close(s.terminalsClosing) })
	modules.StopTerminalOnExit()
	for end := time.Now().Add(time.Second); s.terminals.Load() > 0 && time.Now().Before(end); {
		time.Sleep(10 * time.Millisecond)
	}
}
