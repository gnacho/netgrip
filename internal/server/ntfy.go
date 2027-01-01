package server

import (
	"encoding/json"
	"net/http"

	"github.com/gnacho/netgrip/internal/modules"
)

func (s *Server) handleNtfyGet(w http.ResponseWriter, r *http.Request) {
	cfg := modules.LoadNtfyConfig()
	writeJSON(w, map[string]any{
		"server":   cfg.Server,
		"topic":    cfg.Topic,
		"tokenSet": cfg.Token != "",
		"enabled":  cfg.Enabled,
	})
}

func (s *Server) handleNtfySet(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Server  string `json:"server"`
		Topic   string `json:"topic"`
		Token   string `json:"token"`
		Enabled bool   `json:"enabled"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body")
		return
	}

	cfg := modules.LoadNtfyConfig()
	if body.Server != "" {
		// The stored token belongs to the server it was entered for.
		if !modules.SameNtfyServer(body.Server, cfg.Server) {
			cfg.Token = ""
		}
		cfg.Server = body.Server
	}
	if body.Topic != "" {
		cfg.Topic = body.Topic
	}
	if body.Token != "" {
		cfg.Token = body.Token
	}
	cfg.Enabled = body.Enabled

	if err := modules.SaveNtfyConfig(cfg); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	writeJSON(w, map[string]any{"ok": true})
}

func (s *Server) handleNtfyTest(w http.ResponseWriter, r *http.Request) {
	cfg := modules.LoadNtfyConfig()
	if !cfg.Enabled || cfg.Topic == "" {
		writeError(w, http.StatusBadRequest, "ntfy not configured or disabled")
		return
	}
	if err := modules.SendNtfyTest(cfg); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
}
