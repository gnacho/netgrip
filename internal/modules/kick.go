package modules

import (
	"fmt"
	"strings"
)

// KickClient disconnects a Wi-Fi station by sending it a deauth through the
// hostapd that it is associated with. It is the "expulsar" action for a device
// that is connected but should drop off now: unlike blocking, it does not add
// a rule, so the device can reconnect at once. To make it stay off, block it.
//
// Why hostapd del_client: it is the method every OpenWrt hostapd exposes over
// ubus and the one usteer itself uses to steer stations. deauth=true makes it a
// real deauth frame rather than a silent removal, so the station notices at
// once; reason 1 (unspecified) is what hostapd_cli sends for a manual kick.
//
// iface is the hostapd instance the client was seen on, as the client probe
// reports it. When it is empty or does not answer, every hostapd object is
// tried, which covers a station that roamed between radios since the probe.
func KickClient(mac, iface string) error {
	mac = strings.ToLower(strings.TrimSpace(mac))
	if !isMACAddress(mac) {
		return fmt.Errorf("invalid MAC: %q", mac)
	}

	ifaces := kickInterfaces()
	if len(ifaces) == 0 {
		return fmt.Errorf("hostapd is not answering on ubus: is the Wi-Fi up")
	}

	tryOrder := make([]string, 0, len(ifaces))
	if iface != "" {
		tryOrder = append(tryOrder, iface)
	}
	for _, name := range ifaces {
		if name != iface {
			tryOrder = append(tryOrder, name)
		}
	}

	var lastErr error
	for _, name := range tryOrder {
		// hostapd answers 0 even for an unknown address, so the deauth being
		// accepted is what matters; a non-hostapd name fails here.
		out, err := deadlineCombined(deadlineAction, "ubus", "call",
			"hostapd."+name, "del_client",
			fmt.Sprintf(`{"addr":"%s","deauth":true,"reason":1}`, mac))
		if err != nil {
			lastErr = fmt.Errorf("hostapd.%s: %w (%s)", name, err, strings.TrimSpace(string(out)))
			continue
		}
		return nil
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("no hostapd interface answered")
	}
	return lastErr
}

// kickInterfaces lists the hostapd ubus objects, one per serving BSS, named
// "hostapd.<ifname>". The bare "hostapd" object and the control sockets are
// not per-BSS and take no del_client, so they are filtered out.
func kickInterfaces() []string {
	out, err := deadlineOutput("ubus", "list")
	if err != nil {
		return nil
	}
	var names []string
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "hostapd.") {
			continue
		}
		// Skip the auth/control objects: hostapd.phy2-ap0 is a BSS, but
		// hostapd-auth and hostapd.<something> that is not an interface is not.
		name := strings.TrimPrefix(line, "hostapd.")
		if name == "" || strings.HasPrefix(name, "auth") {
			continue
		}
		names = append(names, name)
	}
	return names
}

// isMACAddress reports whether s is a colon-separated MAC, the form the panel
// shows and the one hostapd's del_client expects.
func isMACAddress(s string) bool {
	parts := strings.Split(s, ":")
	if len(parts) != 6 {
		return false
	}
	for _, p := range parts {
		if len(p) != 2 {
			return false
		}
		for _, r := range p {
			if !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'f')) {
				return false
			}
		}
	}
	return true
}
