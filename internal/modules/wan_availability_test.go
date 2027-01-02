package modules

import (
	"reflect"
	"testing"
	"time"
)

const t0 = int64(1_800_000_000)

func up(name string) map[string]wanAvailVerdict {
	return map[string]wanAvailVerdict{name: {up: true, source: "link"}}
}

func down(name string) map[string]wanAvailVerdict {
	return map[string]wanAvailVerdict{name: {up: false, source: "link"}}
}

func segs(s *wanAvailStore, name string) []WanAvailSegment {
	return s.uplinks[name].Segments
}

func TestWanAvailSamplesWithTheSameVerdictExtendOneSegment(t *testing.T) {
	s := newWanAvailStore()
	for i := int64(0); i < 5; i++ {
		if s.observe(t0+i*30, up("wan")) {
			t.Fatalf("sample %d reported a change", i)
		}
	}
	want := []WanAvailSegment{{Start: t0, End: t0 + 120, Up: true}}
	if got := segs(s, "wan"); !reflect.DeepEqual(got, want) {
		t.Fatalf("segments = %+v, want %+v", got, want)
	}
}

func TestWanAvailADropStartsAtThePreviousSampleAndIsReported(t *testing.T) {
	s := newWanAvailStore()
	s.observe(t0, up("wan"))
	s.observe(t0+30, up("wan"))
	if !s.observe(t0+60, down("wan")) {
		t.Fatal("going down was not reported as a change")
	}
	s.observe(t0+90, down("wan"))
	if !s.observe(t0+120, up("wan")) {
		t.Fatal("coming back was not reported as a change")
	}
	// The drop owns the interval in which it happened (30 -> 60), so it
	// is never shorter than what was seen.
	want := []WanAvailSegment{
		{Start: t0, End: t0 + 30, Up: true},
		{Start: t0 + 30, End: t0 + 90, Up: false},
		{Start: t0 + 90, End: t0 + 120, Up: true},
	}
	if got := segs(s, "wan"); !reflect.DeepEqual(got, want) {
		t.Fatalf("segments = %+v, want %+v", got, want)
	}
}

func TestWanAvailAGapIsNoDataNotDown(t *testing.T) {
	s := newWanAvailStore()
	s.observe(t0, up("wan"))
	// Router off for an hour, back up: the hour belongs to no segment.
	if s.observe(t0+3600, up("wan")) {
		t.Fatal("a sample after a gap was reported as a change")
	}
	want := []WanAvailSegment{
		{Start: t0, End: t0, Up: true},
		{Start: t0 + 3600, End: t0 + 3600, Up: true},
	}
	if got := segs(s, "wan"); !reflect.DeepEqual(got, want) {
		t.Fatalf("segments = %+v, want %+v", got, want)
	}
	// Back down after a gap is not a transition either: nobody saw when.
	s2 := newWanAvailStore()
	s2.observe(t0, up("wan"))
	if s2.observe(t0+3600, down("wan")) {
		t.Fatal("a down sample after a gap was reported as a change")
	}
	if got := segs(s2, "wan"); len(got) != 2 || got[1].Start != t0+3600 {
		t.Fatalf("segments = %+v, want a new segment starting after the gap", got)
	}
}

func TestWanAvailAClockThatGoesBackStartsANewSegment(t *testing.T) {
	s := newWanAvailStore()
	s.observe(t0, up("wan"))
	s.observe(t0-600, up("wan"))
	if got := segs(s, "wan"); len(got) != 2 || got[0].End != t0 {
		t.Fatalf("segments = %+v, want the old one untouched and a new one", got)
	}
}

