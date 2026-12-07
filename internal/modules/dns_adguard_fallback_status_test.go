package modules

import (
	"os"
	"testing"
)

func TestAdGuardFallbackStatusFor(t *testing.T) {
	// dnsmasq forwarding to AdGuard, no fallback engaged yet.
	st := dnsmasqState{servers: []string{"127.0.0.1#5353"}}
	got := adGuardFallbackStatusFor(st, adGuardFallbackState{})
	if !got.Protected || got.Engaged {
		t.Fatalf("status = %+v, want protected and not engaged", got)
	}

	// Engaged: dnsmasq answers from the upstreams the guard added.
	fb := adGuardFallbackState{Engaged: true, Servers: []string{"9.9.9.9"}, LastProbe: 1700000000, LastProbeOK: false}
	got = adGuardFallbackStatusFor(st, fb)
	if !got.Protected || !got.Engaged || len(got.Servers) != 1 || got.LastProbe != 1700000000 || got.LastOK {
		t.Fatalf("status = %+v, want engaged with the upstream and the failed probe", got)
	}

	// No handoff: the guard is not involved at all.
	got = adGuardFallbackStatusFor(dnsmasqState{servers: []string{"9.9.9.9"}}, fb)
	if got.Protected {
		t.Fatalf("status = %+v, want not protected without the AdGuard forwarder", got)
	}
}

func TestAdGuardFallbackStateRoundTrip(t *testing.T) {
	dir := t.TempDir()
	old := adGuardFallbackPath
	adGuardFallbackPath = dir + "/fallback.json"
	t.Cleanup(func() { adGuardFallbackPath = old })

	want := adGuardFallbackState{Engaged: true, Servers: []string{"9.9.9.9"}, LastProbe: 42, LastProbeOK: true}
	if err := saveAdGuardFallbackState(want); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(adGuardFallbackPath); err != nil {
		t.Fatalf("state file not written: %v", err)
	}
	got := loadAdGuardFallbackState()
	if !got.Engaged || len(got.Servers) != 1 || got.Servers[0] != "9.9.9.9" || got.LastProbe != 42 || !got.LastProbeOK {
		t.Fatalf("round trip = %+v, want %+v", got, want)
	}
}
