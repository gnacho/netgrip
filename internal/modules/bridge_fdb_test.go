package modules

import (
	"reflect"
	"testing"
	"time"
)

// withBridgeFdbSeams fakes the netlink probe, the brctl read and the clock,
// and counts the reads of each.
func withBridgeFdbSeams(t *testing.T, probe *L2Probe, brctl map[string][]string) (probes, brctls *int, now *time.Time) {
	t.Helper()
	probes, brctls = new(int), new(int)
	clock := time.Unix(1_800_000_000, 0)
	now = &clock
	SetL2ClientsSeamsForTest(t, func() *L2Probe { *probes++; return probe })
	oldBrctl, oldNow := brctlFdbFn, bridgeFdbNow
	brctlFdbFn = func() map[string][]string { *brctls++; return brctl }
	bridgeFdbNow = func() time.Time { return *now }
	t.Cleanup(func() { brctlFdbFn, bridgeFdbNow = oldBrctl, oldNow })
	return probes, brctls, now
}

func TestBridgeFdbListsChipLearnedDevicesByPort(t *testing.T) {
	// The probe already keeps chip-only entries; bridgeFdb must not lose them.
	probe := &L2Probe{Applicable: true, Clients: []L2Client{
		{MAC: "aa:00:00:00:00:01", Port: "lan1"},
		{MAC: "aa:00:00:00:00:02", Port: "lan1"},
		{MAC: "aa:00:00:00:00:03", Port: "lan9"},
		// Same MAC on two ports: loop detection needs both.
		{MAC: "aa:00:00:00:00:01", Port: "lan2"},
	}}
	probes, brctls, _ := withBridgeFdbSeams(t, probe, map[string][]string{"lan1": {"bb:00:00:00:00:01"}})
	want := map[string][]string{
		"lan1": {"aa:00:00:00:00:01", "aa:00:00:00:00:02"},
		"lan2": {"aa:00:00:00:00:01"},
		"lan9": {"aa:00:00:00:00:03"},
	}
	if got := bridgeFdb(); !reflect.DeepEqual(got, want) {
		t.Fatalf("bridgeFdb = %v, want %v", got, want)
	}
	if *probes != 1 || *brctls != 0 {
		t.Fatalf("reads: probe %d brctl %d, want 1 and 0", *probes, *brctls)
	}
	loops := 0
	for _, macs := range bridgeFdb() {
		for _, m := range macs {
			if m == "aa:00:00:00:00:01" {
				loops++
			}
		}
	}
	if loops != 2 {
		t.Fatalf("MAC on two ports seen %d times, want 2", loops)
	}
}

func TestBridgeFdbFallsBackToBrctlWhenProbeDoesNotApply(t *testing.T) {
	brctl := map[string][]string{"bat0": {"bb:00:00:00:00:01"}}
	_, brctls, _ := withBridgeFdbSeams(t, &L2Probe{Applicable: false}, brctl)
	if got := bridgeFdb(); !reflect.DeepEqual(got, brctl) {
		t.Fatalf("bridgeFdb = %v, want the brctl read %v", got, brctl)
	}
	if *brctls != 1 {
		t.Fatalf("brctl reads %d, want 1", *brctls)
	}
}

func TestBridgeFdbApplicableButEmptyDoesNotFallBack(t *testing.T) {
	// An empty table on a real bridge is an answer, not a reason to ask brctl.
	_, brctls, _ := withBridgeFdbSeams(t, &L2Probe{Applicable: true}, map[string][]string{"lan1": {"x"}})
	if got := bridgeFdb(); len(got) != 0 {
		t.Fatalf("bridgeFdb = %v, want empty", got)
	}
	if *brctls != 0 {
		t.Fatalf("brctl reads %d, want 0", *brctls)
	}
}

func TestBridgeFdbIsCachedForTheTTL(t *testing.T) {
	probe := &L2Probe{Applicable: true, Clients: []L2Client{{MAC: "aa:00:00:00:00:01", Port: "lan1"}}}
	probes, _, now := withBridgeFdbSeams(t, probe, nil)
	bridgeFdb()
	*now = now.Add(bridgeFdbTTL - time.Second)
	bridgeFdb()
	if *probes != 1 {
		t.Fatalf("probe reads within the TTL = %d, want 1", *probes)
	}
	*now = now.Add(2 * time.Second)
	bridgeFdb()
	if *probes != 2 {
		t.Fatalf("probe reads after the TTL = %d, want 2", *probes)
	}
}
