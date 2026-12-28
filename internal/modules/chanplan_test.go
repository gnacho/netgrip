package modules

import (
	"fmt"
	"strconv"
	"testing"
)

func TestBandBlocks24Scores13AndSuggestsOnlyOrthodox(t *testing.T) {
	blocks := bandBlocks("2g", 20)
	if len(blocks) != 13 {
		t.Fatalf("2.4 GHz must score all 13 channels, got %d", len(blocks))
	}
	recommendable := []int{}
	for _, b := range blocks {
		if b.Recommendable {
			recommendable = append(recommendable, b.Channel)
		}
	}
	want := []int{1, 6, 11}
	if len(recommendable) != len(want) {
		t.Fatalf("recommendable = %v", recommendable)
	}
	for i := range want {
		if recommendable[i] != want[i] {
			t.Fatalf("recommendable = %v, want %v", recommendable, want)
		}
	}
}

func TestBandBlocks5NoOverlapAt80(t *testing.T) {
	blocks := bandBlocks("5g", 80)
	seen := map[int]bool{}
	for _, b := range blocks {
		if seen[b.Channel] {
			t.Fatalf("channel %d appears twice", b.Channel)
		}
		seen[b.Channel] = true
	}
	// Valid 80 MHz blocks: UNII-1 (36-48), UNII-2A (52-64), UNII-2C
	// (100-112, 116-128, 132-144), UNII-3 (149-161) and the lone 165. The
	// gap 68-96 is not assigned and must not appear (#1671).
	want := []int{36, 52, 100, 116, 132, 149, 165}
	if len(blocks) != len(want) {
		t.Fatalf("80 MHz blocks = %v", blocks)
	}
	for i := range want {
		if blocks[i].Channel != want[i] {
			t.Fatalf("block %d = %d, want %d", i, blocks[i].Channel, want[i])
		}
	}
	// 36 covers 36-48 and is UNII-1; 149 is UNII-3. Both recommendable.
	if !blocks[0].Recommendable || blocks[0].DFS {
		t.Errorf("36 at 80 MHz should be recommendable and non-DFS: %+v", blocks[0])
	}
}

func TestBandBlocks5MarksDFS(t *testing.T) {
	blocks := bandBlocks("5g", 20)
	byCh := map[int]ChannelScore{}
	for _, b := range blocks {
		byCh[b.Channel] = b
	}
	if !byCh[52].DFS || byCh[52].Recommendable {
		t.Errorf("52 is DFS and must not be recommendable: %+v", byCh[52])
	}
	if byCh[36].DFS || !byCh[36].Recommendable {
		t.Errorf("36 must be recommendable: %+v", byCh[36])
	}
	if byCh[100].Recommendable {
		t.Errorf("100 is DFS, cannot be recommended")
	}
	if byCh[165].DFS || !byCh[165].Recommendable {
		t.Errorf("165 is UNII-3, not DFS, and must be recommendable: %+v", byCh[165])
	}
}

func TestBandBlocks6OnlyPSCAt20(t *testing.T) {
	blocks := bandBlocks("6g", 20)
	if len(blocks) == 0 {
		t.Fatal("6 GHz has no blocks")
	}
	for _, b := range blocks {
		wantPSC := isPSC6(b.Channel)
		if b.Recommendable != wantPSC {
			t.Errorf("channel %d recommendable=%v, want %v", b.Channel, b.Recommendable, wantPSC)
		}
	}
}

// The point of the port: a loud neighbour must dominate a far one.
func TestChannelScoreWeightIsInPowerDomain(t *testing.T) {
	loud := []WifiChanNeighbor{{Channel: 6, Signal: -50}}
	far := []WifiChanNeighbor{{Channel: 6, Signal: -85}}
	loudScore, _, loudStrongest := channelScoreDetailed(loud, 6, 0)
	farScore, _, _ := channelScoreDetailed(far, 6, 0)
	if loudScore <= farScore*100 {
		t.Fatalf("a -50 neighbour must weigh far more than a -85 one: %d vs %d", loudScore, farScore)
	}
	if loudStrongest != -50 {
		t.Errorf("strongest = %d", loudStrongest)
	}
}

