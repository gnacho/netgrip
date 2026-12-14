package modules

import "strings"

// Which MACs are wireless clients of any node the network knows about, and on
// which band (#1243).
//
// The bridge FDB on the gateway learns a wireless client of another AP on the
// port towards that AP, so filtering the FDB by medium is impossible from the
// FDB alone: measured on the house gateway, all 32 associated stations also
// appear in its FDB on the uplink ports. usteer is the one place that knows
// every association in the network (it is what decides where clients should
// roam), so it is also the cheapest source: three ubus calls, no SSH to peers.

// usteerNetworkFn is the seam the tests swap.
var usteerNetworkFn = UsteerNetwork

// usteerWirelessByBand maps MAC -> "2g"/"5g"/"6g" for every wireless client
// usteer reports. An empty map means "usteer is not running here", which is a
// missing source, not a claim that nobody is wireless.
func usteerWirelessByBand() map[string]string {
	aps, err := usteerNetworkFn()
	if err != nil {
		return nil
	}
	out := make(map[string]string)
	for _, ap := range aps {
		band := bandFromFreq(ap.Freq)
		if band == "" {
			continue
		}
		for _, c := range ap.Clients {
			// A client can be reported by more than one AP while roaming;
			// the last one wins, which is fine for the band (a station does
			// not roam across bands in the same instant).
			out[strings.ToLower(c.MAC)] = band
		}
	}
	return out
}

// bandFromFreq names the band the UI and the client type already use.
func bandFromFreq(freq int) string {
	switch {
	case freq >= 2400 && freq < 2500:
		return "2g"
	case freq >= 4900 && freq < 5925:
		return "5g"
	case freq >= 5925 && freq <= 7125:
		return "6g"
	}
	return ""
}
