package modules

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"
)

// seenClientsPath is a var so tests can point it at a temp dir. The file
// holds every device MAC the monitor has already announced (or learned on
// its first run), so a device that leaves and comes back is not announced
// as new again.
var seenClientsPath = "/etc/netgrip/seen-clients.json"

// seenClientsCap bounds the number of remembered devices. When the list is
// full the oldest entry is dropped first.
const seenClientsCap = 512

type seenClientsFile struct {
	MACs []string `json:"macs"`
}

// loadSeenClients returns the persisted MAC list, oldest first. found is false
// when there is no usable file, which is the first run after the update.
func loadSeenClients() (macs []string, found bool) {
	data, err := os.ReadFile(seenClientsPath)
	if err != nil {
		return nil, false
	}
	var f seenClientsFile
	if err := json.Unmarshal(data, &f); err != nil {
		log.Printf("netgrip: seen clients %s unreadable, relearning: %v", seenClientsPath, err)
		return nil, false
	}
	return f.MACs, true
}

// saveSeenClients writes the MAC list atomically. Callers pass the list
// already capped to seenClientsCap.
func saveSeenClients(macs []string) error {
	if err := os.MkdirAll(filepath.Dir(seenClientsPath), 0o750); err != nil {
		return err
	}
	buf, err := json.Marshal(seenClientsFile{MACs: macs})
	if err != nil {
		return err
	}
	return writeFileAtomic(seenClientsPath, buf)
}

// rememberLocked adds MACs not yet in the seen set, oldest-first, and drops
// the oldest entries beyond seenClientsCap. Caller MUST hold m.mu.
func (m *Monitor) rememberLocked(macs ...string) {
	if m.seenSet == nil {
		m.seenSet = make(map[string]bool)
	}
	for _, mac := range macs {
		if mac == "" || m.seenSet[mac] {
			continue
		}
		m.seenSet[mac] = true
		m.seen = append(m.seen, mac)
	}
	for len(m.seen) > seenClientsCap {
		delete(m.seenSet, m.seen[0])
		m.seen = m.seen[1:]
	}
}