func TestChannelScoreAdjacentCountsLess(t *testing.T) {
	same := []WifiChanNeighbor{{Channel: 6, Signal: -60}}
	adj := []WifiChanNeighbor{{Channel: 7, Signal: -60}}
	far := []WifiChanNeighbor{{Channel: 9, Signal: -60}}

	sSame, nSame, _ := channelScoreDetailed(same, 6, 0)
	sAdj, nAdj, _ := channelScoreDetailed(adj, 6, 0)
	sFar, nFar, _ := channelScoreDetailed(far, 6, 0)

	if sSame <= sAdj {
		t.Errorf("same channel (%d) must score worse than adjacent (%d)", sSame, sAdj)
	}
	if nSame != 1 || nAdj != 1 {
		t.Errorf("counts = %d, %d", nSame, nAdj)
	}
	if sFar != 0 || nFar != 0 {
		t.Errorf("3 channels away must not count: score %d, neighbours %d", sFar, nFar)
	}
}

// 30% threshold: a small improvement is not worth dropping every client.
func TestRecommendationNeeds30Percent(t *testing.T) {
	scores := []ChannelScore{
		{Channel: 1, Score: 10000, Recommendable: true, Neighbors: 1},
		{Channel: 6, Score: 8000, Recommendable: true, Neighbors: 1},
		{Channel: 11, Score: 100, Recommendable: true, Neighbors: 1},
	}
	// Current channel 1 at 10000; best is 100 (11), which is 99% quieter:
	// recommend 11.
	rec, reason, _, _ := recommendFromScores(scores, 1, 20, "2g", 0, true)
	if rec != 11 || reason != "less_congested" {
		t.Fatalf("rec=%d reason=%s", rec, reason)
	}

	// Now the best is only 10% quieter: keep the current one.
	scores[2].Score = 9000
	rec, reason, _, _ = recommendFromScores(scores, 1, 20, "2g", 0, true)
	if rec != 1 || reason != "current_ok" {
		t.Fatalf("a 10%% gain must not move: rec=%d reason=%s", rec, reason)
	}
}

func TestRecommendationLeavesDFSWithoutNeighbours(t *testing.T) {
	scores := bandBlocks("5g", 20)
	// 52 is DFS; with no neighbours every score is 0.
	rec, reason, confidence, _ := recommendFromScores(scores, 52, 20, "5g", 0, true)
	if rec == 52 {
		t.Fatal("a DFS channel must be left even with no neighbours")
	}
	if reason != "avoid_dfs" || confidence != "high" {
		t.Fatalf("reason=%s confidence=%s", reason, confidence)
	}
}

func TestRecommendationDoesNotMoveOnTie(t *testing.T) {
	scores := bandBlocks("2g", 20)
	rec, reason, _, _ := recommendFromScores(scores, 6, 20, "2g", 0, true)
	if rec != 6 || reason != "current_ok" {
		t.Fatalf("clean band must keep the channel: rec=%d reason=%s", rec, reason)
	}
}

func TestUtilizationRaisesTheCurrentScore(t *testing.T) {
	base := 1000
	if addUtilization(base, 0) != base {
		t.Fatal("no utilization must not change the score")
	}
	if addUtilization(base, 50) <= base {
		t.Fatal("utilization must add load")
	}
	if addUtilization(base, 100) != base+10000 {
		t.Fatal("a fully busy channel adds 10000")
	}
}

func TestChannelInBand(t *testing.T) {
	cases := []struct {
		band string
		ch   int
		want bool
	}{
		{"2g", 6, true},
		{"2g", 14, true},
		{"2g", 323, false},
		{"5g", 36, true},
		{"5g", 195, false},
		{"6g", 233, true},
	}
	for _, c := range cases {
		if got := channelInBand(c.band, c.ch); got != c.want {
			t.Errorf("channelInBand(%s,%d)=%v, want %v", c.band, c.ch, got, c.want)
		}
	}
}