func TestWanAvailPrunesTheWindowAndTrimsTheStraddlingSegment(t *testing.T) {
	s := newWanAvailStore()
	keep := int64(wanAvailKeep / time.Second)
	s.uplinks["wan"] = &wanAvailLog{Source: "link", Segments: []WanAvailSegment{
		{Start: t0 - keep - 1000, End: t0 - keep - 500, Up: false}, // all outside
		{Start: t0 - keep - 100, End: t0 - keep + 100, Up: true},   // straddles
	}}
	s.uplinks["old"] = &wanAvailLog{Source: "link", Segments: []WanAvailSegment{
		{Start: t0 - keep - 900, End: t0 - keep - 800, Up: true},
	}}
	s.observe(t0, up("wan"))
	got := segs(s, "wan")
	if len(got) != 2 || got[0].Start != t0-keep || got[0].End != t0-keep+100 {
		t.Fatalf("segments = %+v, want the straddling one trimmed to the window and today's", got)
	}
	if _, ok := s.uplinks["old"]; ok {
		t.Fatal("an uplink with nothing left in the window was kept")
	}
}

func TestWanAvailNoUplinksWritesNothing(t *testing.T) {
	s := newWanAvailStore()
	if s.observe(t0, map[string]wanAvailVerdict{}) {
		t.Fatal("no uplinks reported a change")
	}
	if _, ok := s.encode(t0+3600, true); ok {
		t.Fatal("an AP with no uplink wrote the file")
	}
}

func TestWanAvailWritesOnChangeOrAtTheCheckpoint(t *testing.T) {
	s := newWanAvailStore()
	s.observe(t0, up("wan"))
	// No file yet (nothing loaded): the first sample creates it.
	if _, ok := s.encode(t0, false); !ok {
		t.Fatal("the first sample did not create the file")
	}
	if _, ok := s.encode(t0+30, true); ok {
		t.Fatal("wrote again with nothing new")
	}
	s.observe(t0+30, up("wan"))
	if _, ok := s.encode(t0+30, true); !ok {
		t.Fatal("a forced write (state change, shutdown) did not write")
	}
	s.observe(t0+60, up("wan"))
	cp := int64(wanAvailCheckpoint / time.Second)
	if _, ok := s.encode(t0+30+cp-1, false); ok {
		t.Fatal("wrote before the checkpoint interval")
	}
	if _, ok := s.encode(t0+30+cp, false); !ok {
		t.Fatal("did not write at the checkpoint interval")
	}
}

func TestWanAvailSurvivesARestart(t *testing.T) {
	s := newWanAvailStore()
	s.observe(t0, up("wan"))
	s.observe(t0+30, down("wan"))
	data, ok := s.encode(t0+30, true)
	if !ok {
		t.Fatal("nothing to write")
	}
	r := newWanAvailStore()
	if err := r.load(data, t0+600); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(segs(r, "wan"), segs(s, "wan")) {
		t.Fatalf("loaded %+v, want %+v", segs(r, "wan"), segs(s, "wan"))
	}
	// Loaded data is already on disk: the next checkpoint counts from the
	// load, so the restart does not write at once.
	r.observe(t0+630, up("wan"))
	if _, ok := r.encode(t0+630, false); ok {
		t.Fatal("wrote right after loading")
	}
	if err := r.load([]byte("{not json"), t0); err == nil {
		t.Fatal("a corrupt file loaded without an error")
	}
}

func TestWanAvailSnapshotListsCurrentUplinksThenTheOnesThatAreGone(t *testing.T) {
	s := newWanAvailStore()
	s.observe(t0, map[string]wanAvailVerdict{"wan": {up: true, source: "link"}, "lte": {up: true, source: "link"}, "zzz": {up: true, source: "link"}})
	s.observe(t0+30, map[string]wanAvailVerdict{"wan": {up: true, source: "mwan3"}, "lte": {up: false, source: "mwan3"}})
	snap := s.snapshot(t0 + 30)
	var got []string
	for _, u := range snap.Uplinks {
		got = append(got, u.Name)
	}
	if want := []string{"lte", "wan", "zzz"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("order = %v, want %v", got, want)
	}
	if !snap.Uplinks[0].Current || !snap.Uplinks[1].Current || snap.Uplinks[2].Current {
		t.Fatalf("current flags wrong: %+v", snap.Uplinks)
	}
	if snap.Uplinks[1].Source != "mwan3" {
		t.Fatalf("source = %q, want the latest one", snap.Uplinks[1].Source)
	}
	if snap.Interval != 30 || snap.Since != t0+30-int64(wanAvailKeep/time.Second) {
		t.Fatalf("interval/since = %d/%d", snap.Interval, snap.Since)
	}
	// The snapshot is a copy: changing it does not touch the store.
	snap.Uplinks[1].Segments[0].Up = false
	if !segs(s, "wan")[0].Up {
		t.Fatal("the snapshot shares memory with the store")
	}
}

