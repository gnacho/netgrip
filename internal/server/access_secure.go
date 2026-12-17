package server

import (
	"fmt"
	"log"
	"net"
	"net/http"
	"time"

	"github.com/gnacho/netgrip/internal/auth"
	"github.com/gnacho/netgrip/internal/executor"
	"github.com/gnacho/netgrip/internal/modules"
)

// The secure switch moves both admin web doors in one save: NetGrip to
// HTTPS on 443 and LuCI to HTTPS on 4443. The panel side goes through the same
// pending window as any other door-moving change; the LuCI side is carried in
// the same record so a revert puts both back.
func (s *Server) handleSecureAccess(w http.ResponseWriter, enable *bool) {
	if enable == nil {
		writeError(w, http.StatusBadRequest, "secure is required")
		return
	}
	if *enable {
		s.enableSecureAccess(w)
		return
	}
	s.disableSecureAccess(w)
}

func (s *Server) enableSecureAccess(w http.ResponseWriter) {
	prevPanel := modules.CurrentPanelState()
	prevWeb := modules.CurrentWebState()
	webActive := modules.WebActive()

	nextPanel := prevPanel
	nextPanel.Port = 443
	nextPanel.HTTPS = true
	cert, key, err := modules.ResolvePanelCert()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	nextPanel.Cert, nextPanel.Key = cert, key
	movePanel := nextPanel != prevPanel

	var nextWeb modules.WebState
	moveWeb := false
	if webActive {
		nextWeb = modules.HardenedWebState(prevWeb)
		wcert, wkey, err := modules.ResolveWebCert()
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		nextWeb.Cert, nextWeb.Key = wcert, wkey
		moveWeb = nextWeb != prevWeb
	}

	if !movePanel && !moveWeb {
		writeJSON(w, map[string]any{"status": "unchanged", "secure": true, "restarting": false})
		return
	}

	// A port that is busy is refused before anything is written, and named,
	// instead of leaving the panel down. 443 may be held by uhttpd right now:
	// moving it is the first step, so the check waits until it has moved.
	if moveWeb && nextWeb.HTTPSPort != prevWeb.HTTPSPort {
		if err := portFreeWithin(nextWeb.HTTPSPort, 500*time.Millisecond); err != nil {
			writeError(w, http.StatusBadRequest,
				fmt.Sprintf("port %d is already in use by another service", nextWeb.HTTPSPort))
			return
		}
	}
	if moveWeb && nextWeb.HTTPPort > 0 && nextWeb.HTTPPort != prevWeb.HTTPPort {
		if err := portFreeWithin(nextWeb.HTTPPort, 500*time.Millisecond); err != nil {
			writeError(w, http.StatusBadRequest,
				fmt.Sprintf("port %d is already in use by another service", nextWeb.HTTPPort))
			return
		}
	}
	if movePanel && nextPanel.Port != prevPanel.Port && !(moveWeb && prevWeb.HTTPSPort == nextPanel.Port) {
		if err := portFreeWithin(nextPanel.Port, 500*time.Millisecond); err != nil {
			writeError(w, http.StatusBadRequest,
				fmt.Sprintf("port %d is already in use by another service", nextPanel.Port))
			return
		}
	}

	// Keep the way back before changing anything. A failure after this point
	// clears it again, so the card never offers a restore that would not work.
	if err := modules.SaveSecurePrevious(prevPanel, prevWeb, webActive); err != nil {
		writeError(w, http.StatusInternalServerError, "could not save the previous access state: "+err.Error())
		return
	}
	fail := func(status int, msg string) {
		_ = modules.ClearSecurePrevious()
		writeError(w, status, msg)
	}

	if moveWeb {
		if err := modules.ApplyWebState(nextWeb); err != nil {
			fail(http.StatusInternalServerError, err.Error())
			return
		}
	}

	if movePanel {
		// uhttpd has moved already, so 443 is expected to be free now. The
		// check is repeated here because the old listener may need a moment
		// to let go of it.
		if nextPanel.Port != prevPanel.Port {
			if err := portFreeWithin(nextPanel.Port, 3*time.Second); err != nil {
				if moveWeb {
					_ = modules.ApplyWebState(prevWeb)
				}
				fail(http.StatusBadRequest,
					fmt.Sprintf("port %d did not become free, nothing was changed", nextPanel.Port))
				return
			}
		}
		if err := modules.RestorePanelState(nextPanel); err != nil {
			if moveWeb {
				_ = modules.ApplyWebState(prevWeb)
			}
			fail(http.StatusInternalServerError, err.Error())
			return
		}
		var fromWeb, toWeb *modules.WebState
		if moveWeb {
			fromWeb, toWeb = &prevWeb, &nextWeb
		}
		if _, err := modules.ArmPanelPendingWithWeb(prevPanel, nextPanel, fromWeb, toWeb, false); err != nil {
			_ = modules.RestorePanelState(prevPanel)
			if moveWeb {
				_ = modules.ApplyWebState(prevWeb)
			}
			fail(http.StatusInternalServerError, "could not arm the confirmation window: "+err.Error())
			return
		}
		s.respondSecure(w, true, nextPanel)
		return
	}

	// LuCI just freed port 80. The panel is already serving HTTPS on 443,
	// but its :80 redirect could not bind while uhttpd held it: restart the
	// panel so the redirect binds now. No window is needed: its own config
	// did not change, so there is nothing to revert.
	if moveWeb && prevWeb.HTTPPort == 80 {
		s.respondSecure(w, true, prevPanel)
		return
	}
	// The panel did not move, so its door is still the one the request came
	// in through: no window is needed for a change that only moved LuCI.
	writeJSON(w, map[string]any{"status": "applied", "secure": true, "restarting": false})
}

