package modules

import (
	"encoding/json"
	"log"
	"os"
	"sync"
)

// Audit of mutating requests (#964). Per-device tokens identify who is
// calling (ADR-007); this records what that caller did, so a viewer token that
// tried a write, or an owner token used from the wrong place, leaves a trace.
//
// Reads are not recorded: they would bury the writes in noise, and the
// question this answers is "who changed what".

const auditMaxEntries = 200

var (
	auditPath = "/etc/netgrip/audit.json"

	auditMu      sync.Mutex
	auditLoaded  bool
	auditEntries []AuditEntry
)

type AuditEntry struct {
	Time    int64  `json:"time"`
	Subject string `json:"subject"`
	Method  string `json:"method"`
	Path    string `json:"path"`
	Status  int    `json:"status"`
	IP      string `json:"ip,omitempty"`
}

// SetAuditPathForTest points the audit file at path and clears the cache, so
// the suite never writes to /etc.
func SetAuditPathForTest(path string) func() {
	auditMu.Lock()
	old := auditPath
	auditPath = path
	auditLoaded = false
	auditEntries = nil
	auditMu.Unlock()
	return func() {
		auditMu.Lock()
		auditPath = old
		auditLoaded = false
		auditEntries = nil
		auditMu.Unlock()
	}
}

func loadAuditLocked() {
	if auditLoaded {
		return
	}
	auditLoaded = true
	data, err := os.ReadFile(auditPath)
	if err != nil {
		return
	}
	var entries []AuditEntry
	if json.Unmarshal(data, &entries) == nil {
		auditEntries = entries
	}
}

// RecordAudit appends one entry, keeping the newest auditMaxEntries. The file
// is written with auditMu held, so writes land in the order of the entries
// (#1598). auditMu is a leaf lock: nothing else is locked while it is held.
func RecordAudit(entry AuditEntry) {
	if entry.Subject == "" {
		entry.Subject = "owner"
	}
	auditMu.Lock()
	defer auditMu.Unlock()
	loadAuditLocked()
	auditEntries = append(auditEntries, entry)
	if len(auditEntries) > auditMaxEntries {
		auditEntries = append([]AuditEntry(nil), auditEntries[len(auditEntries)-auditMaxEntries:]...)
	}

	data, err := json.MarshalIndent(auditEntries, "", "  ")
	if err != nil {
		return
	}
	if err := writeFileAtomic(auditPath, append(data, '\n')); err != nil {
		log.Printf("[audit] save: %v", err)
	}
}

// ListAudit returns the newest entries first.
func ListAudit(limit int) []AuditEntry {
	auditMu.Lock()
	loadAuditLocked()
	defer auditMu.Unlock()
	if limit <= 0 || limit > len(auditEntries) {
		limit = len(auditEntries)
	}
	out := make([]AuditEntry, 0, limit)
	for i := len(auditEntries) - 1; i >= 0 && len(out) < limit; i-- {
		out = append(out, auditEntries[i])
	}
	return out
}