func TestWanAvailBoundsAFlappingLink(t *testing.T) {
	s := newWanAvailStore()
	for i := int64(0); i < wanAvailMaxSegments+50; i++ {
		v := up("wan")
		if i%2 == 1 {
			v = down("wan")
		}
		s.observe(t0+i*30, v)
	}
	if n := len(segs(s, "wan")); n != wanAvailMaxSegments {
		t.Fatalf("%d segments, want the cap %d", n, wanAvailMaxSegments)
	}
}

func TestWanAvailVerdictPrefersTheMwan3CheckWhenItTracksTheLink(t *testing.T) {
	cands := []WanCandidate{{Name: "wan", Up: true}, {Name: "lte", Up: true}, {Name: "wwan", Up: false}}
	cfg := mwanConfig{Ifaces: map[string]mwanIface{
		"wan": {Enabled: true},
		"lte": {Enabled: false}, // configured but not tracked
	}}
	states := map[string]string{"wan": "offline", "lte": "online"}
	got := wanAvailVerdicts(cands, cfg, states)
	want := map[string]wanAvailVerdict{
		"wan":  {up: false, source: "mwan3"}, // link up, no Internet
		"lte":  {up: true, source: "link"},
		"wwan": {up: false, source: "link"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("verdicts = %+v, want %+v", got, want)
	}
	// mwan3 not running: every link reads its interface state.
	got = wanAvailVerdicts(cands, cfg, nil)
	if got["wan"] != (wanAvailVerdict{up: true, source: "link"}) {
		t.Fatalf("without mwan3, wan = %+v", got["wan"])
	}
}

func TestWanAvailARebootIsNotAnOutage(t *testing.T) {
	up := map[string]wanAvailVerdict{"wan": {up: true, source: "link"}}
	down := map[string]wanAvailVerdict{"wan": {up: false, source: "link"}}
	before := newWanAvailStore()
	before.observe(1000, up)
	before.observe(1030, up)
	data, _ := before.encode(1030, true)

	boot := func() *wanAvailStore {
		s := newWanAvailStore()
		if err := s.load(data, 1060); err != nil {
			t.Fatal(err)
		}
		s.setSettling(true)
		return s
	}
	downs := func(s *wanAvailStore, now int64) []WanAvailSegment {
		var out []WanAvailSegment
		for _, seg := range s.snapshot(now).Uplinks[0].Segments {
			if !seg.Up {
				out = append(out, seg)
			}
		}
		return out
	}

	// The clock resumes where the record ends and the WAN takes a minute.
	s := boot()
	s.observe(1060, down)
	s.observe(1090, down)
	s.observe(1120, up)
	if got := downs(s, 1120); len(got) != 0 {
		t.Fatalf("a reboot was recorded as an outage: %+v", got)
	}
	// It was up already: a drop counts, still inside the grace.
	s.observe(1150, down)
	if got := downs(s, 1150); len(got) != 1 {
		t.Fatalf("a drop after coming up was lost: %+v", got)
	}

	// It never comes up: an outage from the end of the grace on.
	s = boot()
	s.observe(1060, down)
	s.setSettling(false)
	s.observe(1240, down)
	s.observe(1270, down)
	if got := downs(s, 1270); len(got) != 1 || got[0].Start != 1240 {
		t.Fatalf("a WAN that stays down after a boot was lost: %+v", got)
	}
}
