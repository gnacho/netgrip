package modules

import (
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
	// At 80 MHz a block is four 20 MHz channels: stride 16, so 36, 52, 68...,
	// which gives the non-overlapping blocks of the whole 5 GHz range.
	want := []int{36, 52, 68, 84, 100, 116, 132, 149}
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
	loudScore, _, loudStrongest := channelScoreDetailed(loud, 6)
	farScore, _, _ := channelScoreDetailed(far, 6)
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

	sSame, nSame, _ := channelScoreDetailed(same, 6)
	sAdj, nAdj, _ := channelScoreDetailed(adj, 6)
	sFar, nFar, _ := channelScoreDetailed(far, 6)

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
