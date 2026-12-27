package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"

	"github.com/gnacho/netgrip/internal/auth"
	"github.com/gnacho/netgrip/internal/modules"
)

// Fleet manager claim and handover (#1494). See modules/fleet_manager.go for
// the protocol. Codes and credentials are never logged or audited: the audit
// keeps the path, the subject and the status.

// fleetClaimThrottled answers 429 when addr guessed too many codes.
func (s *Server) fleetClaimThrottled(w http.ResponseWriter, addr string) bool {
	wait := s.fleetClaims.retryAfter(addr)
	if wait <= 0 {
		return false
	}
	seconds := int(wait.Seconds()) + 1
	w.Header().Set("Retry-After", strconv.Itoa(seconds))
	writeProblem(w, http.StatusTooManyRequests,
		fmt.Sprintf("too many attempts, try again in %d seconds", seconds), modules.FleetHandoverThrottled)
	return true
}

// fleetClaimProblems gives each refusal its status and its stable code, so a
// client never has to match on the text (#1498). The first match wins:
// ErrFleetSuperseded is also an ErrFleetAlreadyManager.
var fleetClaimProblems = []struct {
	err     error
	status  int
	problem string
}{
	{modules.ErrFleetClaimInvalid, http.StatusForbidden, modules.FleetHandoverCodeRejected},
	{modules.ErrFleetSuperseded, http.StatusConflict, "superseded"},
	{modules.ErrFleetAlreadyManager, http.StatusConflict, "already_manager"},
	{modules.ErrFleetClaimNeedsHandover, http.StatusConflict, "needs_handover"},
	{modules.ErrFleetHandoverBusy, http.StatusConflict, "handover_busy"},
	{modules.ErrFleetManagerReachable, http.StatusConflict, "manager_reachable"},
	{modules.ErrFleetNoManager, http.StatusConflict, "no_manager"},
	{modules.ErrFleetIsManager, http.StatusConflict, "active_manager"},
	{modules.ErrFleetTakeoverConfirm, http.StatusBadRequest, "confirm_mismatch"},
}

func writeFleetClaimError(w http.ResponseWriter, err error) {
	for _, p := range fleetClaimProblems {
		if errors.Is(err, p.err) {
			writeProblem(w, p.status, err.Error(), p.problem)
			return
		}
	}
	writeError(w, http.StatusInternalServerError, err.Error())
}

func writeProblem(w http.ResponseWriter, status int, msg, problem string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg, "problem": problem})
}

