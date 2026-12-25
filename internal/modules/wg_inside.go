package modules

import (
	"bytes"
	"fmt"
	"log"
	"os"
	"strconv"
	"strings"
	"sync"

	"github.com/gnacho/netgrip/internal/executor"
)

// wgInsideFile is read by fw4 every time it builds the firewall, so the rule
// holds without the panel.
var wgInsideFile = "/etc/nftables.d/90-netgrip-wireguard-inside.nft"

var wgInsideMu sync.Mutex

// wgInsideRules lets a client at home use the same profile as outside, whose
// endpoint is the public address of the router (#1514).
//
// On an interface with a peer address, which is what PPPoE sets up, the kernel
// does not accept the public address as the source of the answer and WireGuard
// falls back to the LAN one. The client drops an answer from an address it did
// not write to. Behind a redirect, conntrack puts the public address back.
//
// "fib daddr . iif type != local" is an address of the router that is not on
// the interface the packet came through: traffic from the Internet to the
// public address, and from the LAN to the LAN address, stay as they were.
func wgInsideRules(port int) string {
	return fmt.Sprintf(`# Written by NetGrip: WireGuard from inside the home network.
chain netgrip_wg_inside {
	type nat hook prerouting priority dstnat - 5; policy accept;
	meta nfproto ipv4 udp dport %d fib daddr type local fib daddr . iif type != local redirect
}
`, port)
}

// wgInsideWanted is the content the file should have now, empty for no file.
func wgInsideWanted() string {
	base := "network." + wgIface
	if uciGet(base+".proto") != "wireguard" || uciGet(base+".disabled") == "1" {
		return ""
	}
	port, err := strconv.Atoi(uciGet(base + ".listen_port"))
	if err != nil || port < 1 || port > 65535 {
		return ""
	}
	return wgInsideRules(port)
}

// SyncWGInside writes or removes the rule to match the WireGuard server, and
// reloads the firewall only when something changed.
func SyncWGInside() {
	wgInsideMu.Lock()
	defer wgInsideMu.Unlock()
	if !executor.ServiceEnabled("firewall") {
		return
	}
	if err := syncNftFile(wgInsideFile, wgInsideWanted(), nftFileCheck, nftFileReload); err != nil {
		log.Printf("wireguard: access from inside: %v", err)
	}
}

// syncNftFile leaves the file with the content want, or without the file when
// it is empty, and calls reload only if something changed.
func syncNftFile(path, want string, check, reload func() error) error {
	have, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if bytes.Equal(have, []byte(want)) {
		return nil
	}
	if want == "" {
		if err := os.Remove(path); err != nil {
			return err
		}
		return reload()
	}
	if err := writeFileAtomic(path, []byte(want)); err != nil {
		return err
	}
	// A file fw4 cannot load would leave the router without a firewall on the
	// next reload.
	if err := check(); err != nil {
		if rerr := os.Remove(path); rerr != nil {
			return fmt.Errorf("%w (and the file could not be removed: %v)", err, rerr)
		}
		return err
	}
	return reload()
}

func nftFileCheck() error {
	if out, err := deadlineCombined(deadlineAction, "fw4", "check"); err != nil {
		return fmt.Errorf("fw4 check: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func nftFileReload() error {
	return executor.Run(executor.Op{Kind: "initd", Args: []string{"firewall", "reload"}})
}
