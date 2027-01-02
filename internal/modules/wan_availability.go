package modules

import (
	"context"
	"encoding/json"
	"log"
	"os"
	"os/signal"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/gnacho/netgrip/internal/executor"
	"github.com/gnacho/netgrip/internal/ubus"
)

// WAN availability (#1932). "How many times did the Internet drop this month,
// and for how long?" had no answer: the monitor saw the WAN go down and come
// back, sent the notice and kept nothing, and it only looks when a
// notification channel is on. This keeps its own record per uplink, on its
// own loop, for 31 days.
//
// The record is a list of segments per uplink: a stretch of consecutive
// samples with the same verdict. A gap between two segments is "no data"
// (router off, panel stopped or upgrading), never "down": a reboot is not an
// outage. The verdict is mwan3's when it tracks the link, which is real
// connectivity, and netifd's link state otherwise, which is what the WAN-down
// notice uses.
//
// Flash: the file is written when an uplink changes state, and otherwise at
// most every wanAvailCheckpoint while samples accumulate, plus once when procd
// stops the panel. The checkpoint bounds how much of the tail a power cut
// loses; it is the same class of write as history.json's.
var wanAvailPath = "/etc/netgrip/wan-availability.json"

const (
	wanAvailEvery = 30 * time.Second
	// wanAvailGap is how far apart two samples can be and still belong to
	// the same segment. Past it, the time between them is no data.
	wanAvailGap        = 3 * wanAvailEvery
	wanAvailKeep       = 31 * 24 * time.Hour
	wanAvailCheckpoint = 10 * time.Minute
	// wanAvailRefresh is how often the uplink list (two uci reads) and
	// whether mwan3 runs are read again. Each sample only costs an
	// interface dump and the mwan3 state files.
	wanAvailRefresh = 5 * time.Minute
	// wanAvailMaxSegments bounds one uplink's list, whatever happens: a link
	// flapping every sample for 31 days must not grow the file without end.
	wanAvailMaxSegments = 4000
	// wanAvailBootGrace is how long after boot an uplink may still be
	// coming up. Until it is up once, or this passes, it is no data.
	wanAvailBootGrace = 3 * time.Minute
)

// WanAvailSegment is a stretch of samples with the same verdict. Start and
// End are Unix seconds; End is the last sample of the stretch.
type WanAvailSegment struct {
	Start int64 `json:"start"`
	End   int64 `json:"end"`
	Up    bool  `json:"up"`
}

// WanAvailUplink is the record of one uplink.
type WanAvailUplink struct {
	Name string `json:"name"`
	// Source is where the latest verdict came from: "mwan3" (its
	// connectivity check) or "link" (netifd's interface state).
	Source string `json:"source" tsenum:"mwan3|link"`
	// Current is false for an uplink that is no longer configured, kept
	// until its record ages out.
	Current  bool              `json:"current"`
	Segments []WanAvailSegment `json:"segments"`
}

// WanAvailability is GET /api/wan/availability.
type WanAvailability struct {
	// Since is the start of the window (Now minus 31 days).
	Since int64 `json:"since"`
	Now   int64 `json:"now"`
	// Interval is the sampling period in seconds, so the UI can tell a
	// live segment (End within a couple of intervals of Now) from one that
	// ended when the panel stopped.
	Interval int              `json:"interval"`
	Uplinks  []WanAvailUplink `json:"uplinks"`
}

type wanAvailVerdict struct {
	up     bool
	source string
}

type wanAvailLog struct {
	Source   string            `json:"source"`
	Segments []WanAvailSegment `json:"segments"`
}

type wanAvailFile struct {
	Version int                     `json:"version"`
	Uplinks map[string]*wanAvailLog `json:"uplinks"`
}

type wanAvailStore struct {
	mu        sync.Mutex
	uplinks   map[string]*wanAvailLog
	current   []string
	dirty     bool
	lastWrite int64
	// settling is set while the router is still booting; seenUp is what
	// has been up since the panel started.
	settling bool
	seenUp   map[string]bool
}

func newWanAvailStore() *wanAvailStore {
	return &wanAvailStore{uplinks: map[string]*wanAvailLog{}, seenUp: map[string]bool{}}
}

func (s *wanAvailStore) setSettling(on bool) {
	s.mu.Lock()
	s.settling = on
	s.mu.Unlock()
}