// #848: the measured airtime of the current channel is not a reason to move
// when the alternative has the same neighbour load.
func TestEqualNeighbourLoadKeepsTheChannel(t *testing.T) {
	// Real shape from the AX9000: 5 GHz on 36, loads 0 everywhere except a
	// faint neighbour on 52, and a measured 2.8% airtime on the current one.
	scores := bandBlocks("5g", 80)
	scores[0].Score, scores[0].Neighbors = 0, 0 // 36
	scores[1].Score, scores[1].Neighbors = 5, 1 // 52, DFS
	rec, reason, _, _ := recommendFromScores(scores, 36, 80, "5g", 2.8, true)
	if rec != 36 || reason != "current_ok" {
		t.Fatalf("an idle radio must stay: rec=%d reason=%s", rec, reason)
	}
}

// But a real difference in neighbour load still moves it, airtime included.
func TestRealDifferenceStillMoves(t *testing.T) {
	scores := bandBlocks("5g", 80)
	// 149 is UNII-3, recommendable; 36 is UNII-1 and clean.
	for i := range scores {
		scores[i].Score, scores[i].Neighbors = 0, 0
		if scores[i].Channel == 149 {
			scores[i].Score, scores[i].Neighbors = 900, 2 // 149, crowded
		}
	}
	rec, reason, _, _ := recommendFromScores(scores, 149, 80, "5g", 0, true)
	if rec != 36 || reason != "less_congested" {
		t.Fatalf("a crowded block must move: rec=%d reason=%s", rec, reason)
	}
}

// #850: the real AX9000 readings, both of them.
func TestRealReadingsVerdict(t *testing.T) {
	// 2.4 GHz on channel 1: two neighbours (-66 on 1, -62 on 9) plus a very
	// loud one on 4/6. Channel 11 is quieter, so it must move.
	n24 := []WifiChanNeighbor{
		{Channel: 1, Signal: -66}, {Channel: 4, Signal: -25}, {Channel: 4, Signal: -80},
		{Channel: 6, Signal: -25}, {Channel: 6, Signal: -78}, {Channel: 9, Signal: -62},
	}
	scores := bandBlocks("2g", 20)
	for i := range scores {
		scores[i].Score, scores[i].Neighbors, scores[i].Strongest = channelScoreDetailed(n24, scores[i].Channel, 0)
	}
	if rec, reason, _, _ := recommendFromScores(scores, 1, 20, "2g", 29.7, true); rec != 11 || reason != "less_congested" {
		t.Fatalf("2.4 GHz should move to 11: rec=%d reason=%s", rec, reason)
	}

	// 5 GHz on 36 with a faint neighbour on 52 and 2.8% airtime: nothing
	// reaches 149, so it stays.
	five := bandBlocks("5g", 80)
	five[1].Score, five[1].Neighbors = 5, 1
	if rec, reason, _, _ := recommendFromScores(five, 36, 80, "5g", 2.8, true); rec != 36 || reason != "current_ok" {
		t.Fatalf("5 GHz should stay on 36: rec=%d reason=%s", rec, reason)
	}
}

// #852: the neighbour load is never negative, even when the channel in use
// carries a lot of measured airtime.
func TestNeighbourLoadIsNeverNegative(t *testing.T) {
	scores := bandBlocks("2g", 20)
	for i := range scores {
		scores[i].Score, scores[i].Neighbors = 0, 0
	}
	// Channel 1 quiet, channel 11 with a real neighbour.
	scores[0].Score, scores[0].Neighbors = 100, 1
	scores[10].Score, scores[10].Neighbors = 900, 2

	// 80% airtime on channel 1: the load of 1 is 100, not negative, so a
	// quieter recommendable channel wins. 6 and 11 are both at 0, so the
	// assertion is "leaves channel 1", not a specific target.
	rec, reason, _, _ := recommendFromScores(scores, 1, 20, "2g", 80, true)
	if rec == 1 || reason != "less_congested" {
		t.Fatalf("a saturated channel must be left: rec=%d reason=%s", rec, reason)
	}
}

