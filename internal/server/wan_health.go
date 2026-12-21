package server

import (
	"log"
	"time"

	"github.com/gnacho/netgrip/internal/modules"
)

// wanConfirmTimeout is the floor for a WAN window: the proto decides the rest
// (modules.WANHealthWindow), and whatever it says, the operator still needs
// long enough to read the dialog and press Keep for a link that is expected
// to stay down. The 30 s of a normal confirm is the wrong number here for the
// opposite reason to #1328: not because the operator has to go anywhere, but
// because the router does.
const wanConfirmTimeout = 30 * time.Second

// wanHealthPoll is how often the watcher asks. netifd answers from its own
// state, so an ask is cheap, and a short step is what makes a fast DHCP lease
// release the window at once instead of sitting out the whole thing.
var wanHealthPoll = time.Second

// probeWANLink is the read, behind a var so the watcher's own behaviour can be
// tested without a router: the probe has its own tests next to the module.
var probeWANLink = modules.ProbeWANLink

// watchWANHealth keeps the pending confirm as soon as the uplink proves it
// carries traffic, and otherwise lets it expire.
//
// This deliberately has no revert path of its own. The window already has
// one - the timer armed by armConfirmSnapshots, watched on flash so it
// outlives the process (#1325) - and a second mechanism reverting the same
// network snapshot is how a config ends up half restored (#1326). So the only
// thing this adds is the keep: a healthy link cancels the timer, an unhealthy
// one simply does not, and the existing timer does what it always did.
//
// The operator keeps their own say: pressing Keep at any point during the
// window is the "keep anyway" the issue asks for, for the case where the
// uplink is expected to be down (a line that is not provisioned yet, a modem
// that is not plugged in).
func (s *Server) watchWANHealth(id string, iface string, deadline time.Time) {
	for {
		if _, _, ok := s.confirmStatus(); !ok {
			return // kept or reverted already; nothing to watch
		}
		if time.Now().After(deadline) {
			// Let the window's own timer revert it. Saying so in the log is
			// the difference between "the panel reverted my WAN" and "the
			// uplink never came up, so the panel put the old one back".
			log.Printf("netgrip: confirm %s: uplink %s never came up with an address, leaving the window to revert", id, iface)
			return
		}
		link := probeWANLink()
		if link.Healthy() {
			if s.keepConfirm(id) {
				log.Printf("netgrip: confirm %s kept: uplink %s is up with an address, via %s", id, iface, link.Gateway)
			}
			return
		}
		time.Sleep(wanHealthPoll)
	}
}

// wanHealthWatchable says whether an applied WAN change can be judged by the
// link coming up.
//
// It cannot when the uplink was already down before the change: then "still
// down" is not evidence about the change, and auto-reverting on it would undo
// the very change meant to fix a broken line - exactly the case where the
// operator is most likely to be configuring the WAN in the first place. In
// that situation the window stays the plain manual one it has always been.
func wanHealthWatchable(before modules.WANLink) bool { return before.Healthy() }
