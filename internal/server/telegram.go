package server

import (
	"encoding/json"
	"net/http"

	"github.com/gnacho/netgrip/internal/modules"
)

// Seams for the tests: a real Telegram call needs the Internet and the saved
// config lives on the router.
var (
	loadTelegramConfig = modules.LoadTelegramConfig
	validateTelegram   = modules.ValidateTelegram
	sendTelegram       = modules.SendTelegram
)

func (s *Server) handleTelegramGet(w http.ResponseWriter, r *http.Request) {
	cfg := loadTelegramConfig()
	resp := map[string]any{
		"chatId":  cfg.ChatID,
		"enabled": cfg.Enabled,
	}
	if cfg.BotToken != "" {
		if len(cfg.BotToken) > 10 {
			resp["botToken"] = cfg.BotToken[:6] + "..." + cfg.BotToken[len(cfg.BotToken)-4:]
		} else {
			resp["botToken"] = "***"
		}
	} else {
		resp["botToken"] = ""
	}
	writeJSON(w, resp)
}

func (s *Server) handleTelegramSet(w http.ResponseWriter, r *http.Request) {
	var body struct {
		BotToken string `json:"botToken"`
		ChatID   string `json:"chatId"`
		Enabled  bool   `json:"enabled"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_body")
		return
	}

	cfg := loadTelegramConfig()
	if body.BotToken != "" {
		cfg.BotToken = body.BotToken
	}
	cfg.ChatID = body.ChatID
	cfg.Enabled = body.Enabled

	if cfg.BotToken == "" || cfg.ChatID == "" {
		writeError(w, http.StatusBadRequest, "botToken and chatId are required")
		return
	}

	botName, chatName, err := validateTelegram(cfg.BotToken, cfg.ChatID)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	if err := modules.SaveTelegramConfig(cfg); err != nil {
		writeError(w, http.StatusInternalServerError, "save_failed")
		return
	}

	writeJSON(w, map[string]any{
		"ok":       true,
		"botName":  botName,
		"chatName": chatName,
	})
}

func (s *Server) handleTelegramTest(w http.ResponseWriter, r *http.Request) {
	cfg := loadTelegramConfig()
	if !cfg.Enabled || cfg.BotToken == "" || cfg.ChatID == "" {
		writeError(w, http.StatusBadRequest, "telegram not configured or disabled")
		return
	}
	text := "✅ <b>NetGrip</b> Telegram notifications configured successfully."
	if err := sendTelegram(cfg, text, true); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, map[string]bool{"ok": true})
}