// observe records one sample of every current uplink at now. It returns true
// when an uplink changed state, which is the write that must not wait.
func (s *wanAvailStore) observe(now int64, verdicts map[string]wanAvailVerdict) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	names := make([]string, 0, len(verdicts))
	for name := range verdicts {
		names = append(names, name)
	}
	sort.Strings(names)
	s.current = names
	if len(names) == 0 {
		// An AP or a switch: nothing to record, and nothing to write.
		return false
	}

	changed := false
	gap := int64(wanAvailGap / time.Second)
	for _, name := range names {
		v := verdicts[name]
		if v.up {
			s.seenUp[name] = true
		} else if s.settling && !s.seenUp[name] {
			// Still dialling after a boot. Without an RTC the clock
			// also resumes right where the record ends, so this would
			// read as an outage that starts at the last sample.
			continue
		}
		l := s.uplinks[name]
		if l == nil {
			l = &wanAvailLog{}
			s.uplinks[name] = l
		}
		l.Source = v.source
		n := len(l.Segments)
		switch {
		case n == 0 || now-l.Segments[n-1].End > gap || now < l.Segments[n-1].End:
			// First sample, a gap (no data in between), or a clock that
			// went back: a new segment on its own.
			l.Segments = append(l.Segments, WanAvailSegment{Start: now, End: now, Up: v.up})
		case l.Segments[n-1].Up == v.up:
			l.Segments[n-1].End = now
		default:
			// The change happened somewhere since the previous sample;
			// the new state gets that interval, so a drop is never
			// shorter than what was seen.
			prevEnd := l.Segments[n-1].End
			l.Segments = append(l.Segments, WanAvailSegment{Start: prevEnd, End: now, Up: v.up})
			changed = true
		}
		if len(l.Segments) > wanAvailMaxSegments {
			l.Segments = l.Segments[len(l.Segments)-wanAvailMaxSegments:]
		}
	}
	s.pruneLocked(now)
	s.dirty = true
	return changed
}

// pruneLocked drops what is older than the window and trims a segment that
// straddles its start. An uplink left with nothing is forgotten.
func (s *wanAvailStore) pruneLocked(now int64) {
	since := now - int64(wanAvailKeep/time.Second)
	for name, l := range s.uplinks {
		keep := l.Segments[:0]
		for _, seg := range l.Segments {
			if seg.End < since {
				continue
			}
			if seg.Start < since {
				seg.Start = since
			}
			keep = append(keep, seg)
		}
		l.Segments = keep
		if len(l.Segments) == 0 {
			delete(s.uplinks, name)
		}
	}
}

// snapshot is the API view at now: current uplinks first, in name order, then
// the ones that are gone but still inside the window.
func (s *wanAvailStore) snapshot(now int64) WanAvailability {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneLocked(now)
	res := WanAvailability{
		Since:    now - int64(wanAvailKeep/time.Second),
		Now:      now,
		Interval: int(wanAvailEvery / time.Second),
		Uplinks:  []WanAvailUplink{},
	}
	isCurrent := map[string]bool{}
	for _, name := range s.current {
		isCurrent[name] = true
	}
	var gone []string
	for name := range s.uplinks {
		if !isCurrent[name] {
			gone = append(gone, name)
		}
	}
	sort.Strings(gone)
	add := func(name string, current bool) {
		l := s.uplinks[name]
		if l == nil {
			return
		}
		segs := make([]WanAvailSegment, len(l.Segments))
		copy(segs, l.Segments)
		res.Uplinks = append(res.Uplinks, WanAvailUplink{Name: name, Source: l.Source, Current: current, Segments: segs})
	}
	for _, name := range s.current {
		add(name, true)
	}
	for _, name := range gone {
		add(name, false)
	}
	return res
}

// encode returns the file contents when there is something to write and
// marks it written; force ignores the checkpoint interval.
func (s *wanAvailStore) encode(now int64, force bool) ([]byte, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.dirty {
		return nil, false
	}
	if !force && now-s.lastWrite < int64(wanAvailCheckpoint/time.Second) {
		return nil, false
	}
	data, err := json.Marshal(wanAvailFile{Version: 1, Uplinks: s.uplinks})
	if err != nil {
		return nil, false
	}
	s.dirty = false
	s.lastWrite = now
	return data, true
}

func (s *wanAvailStore) load(data []byte, now int64) error {
	var f wanAvailFile
	if err := json.Unmarshal(data, &f); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.uplinks = map[string]*wanAvailLog{}
	for name, l := range f.Uplinks {
		if l != nil && name != "" {
			s.uplinks[name] = l
		}
	}
	s.pruneLocked(now)
	// What was on disk is already written: the first checkpoint counts
	// from here, not from the epoch.
	s.lastWrite = now
	return nil
}

