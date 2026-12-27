package modules

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// seenDevicesPath remembers, across restarts, the devices the "New client"
// alert already knows: a JSON array of MACs, the longest unseen first.
var seenDevicesPath = "/etc/netgrip/seen-devices.json"

// seenDevicesMax bounds the file to about 20 KB. Phones with a random MAC add
// an entry per network, and guests add up too.
const seenDevicesMax = 1024

// loadSeenDevices reads the list. A missing or damaged file is an empty list,
// which the monitor treats as a first run.
func loadSeenDevices() []string {
	data, err := os.ReadFile(seenDevicesPath)
	if err != nil {
		return nil
	}
	var saved []string
	if json.Unmarshal(data, &saved) != nil {
		return nil
	}
	var seen []string
	for _, mac := range saved {
		if mac = normalizeMac(mac); mac != "" {
			seen = append(seen, mac)
		}
	}
	return seen
}

// saveSeenDevices writes the most recent seenDevicesMax entries.
func saveSeenDevices(seen []string) error {
	if len(seen) > seenDevicesMax {
		seen = seen[len(seen)-seenDevicesMax:]
	}
	data, err := json.Marshal(seen)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(seenDevicesPath), 0o755); err != nil {
		return err
	}
	return writeFileAtomic(seenDevicesPath, append(data, '\n'))
}

// markSeen moves the connected devices to the recent end of seen and returns
// the new list with the clients that were not on it. Over the limit the
// longest unseen go first, but never one that is connected now: it would be
// announced again on the next reading.
func markSeen(seen []string, clients []Client) ([]string, []Client) {
	known := make(map[string]bool, len(seen))
	for _, mac := range seen {
		known[mac] = true
	}
	connected := make(map[string]bool, len(clients))
	var current []string
	var newOnes []Client
	for _, c := range clients {
		if c.MAC == "" || connected[c.MAC] {
			continue
		}
		connected[c.MAC] = true
		current = append(current, c.MAC)
		if !known[c.MAC] {
			newOnes = append(newOnes, c)
		}
	}
	var away []string
	for _, mac := range seen {
		if !connected[mac] {
			away = append(away, mac)
		}
	}
	if extra := len(away) + len(current) - seenDevicesMax; extra > 0 {
		away = away[min(extra, len(away)):]
	}
	return append(away, current...), newOnes
}