// #855: when the verdict is "keep", the best score shown is the block's own
// neighbour load, not the score inflated by the airtime in use.
func TestKeepShowsTheBlockLoadAsBest(t *testing.T) {
	scores := bandBlocks("2g", 20)
	for i := range scores {
		scores[i].Score, scores[i].Neighbors = 0, 0
	}
	scores[0].Score, scores[0].Neighbors = 900, 1   // ch 1 worse
	scores[5].Score, scores[5].Neighbors = 400, 2   // ch 6 in use
	scores[10].Score, scores[10].Neighbors = 900, 1 // ch 11 worse

	rec, reason, _, best := recommendFromScores(scores, 6, 20, "2g", 25, true)
	if rec != 6 || reason != "current_ok" {
		t.Fatalf("rec=%d reason=%s", rec, reason)
	}
	if best != 400 {
		t.Fatalf("best shown = %d, want the block's load 400", best)
	}
}

// planBlock returns the scored block that starts at channel.
func planBlock(t *testing.T, plan *ChannelPlan, channel int) ChannelScore {
	t.Helper()
	if plan == nil {
		t.Fatal("no plan")
	}
	for _, s := range plan.Scores {
		if s.Channel == channel {
			return s
		}
	}
	t.Fatalf("no block starts at %d", channel)
	return ChannelScore{}
}

// #1609: a 40/80/160 MHz radio occupies a block of channels, so a network
// whose primary channel is anywhere in the block is in the way, not only one
// on the block's first channel. At 20 MHz and on 2.4 GHz a channel is still
// scored on its own.
func TestChannelPlanScoresTheWholeBlock(t *testing.T) {
	at := func(signal float64, channels ...int) []WifiChanNeighbor {
		out := make([]WifiChanNeighbor, 0, len(channels))
		for _, ch := range channels {
			out = append(out, WifiChanNeighbor{Channel: ch, Signal: signal})
		}
		return out
	}
	cases := []struct {
		name      string
		band      string
		width     int
		neighbors []WifiChanNeighbor
		block     int
		want      int // neighbours counted on the block
	}{
		{"80 MHz, three inside 36-48", "5g", 80, at(-50, 40, 44, 48), 36, 3},
		{"80 MHz, only on the first channel", "5g", 80, at(-50, 36, 36), 36, 2},
		{"80 MHz, first channel of the next block", "5g", 80, at(-50, 52), 36, 0},
		{"80 MHz, last channel of the previous block", "5g", 80, at(-50, 48), 52, 0},
		{"80 MHz, 144 is not part of 149-161", "5g", 80, at(-50, 144), 149, 0},
		{"80 MHz, 165 is not part of 149-161", "5g", 80, at(-50, 165), 149, 0},
		{"80 MHz, three inside 149-161", "5g", 80, at(-50, 153, 157, 161), 149, 3},
		{"40 MHz, the pair 36+40", "5g", 40, at(-50, 36, 40), 36, 2},
		{"40 MHz, 44 belongs to the next pair", "5g", 40, at(-50, 44), 36, 0},
		{"160 MHz, both ends of 36-64", "5g", 160, at(-50, 36, 64), 36, 2},
		{"160 MHz, 100 is outside 36-64", "5g", 160, at(-50, 100), 36, 0},
		{"6 GHz 80 MHz, three inside 1-13", "6g", 80, at(-50, 5, 9, 13), 1, 3},
		{"6 GHz 80 MHz, 17 starts the next block", "6g", 80, at(-50, 17), 1, 0},
		{"20 MHz, 40-48 are other channels", "5g", 20, at(-50, 40, 44, 48), 36, 0},
		{"20 MHz, its own channel", "5g", 20, at(-50, 36, 40), 36, 1},
		{"2.4 GHz at 40 MHz, channel 5 is not channel 1", "2g", 40, at(-50, 5), 1, 0},
		{"2.4 GHz, adjacent channels still count", "2g", 20, at(-50, 5, 6, 8, 9), 6, 3},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			plan := buildChannelPlan(WifiChanRadio{Band: c.band, Channel: c.block, Width: c.width, Neighbors: c.neighbors, ScanComplete: true})
			got := planBlock(t, plan, c.block)
			if got.Neighbors != c.want {
				t.Fatalf("block %d counts %d neighbours (score %d), want %d", c.block, got.Neighbors, got.Score, c.want)
			}
			if c.want == 0 && got.Score != 0 {
				t.Fatalf("block %d scores %d with no neighbour of its own", c.block, got.Score)
			}
		})
	}
}

