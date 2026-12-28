package server

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"

	"github.com/gnacho/netgrip/internal/auth"
	"github.com/gnacho/netgrip/internal/modules"
)

// Per-device tokens (#947). The panel's session cookie is tied to the router
// password; these are independent, named, hashed at rest and revocable one at
// a time. A viewer token can only read.

func (s *Server) handleWhoami(w http.ResponseWriter, r *http.Request) {
	role, subject, _, ok := s.authenticate(r)
	if !ok {
		writeError(w, http.StatusUnauthorized, "login required")
		return
	}
	writeJSON(w, map[string]any{"role": role, "name": subject})
}

// tokenListEntry is one token as GET /api/tokens lists it. Fleet marks the
// tokens a fleet manager created here, apart from personal ones (#1723).
type tokenListEntry struct {
	Name    string    `json:"name"`
	Role    auth.Role `json:"role"`
	Hash    string    `json:"hash"`
	Created int64     `json:"created"`
	Fleet   bool      `json:"fleet,omitempty"`
}

func (s *Server) handleTokensList(w http.ResponseWriter, _ *http.Request) {
	list, err := auth.ListTokens()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	out := make([]tokenListEntry, 0, len(list))
	for _, t := range list {
		out = append(out, tokenListEntry{
			Name: t.Name, Role: t.Role, Hash: t.Hash, Created: t.Created,
			Fleet: modules.IsFleetManagerTokenName(t.Name),
		})
	}
	writeJSON(w, map[string]any{"tokens": out})
}

type tokenRequest struct {
	Name string    `json:"name"`
	Role auth.Role `json:"role"`
}

func (s *Server) handleTokenAdd(w http.ResponseWriter, r *http.Request) {
	var req tokenRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if req.Role == "" {
		req.Role = auth.RoleViewer
	}
	plain, err := auth.AddToken(req.Name, req.Role)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	// The plaintext is in this response and nowhere else: it is never
	// written to disk, so the caller has to keep it now.
	writeJSON(w, map[string]any{"name": req.Name, "role": req.Role, "token": plain})
}

func (s *Server) handleTokenDelete(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if name == "" {
		writeError(w, http.StatusBadRequest, "missing name")
		return
	}
	if err := auth.DeleteToken(name); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handlePair mints a token and returns the link the phone scans or pastes.
// The link carries the token, so it is a secret: it is returned once and
// never logged.
func (s *Server) handlePair(w http.ResponseWriter, r *http.Request) {
	var req tokenRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if req.Role == "" {
		req.Role = auth.RoleViewer
	}
	plain, err := auth.AddToken(req.Name, req.Role)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	scheme := "http"
	if s.secure {
		scheme = "https"
	}
	host := r.Host
	if host == "" {
		host = "192.168.1.1"
	}
	base := scheme + "://" + host
	external := modules.ProbeExternalAccess(s.listenPort, s.secure)
	fingerprint := ""
	if s.secure {
		fingerprint = modules.CertFingerprint(s.servingCert)
	} else if external.Source == "tunnel" {
		// The tunnel has TLS even when the panel at home has not.
		cert, _ := ResolveCertPaths("", "")
		fingerprint = modules.CertFingerprint(cert)
	}
	writeJSON(w, map[string]any{
		"name":         req.Name,
		"role":         req.Role,
		"url":          base,
		"external_url": external.URL,
		"link":         auth.PairLinkWith(base, external.URL, plain, s.routerName(), fingerprint),
	})
}

// handleExternalAccess reports how a phone should reach the panel from
// outside: the WireGuard endpoint first, then the configured DDNS domains.
func (s *Server) handleExternalAccess(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, modules.ProbeExternalAccess(s.listenPort, s.secure))
}

// routerName is what the phone shows for this router: the same hostname the
// panel uses, falling back to the model when a router was never renamed.
func (s *Server) routerName() string {
	if data, err := os.ReadFile("/proc/sys/kernel/hostname"); err == nil {
		if name := strings.TrimSpace(string(data)); name != "" {
			return name
		}
	}
	return "NetGrip"
}