// handleFleetClaim starts a claim on the node that wants to manage the fleet.
func (s *Server) handleFleetClaim(w http.ResponseWriter, r *http.Request) {
	var req struct {
		FromAddress string `json:"from_address"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	claim, err := modules.CreateFleetClaim(req.FromAddress)
	if err != nil {
		writeFleetClaimError(w, err)
		return
	}
	log.Printf("fleet: manager claim created (current manager %q)", claim.FromAddress)
	writeJSON(w, claim)
}

// handleFleetClaimConfirm is the second owner action that makes a node with
// no manager the manager of a fresh fleet.
func (s *Server) handleFleetClaimConfirm(w http.ResponseWriter, r *http.Request) {
	addr := clientAddr(r)
	if s.fleetClaimThrottled(w, addr) {
		return
	}
	var req struct {
		Code string `json:"code"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if err := modules.ConfirmFleetClaim(req.Code); err != nil {
		if errors.Is(err, modules.ErrFleetClaimInvalid) {
			s.fleetClaims.failed(addr)
		}
		writeFleetClaimError(w, err)
		return
	}
	s.fleetClaims.succeeded(addr)
	log.Printf("fleet: this node is now the fleet manager (fresh fleet)")
	writeJSON(w, map[string]string{"status": "manager"})
}

// handleFleetClaimComplete receives a handover from the current manager. It
// has no session: the sealed body proves the claim code, so it is throttled
// like the login and refuses cross-site browser requests like every write.
func (s *Server) handleFleetClaimComplete(w http.ResponseWriter, r *http.Request) {
	rec := &statusRecorder{ResponseWriter: w}
	defer func() { s.auditWrite(r, "fleet-handover", rec.status) }()
	if crossSiteBrowserWrite(r) {
		writeError(rec, http.StatusForbidden, "cross-site request refused")
		return
	}
	addr := clientAddr(r)
	if s.fleetClaimThrottled(rec, addr) {
		return
	}
	var req modules.FleetSealed
	if err := json.NewDecoder(http.MaxBytesReader(rec, r.Body, 1<<20)).Decode(&req); err != nil {
		writeError(rec, http.StatusBadRequest, "invalid json")
		return
	}
	out, imported, err := modules.CompleteFleetHandover(req)
	if err != nil {
		if errors.Is(err, modules.ErrFleetClaimInvalid) {
			s.fleetClaims.failed(addr)
			log.Printf("fleet: handover from %s refused: %v", addr, err)
		}
		writeFleetClaimError(rec, err)
		return
	}
	s.fleetClaims.succeeded(addr)
	if imported {
		log.Printf("fleet: handover from %s accepted, this node is now the fleet manager", addr)
		syncFleetRosterAsync()
	}
	writeJSON(rec, out)
}

// handleFleetHandover hands this node's fleet to the node whose owner made a
// claim. Owner only: it sends every stored credential to the new manager.
func (s *Server) handleFleetHandover(w http.ResponseWriter, r *http.Request) {
	if requestRole(r) != auth.RoleOwner {
		writeError(w, http.StatusForbidden, "owner only")
		return
	}
	var req struct {
		ToAddress    string `json:"to_address"`
		ToID         string `json:"to_id"`
		Code         string `json:"code"`
		SelfPassword string `json:"self_password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if req.ToAddress == "" || req.Code == "" {
		writeError(w, http.StatusBadRequest, "to_address and code required")
		return
	}
	if req.SelfPassword != "" {
		// The same guard as the login, because it is the same password: the
		// wait, one at a time, and the attempt counted (#1754). It used to
		// count its failures without taking its turn, so requests sent
		// together were all checked before any of them was recorded.
		addr := clientAddr(r)
		check := s.logins.check(r.Context(), addr, func() (bool, error) {
			return s.rpcd.ValidatePassword("root", req.SelfPassword)
		})
		if !check.Ran {
			writeLoginThrottled(w, check.Wait)
			return
		}
		if check.Err != nil {
			writeError(w, http.StatusBadGateway, "rpcd unreachable")
			return
		}
		if !check.OK {
			writeError(w, http.StatusBadRequest, "self_password is not this router's root password")
			return
		}
	}
	result, err := modules.HandoverFleet(req.ToAddress, req.ToID, req.Code, req.SelfPassword)
	if err != nil {
		var he *modules.FleetHandoverError
		if errors.As(err, &he) {
			status := http.StatusBadGateway
			if he.Problem == modules.FleetHandoverLocalSave {
				status = http.StatusInternalServerError
			}
			log.Printf("fleet: handover to %s failed (%s)", req.ToAddress, he.Problem)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"error": he.Msg, "problem": he.Problem, "peer_status": he.PeerStatus,
			})
			return
		}
		if errors.Is(err, modules.ErrFleetHandoverBusy) {
			writeFleetClaimError(w, err)
			return
		}
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	log.Printf("fleet: handed the fleet over to %s (%s)", result.Manager.Name, result.Manager.Address)
	writeJSON(w, map[string]any{
		"status":   "handed_over",
		"manager":  result.Manager,
		"imported": result.Imported,
	})
}

// handleFleetTakeover makes this node the manager while the current one does
// not answer (#1494). Owner only, after a claim, with the current manager's
// name typed as confirmation. Each member still has to be taken over with its
// own owner credentials (POST /api/fleet/address with password).
func (s *Server) handleFleetTakeover(w http.ResponseWriter, r *http.Request) {
	addr := clientAddr(r)
	if s.fleetClaimThrottled(w, addr) {
		return
	}
	var req struct {
		Code    string `json:"code"`
		Confirm string `json:"confirm"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if req.Code == "" || req.Confirm == "" {
		writeError(w, http.StatusBadRequest, "code and confirm required")
		return
	}
	result, err := modules.TakeoverFleet(req.Code, req.Confirm)
	if err != nil {
		if errors.Is(err, modules.ErrFleetClaimInvalid) {
			s.fleetClaims.failed(addr)
		}
		writeFleetClaimError(w, err)
		return
	}
	s.fleetClaims.succeeded(addr)
	s.auditWrite(r, "fleet-takeover from "+result.Previous.ID, http.StatusOK)
	log.Printf("fleet: took the fleet over from %s (it did not answer); %d members still to take over", result.Previous.ID, result.PendingMembers)
	writeJSON(w, result)
}

// handleFleetLeave is an owner action on any node: a superseded manager
// becomes a member of the manager its fleet follows now; a member detaches.
func (s *Server) handleFleetLeave(w http.ResponseWriter, r *http.Request) {
	result, err := modules.LeaveFleet()
	if err != nil {
		writeFleetClaimError(w, err)
		return
	}
	s.auditWrite(r, "fleet-leave "+result.Status, http.StatusOK)
	log.Printf("fleet: left the fleet (%s)", result.Status)
	writeJSON(w, result)
}

// handleFleetAuthorize stores a member's owner credentials on the manager and
// takes the member over: its consent is the owner authentication (#1494).
func (s *Server) handleFleetAuthorize(w http.ResponseWriter, r *http.Request, id, address, password string) {
	err := modules.AuthorizeFleetNode(id, address, password)
	if err == nil {
		s.auditWrite(r, "fleet-take-member "+id, http.StatusOK)
		syncFleetRosterAsync()
		writeJSON(w, map[string]string{"status": "taken_over"})
		return
	}
	status := http.StatusBadGateway
	problem := modules.FleetErrorProblem(err)
	switch {
	case errors.Is(err, modules.ErrFleetNodeNotFound):
		status = http.StatusNotFound
	case errors.Is(err, modules.ErrFleetHandoverBusy):
		status, problem = http.StatusConflict, "handover_busy"
	case problem == "wrong_password":
		status = http.StatusBadRequest
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": err.Error(), "problem": problem})
}