// #1609: where a network sits inside the block does not change what it
// costs, and the loudest one is reported whichever channel it is on.
func TestChannelPlanBlockScoreIsTheSameAnywhereInside(t *testing.T) {
	radio := func(channels [3]int) WifiChanRadio {
		return WifiChanRadio{Band: "5g", Channel: 149, Width: 80, ScanComplete: true, Neighbors: []WifiChanNeighbor{
			{Channel: channels[0], Signal: -45},
			{Channel: channels[1], Signal: -48},
			{Channel: channels[2], Signal: -50},
		}}
	}
	onFirst := planBlock(t, buildChannelPlan(radio([3]int{36, 36, 36})), 36)
	spread := planBlock(t, buildChannelPlan(radio([3]int{40, 44, 48})), 36)
	if onFirst.Score == 0 || spread != onFirst {
		t.Fatalf("spread over 40/44/48: %+v, all on 36: %+v", spread, onFirst)
	}
	if spread.Strongest != -45 {
		t.Fatalf("strongest = %d, want -45", spread.Strongest)
	}
}

// iwScanBSS renders one BSS the way `iw dev <if> scan` prints it. signal is
// the text after "signal:"; empty leaves the line out, as a scan the driver
// cut short does.
func iwScanBSS(bssid string, freq int, signal, ssid string) string {
	b := "BSS " + bssid + "(on phy1-ap0)\n" +
		"\tlast seen: 81234.567s [boottime]\n" +
		"\tTSF: 0 usec (0d, 00:00:00)\n" +
		"\tfreq: " + strconv.Itoa(freq) + ".0\n" +
		"\tbeacon interval: 100 TUs\n" +
		"\tcapability: ESS Privacy SpectrumMgmt (0x0111)\n"
	if signal != "" {
		b += "\tsignal: " + signal + "\n"
	}
	return b + "\tlast seen: 120 ms ago\n" +
		"\tSSID: " + ssid + "\n"
}

// #1609: the plan used to send an 80 MHz radio from a block with one faint
// network onto a block with three loud ones, because none of the three was
// on the block's first channel.
func TestChannelPlanDoesNotRecommendABusyBlock(t *testing.T) {
	scan := iwScanBSS("02:00:00:00:00:01", 5745, "-70.00 dBm", "far") + // 149
		iwScanBSS("02:00:00:00:00:02", 5200, "-45.00 dBm", "next-door") + // 40
		iwScanBSS("02:00:00:00:00:03", 5220, "-48.00 dBm", "next-door-guest") + // 44
		iwScanBSS("02:00:00:00:00:04", 5240, "-50.00 dBm", "upstairs") // 48
	neighbors, ok := parseScanNeighbors(scan)
	if !ok || len(neighbors) != 4 {
		t.Fatalf("scan parsed into %d neighbours, want 4", len(neighbors))
	}
	plan := buildChannelPlan(WifiChanRadio{Radio: "radio1", Band: "5g", Channel: 149, Width: 80, Htmode: "HE80", Neighbors: neighbors, ScanComplete: true})
	busy, current := planBlock(t, plan, 36), planBlock(t, plan, 149)
	if busy.Score <= current.Score {
		t.Errorf("block 36-48 (three networks at -45..-50 dBm) scores %d, block 149-161 (one at -70 dBm) scores %d", busy.Score, current.Score)
	}
	if plan.Recommended != 149 || plan.Reason != "current_ok" {
		t.Fatalf("recommended %d (%s, confidence %s), want to stay on 149", plan.Recommended, plan.Reason, plan.Confidence)
	}
}