// wanAvailVerdicts decides each uplink's state from the candidates (built
// with a fresh interface dump) and mwan3's state files when it runs. An
// interface mwan3 does not track keeps the link state.
func wanAvailVerdicts(cands []WanCandidate, cfg mwanConfig, states map[string]string) map[string]wanAvailVerdict {
	out := make(map[string]wanAvailVerdict, len(cands))
	for _, c := range cands {
		if states != nil {
			if iface, ok := cfg.Ifaces[c.Name]; ok && iface.Enabled {
				if st, tracked := states[c.Name]; tracked {
					out[c.Name] = wanAvailVerdict{up: st == "online", source: "mwan3"}
					continue
				}
			}
		}
		out[c.Name] = wanAvailVerdict{up: c.Up, source: "link"}
	}
	return out
}

// readMwanStates reads mwan3's per-interface verdicts from its state files,
// the same ones mwanLiveState reads, without the uci call. nil when the
// directory is not there (mwan3 not started yet).
func readMwanStates() map[string]string {
	entries, err := os.ReadDir(mwanStateDir)
	if err != nil {
		return nil
	}
	states := map[string]string{}
	for _, e := range entries {
		b, err := os.ReadFile(mwanStateDir + "/" + e.Name())
		if err != nil {
			continue
		}
		if st := strings.TrimSpace(string(b)); st != "" {
			states[e.Name()] = st
		}
	}
	return states
}

var (
	wanAvail     = newWanAvailStore()
	wanAvailOnce sync.Once
	// wanAvailFlushed closes once the write on the way out is done.
	wanAvailFlushed = make(chan struct{})
)

// StartWanAvailability loads the record and starts sampling.
func StartWanAvailability() {
	wanAvailOnce.Do(func() {
		if data, err := os.ReadFile(wanAvailPath); err == nil {
			if err := wanAvail.load(data, time.Now().Unix()); err != nil {
				log.Printf("netgrip: wan availability: ignoring %s: %v", wanAvailPath, err)
			}
		}
		go wanAvailLoop()
	})
}

// WaitWanAvailabilityFlushed holds the exit for the last write, up to limit.
func WaitWanAvailabilityFlushed(limit time.Duration) {
	select {
	case <-wanAvailFlushed:
	case <-time.After(limit):
	}
}

// WanAvailabilityNow is the API view.
func WanAvailabilityNow() WanAvailability {
	return wanAvail.snapshot(time.Now().Unix())
}

// wanAvailBooting reports whether the router started less than
// wanAvailBootGrace ago. It reads the uptime, not the clock, which jumps when
// NTP answers.
func wanAvailBooting() bool {
	up, err := systemUptime()
	return err == nil && up < wanAvailBootGrace
}

func wanAvailWrite(now int64, force bool) {
	data, ok := wanAvail.encode(now, force)
	if !ok {
		return
	}
	if err := writeFileAtomic(wanAvailPath, data); err != nil {
		log.Printf("netgrip: wan availability: %v", err)
		wanAvail.mu.Lock()
		wanAvail.dirty = true
		wanAvail.mu.Unlock()
	}
}

func wanAvailLoop() {
	defer close(wanAvailFlushed)
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	var (
		show        map[string]uciSection
		zones       []FWZone
		lan         []string
		mwanCfg     mwanConfig
		mwanRunning bool
		refreshed   time.Time
	)
	sampleOnce := func() {
		now := time.Now()
		if show == nil || now.Sub(refreshed) >= wanAvailRefresh {
			if out, err := uciShowNetwork(); err == nil {
				show = parseUCIShow(out, "network")
			}
			zones = []FWZone{}
			if out, err := deadlineOutput("uci", "show", "firewall"); err == nil {
				zones = parseFWZonesFrom(string(out))
			}
			lan = []string{LANDevice(), LANBridge()}
			mwanRunning = pkgInstalled(mwanPkg) && executor.ServiceRunning(mwanPkg)
			mwanCfg = mwanConfig{}
			if mwanRunning {
				if out, err := deadlineOutput("uci", "show", mwanPkg); err == nil {
					mwanCfg = readMwanConfig(string(out))
				}
			}
			refreshed = now
		}
		if show == nil {
			return
		}
		dump, err := ubus.DumpInterfaces()
		if err != nil {
			// No interface state, no verdict: a gap, not an outage.
			return
		}
		cands := classifyWanCandidates(show, zones, dump, lan)
		var states map[string]string
		if mwanRunning {
			states = readMwanStates()
		}
		cfg := mwanCfg
		wanAvail.setSettling(wanAvailBooting())
		if wanAvail.observe(now.Unix(), wanAvailVerdicts(cands, cfg, states)) {
			wanAvailWrite(now.Unix(), true)
			return
		}
		wanAvailWrite(now.Unix(), false)
	}

	ticker := time.NewTicker(wanAvailEvery)
	defer ticker.Stop()
	sampleOnce()
	for {
		select {
		case <-ticker.C:
			sampleOnce()
		case <-ctx.Done():
			wanAvailWrite(time.Now().Unix(), true)
			return
		}
	}
}
