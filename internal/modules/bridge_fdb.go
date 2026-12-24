package modules

import (
	"sync"
	"time"
)

// bridgeFdbTTL is how long one FDB read is reused. A netlink dump walks the
// whole table, chip entries included, and takes about 1.25 s on a 52-port
// RTL9311 switch; the ports view, loop detection and the management port
// guess can ask for it several times within one page load. Same TTL as the
// /api/l2clients cache.
const bridgeFdbTTL = 15 * time.Second

var (
	bridgeFdbMu  sync.Mutex
	bridgeFdbAt  time.Time
	bridgeFdbVal map[string][]string
	bridgeFdbNow = time.Now
	brctlFdbFn   = brctlFdb
)

// bridgeFdb returns the learned MACs grouped by port name.
//
// It comes from the same netlink dump as ProbeL2Clients, so a device that
// only the switch chip has learned (NTF_SELF on DSA, its frames never reach
// the CPU) is listed too; `brctl showmacs` reads the bridge's software table
// and missed it (#1492). When that probe does not apply (no configured LAN
// bridge, or Gluon's br0), it falls back to `brctl showmacs` on the
// conventional bridge names.
//
// A MAC learned on two ports stays on both, which is what loop detection
// looks for. Callers must not modify the returned map.
func bridgeFdb() map[string][]string {
	bridgeFdbMu.Lock()
	defer bridgeFdbMu.Unlock()
	now := bridgeFdbNow()
	if bridgeFdbVal != nil && now.Sub(bridgeFdbAt) < bridgeFdbTTL {
		return bridgeFdbVal
	}
	fdb := fdbFromL2Probe(probeL2ClientsFn())
	if fdb == nil {
		fdb = brctlFdbFn()
	}
	bridgeFdbVal, bridgeFdbAt = fdb, now
	return fdb
}

// resetBridgeFdbCache drops the cached read (tests and seam swaps).
func resetBridgeFdbCache() {
	bridgeFdbMu.Lock()
	bridgeFdbVal = nil
	bridgeFdbMu.Unlock()
}

// fdbFromL2Probe groups the L2 inventory by port, or nil when the probe does
// not apply. The inventory already folds one entry per (MAC, port) across
// VLANs and drops each port's own address and the driver's permanent filter
// entries, the netlink counterpart of brctl's "is local" column.
func fdbFromL2Probe(p *L2Probe) map[string][]string {
	if p == nil || !p.Applicable {
		return nil
	}
	fdb := map[string][]string{}
	for _, c := range p.Clients {
		fdb[c.Port] = append(fdb[c.Port], c.MAC)
	}
	return fdb
}

// brctlFdb is the previous read: `brctl showmacs` on the configured LAN
// bridge, then br-lan and br0.
func brctlFdb() map[string][]string {
	for _, bridge := range []string{LANBridge(), "br-lan", "br0"} {
		if bridge == "" {
			continue
		}
		if fdb := fdbFromBrctl(bridge); fdb != nil {
			return fdb
		}
	}
	return map[string][]string{}
}