// #1609: a neighbour parsed without a usable signal carries Signal 0, and
// 0 dBm in the power domain is a million neighbours at -60 dBm. Zero or
// above is not a measurement, so it is not scored.
func TestChannelScoreIgnoresANeighbourWithoutSignal(t *testing.T) {
	measured := []WifiChanNeighbor{{Channel: 6, Signal: -60}, {Channel: 7, Signal: -72}}
	wantScore, wantCount, wantStrongest := channelScoreDetailed(measured, 6, 0)
	if wantScore != 1015 || wantCount != 2 || wantStrongest != -60 {
		t.Fatalf("measured neighbours alone: score %d, count %d, strongest %d", wantScore, wantCount, wantStrongest)
	}
	for _, signal := range []float64{0, 0.5, 45} {
		ghosts := []WifiChanNeighbor{{Channel: 6, Signal: signal}, {Channel: 5, Signal: signal}}
		if score, count, strongest := channelScoreDetailed(ghosts, 6, 0); score != 0 || count != 0 || strongest != 0 {
			t.Errorf("signal %v alone: score %d, count %d, strongest %d, want all 0", signal, score, count, strongest)
		}
		score, count, strongest := channelScoreDetailed(append(ghosts, measured...), 6, 0)
		if score != wantScore || count != wantCount || strongest != wantStrongest {
			t.Errorf("signal %v next to measured ones: score %d, count %d, strongest %d, want %d, %d, %d",
				signal, score, count, strongest, wantScore, wantCount, wantStrongest)
		}
	}
}

// #1609: the score is an int, 32 bits on the routers. One neighbour at
// "0 dBm" is 1e9, so three of them wrapped the busiest channel around to
// the most negative score, which is the best one.
func TestChannelScoreDoesNotOverflowWithoutSignal(t *testing.T) {
	neighbors := []WifiChanNeighbor{{Channel: 36, Signal: -60}}
	for i := 0; i < 50; i++ {
		neighbors = append(neighbors, WifiChanNeighbor{Channel: 36, Signal: 0})
	}
	if score, count, _ := channelScoreDetailed(neighbors, 36, 0); score != 1000 || count != 1 {
		t.Fatalf("one neighbour at -60 dBm and 50 without signal: score %d, count %d, want 1000 and 1", score, count)
	}
}

// #1609: one network the scan gives no signal for must not decide the plan.
// The radio is alone on channel 1 except for that network; 6 and 11 carry
// loud, measured ones. The network stays in the neighbour list.
func TestChannelPlanIsNotDecidedByANeighbourWithoutSignal(t *testing.T) {
	cases := []struct {
		name   string
		signal string
	}{
		{"no signal line", ""},
		{"signal without a unit", "45/100"},
		{"signal of zero", "0.00 dBm"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			scan := iwScanBSS("02:00:00:00:00:01", 2412, c.signal, "ghost") // 1
			for i := 2; i <= 4; i++ {
				scan += iwScanBSS("02:00:00:00:00:0"+strconv.Itoa(i), 2437, "-45.00 dBm", "loud-6") // 6
			}
			for i := 5; i <= 8; i++ {
				scan += iwScanBSS("02:00:00:00:00:0"+strconv.Itoa(i), 2462, "-40.00 dBm", "loud-11") // 11
			}
			neighbors, ok := parseScanNeighbors(scan)
			if !ok || len(neighbors) != 8 {
				t.Fatalf("scan parsed into %d neighbours, want 8 (the one without signal included)", len(neighbors))
			}
			if neighbors[0].SSID != "ghost" || neighbors[0].Channel != 1 || neighbors[0].Signal != 0 {
				t.Fatalf("neighbour without signal = %+v", neighbors[0])
			}
			plan := buildChannelPlan(WifiChanRadio{Radio: "radio0", Band: "2g", Channel: 1, Width: 20, Htmode: "HE20", Neighbors: neighbors, ScanComplete: true})
			if got := planBlock(t, plan, 1); got.Score != 0 || got.Neighbors != 0 {
				t.Errorf("channel 1 scores %d with %d neighbours counted, want 0 and 0", got.Score, got.Neighbors)
			}
			if plan.Recommended != 1 || plan.Reason != "current_ok" {
				t.Fatalf("recommended %d (%s, confidence %s), want to stay on 1", plan.Recommended, plan.Reason, plan.Confidence)
			}
		})
	}
}