func (s *Server) disableSecureAccess(w http.ResponseWriter) {
	prev, err := modules.LoadSecurePrevious()
	if err != nil {
		writeError(w, http.StatusBadRequest,
			"no saved access state to go back to; use the manual controls")
		return
	}
	curPanel := modules.CurrentPanelState()
	curWeb := modules.CurrentWebState()
	// Plaintext on the TLS port is the field incident, not a state worth
	// restoring. A saved record from before the guard existed keeps HTTPS
	// rather than bringing that configuration back.
	if prev.Panel.Port == 443 && !prev.Panel.HTTPS {
		log.Printf("secure access: saved state had plaintext on 443; keeping HTTPS on that port")
		prev.Panel.HTTPS = true
	}

	// Put the panel configuration back first, then LuCI: LuCI may be going
	// back to 443, and the panel has to leave it first. Nothing is restarted
	// until the window is armed, so a failure here leaves the running panel
	// exactly where it is.
	if err := modules.RestorePanelState(prev.Panel); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	rollbackPanel := func() {
		if err := modules.RestorePanelState(curPanel); err != nil {
			log.Printf("secure access: restoring the panel configuration failed: %v", err)
		}
	}
	// If the panel is already where the saved state wants it, only LuCI
	// moves. There is no door to confirm and no reason to restart the panel:
	// applying uhttpd is enough, and its own healthcheck rolls it back.
	if prev.WebActive && prev.Panel == curPanel {
		if err := modules.ApplyWebState(prev.Web); err != nil {
			rollbackPanel()
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if err := modules.ClearSecurePrevious(); err != nil {
			log.Printf("secure access: could not drop the saved previous state: %v", err)
		}
		writeJSON(w, map[string]any{"status": "applied", "secure": false, "restarting": false})
		return
	}

	var fromWeb, toWeb *modules.WebState
	if prev.WebActive {
		fromWeb, toWeb = &curWeb, &prev.Web
	}
	if _, err := modules.ArmPanelPendingWithWeb(curPanel, prev.Panel, fromWeb, toWeb, true); err != nil {
		rollbackPanel()
		writeError(w, http.StatusInternalServerError, "could not arm the confirmation window: "+err.Error())
		return
	}
	if prev.WebActive {
		// LuCI may be going back to a port the running panel still holds.
		// Answer now and let a detached script stop the panel, restore
		// uhttpd and start the panel on its previous address.
		s.respondSecureWithWeb(w, prev.Panel, prev.Web)
		return
	}
	s.respondSecure(w, false, prev.Panel)
}

// respondSecureWithWeb answers before the detached restore touches uhttpd and
// the panel process. The pending window is already armed, so a restore that
// leaves nobody able to confirm reverts on its own.
func (s *Server) respondSecureWithWeb(w http.ResponseWriter, next modules.PanelState, web modules.WebState) {
	if next.HTTPS != s.secure {
		auth.BumpEpoch()
	}
	writeJSON(w, map[string]any{
		"status":     "applied",
		"secure":     false,
		"restarting": true,
		"port":       next.Port,
		"https":      next.HTTPS,
	})
	modules.RestoreWebAfterPanelStop(web)
}

// respondSecure answers before restarting the panel, then restarts it. The
// window is already armed: the watchdog reverts panel and LuCI together if
// nobody confirms from the new address.
func (s *Server) respondSecure(w http.ResponseWriter, secure bool, next modules.PanelState) {
	if secure != s.secure {
		// Tokens issued under the old transport crossed the LAN in the
		// clear when this is the plaintext-to-TLS direction. Same rule as
		// the HTTPS switch: everybody logs in again on the new address.
		auth.BumpEpoch()
	}
	writeJSON(w, map[string]any{
		"status":     "applied",
		"secure":     secure,
		"restarting": true,
		"port":       next.Port,
		"https":      next.HTTPS,
	})
	go func() {
		time.Sleep(700 * time.Millisecond)
		if err := executor.Run(executor.Op{Kind: "initd", Args: []string{"netgrip", "restart"}}); err != nil {
			log.Printf("secure access: restart failed, the panel is still on the old address: %v", err)
		}
	}()
}

// portFreeWithin waits up to the deadline for a port to be bindable. A
// listener that was just stopped can need a moment to release it, and failing
// on the first try would report a clash that is already going away.
func portFreeWithin(port int, wait time.Duration) error {
	deadline := time.Now().Add(wait)
	for {
		l, err := net.Listen("tcp", fmt.Sprintf(":%d", port))
		if err == nil {
			_ = l.Close()
			return nil
		}
		if time.Now().After(deadline) {
			return err
		}
		time.Sleep(200 * time.Millisecond)
	}
}