// Every width of 5 GHz only lists blocks a radio can use: no 68-96, no
// 132-160 at 160 MHz, and 165 present at every width (#1671).
func TestBandBlocks5OnlyListsUsableBlocks(t *testing.T) {
	cases := map[int][]int{
		20:  {36, 40, 44, 48, 52, 56, 60, 64, 100, 104, 108, 112, 116, 120, 124, 128, 132, 136, 140, 144, 149, 153, 157, 161, 165},
		40:  {36, 44, 52, 60, 100, 108, 116, 124, 132, 140, 149, 157, 165},
		80:  {36, 52, 100, 116, 132, 149, 165},
		160: {36, 100, 165},
	}
	for width, want := range cases {
		blocks := bandBlocks("5g", width)
		got := make([]int, 0, len(blocks))
		for _, b := range blocks {
			got = append(got, b.Channel)
		}
		if len(got) != len(want) {
			t.Fatalf("width %d: blocks = %v, want %v", width, got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("width %d: blocks = %v, want %v", width, got, want)
			}
		}
	}
}

// Channel 165 is UNII-3, not DFS, and must have its own block at every
// width: before it had none above 20 MHz, its score read 0 and the verdict
// said DFS (#1671).
func TestChannelPlanHasBlockFor165AtEveryWidth(t *testing.T) {
	for _, width := range []int{40, 80} {
		radio := WifiChanRadio{Radio: "radio1", Band: "5g", Channel: 165, Width: width, Htmode: fmt.Sprintf("HE%d", width), ScanComplete: true,
			Neighbors: []WifiChanNeighbor{{Freq: 5825, Channel: 165, Signal: -50}}}
		plan := buildChannelPlan(radio)
		block := planBlock(t, plan, 165)
		if block.DFS || block.Neighbors != 1 || block.Score == 0 {
			t.Errorf("width %d: block 165 = %+v, want non-DFS scored with the neighbour", width, block)
		}
		if plan.Reason == "avoid_dfs" {
			t.Errorf("width %d: reason = avoid_dfs for channel 165, which is not DFS", width)
		}
		if plan.Channel != 165 || plan.CurrentScore == 0 {
			t.Errorf("width %d: current score = %d, want the block score", width, plan.CurrentScore)
		}
	}
}

// 5 and 6 GHz share channel numbers; a scan from a multi-band wiphy carries
// both ranges, so a 6 GHz neighbour must not count against a 5 GHz block
// (#1671).
func TestChannelPlanScoresOnlyNeighboursOfItsBand(t *testing.T) {
	// 6 GHz channel 37 is 6135 MHz; 5 GHz block 36-48 also contains channel 37.
	radio := WifiChanRadio{Band: "5g", Channel: 36, Width: 80, ScanComplete: true,
		Neighbors: []WifiChanNeighbor{
			{Freq: 6135, Channel: 37, Signal: -40}, // 6 GHz
			{Freq: 5180, Channel: 36, Signal: -70}, // 5 GHz
		}}
	plan := buildChannelPlan(radio)
	block := planBlock(t, plan, 36)
	if block.Neighbors != 1 || block.Strongest != -70 {
		t.Fatalf("5 GHz block 36 counted %d neighbours (strongest %d), want only the 5 GHz one", block.Neighbors, block.Strongest)
	}

	six := WifiChanRadio{Band: "6g", Channel: 37, Width: 80, ScanComplete: true,
		Neighbors: []WifiChanNeighbor{
			{Freq: 5180, Channel: 36, Signal: -40}, // 5 GHz
			{Freq: 6135, Channel: 37, Signal: -70}, // 6 GHz
		}}
	plan6 := buildChannelPlan(six)
	block6 := planBlock(t, plan6, 33)
	if block6.Neighbors != 1 || block6.Strongest != -70 {
		t.Fatalf("6 GHz block 33 counted %d neighbours (strongest %d), want only the 6 GHz one", block6.Neighbors, block6.Strongest)
	}
}
