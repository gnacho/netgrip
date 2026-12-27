package modules

import "testing"

// Run with GOARCH=386 too: on 64 bits none of this overflows.
func TestChannelPlanWithStrongNeighbours(t *testing.T) {
	loud := func(channel, n int, signal float64) []WifiChanNeighbor {
		out := make([]WifiChanNeighbor, n)
		for i := range out {
			out[i] = WifiChanNeighbor{Channel: channel, Signal: signal}
		}
		return out
	}
	plan := func(neighbors []WifiChanNeighbor, current int) (int, string) {
		scores := bandBlocks("2g", 20)
		for i := range scores {
			scores[i].Score, scores[i].Neighbors, scores[i].Strongest = channelScoreDetailed(neighbors, scores[i].Channel, 0)
		}
		ch, reason, _, _ := recommendFromScores(scores, current, 20, "2g", 0, true)
		return ch, reason
	}
	for _, tc := range []struct {
		name      string
		neighbors []WifiChanNeighbor
		want      int
	}{
		// 40 neighbours in the same flat, all louder than -30 dBm.
		{"leaves a busy channel", append(loud(1, 40, -28), append(loud(6, 40, -28), loud(11, 1, -70)...)...), 11},
		{"does not move to an equal one", append(loud(1, 40, -28), append(loud(6, 39, -28), loud(11, 40, -28)...)...), 1},
		{"a reading that makes no sense", append(loud(1, 3, -1), loud(6, 3, -1)...), 11},
	} {
		if got, reason := plan(tc.neighbors, 1); got != tc.want {
			t.Errorf("%s: channel %d (%s), want %d", tc.name, got, reason, tc.want)
		}
	}
}

func TestChannelScoreStaysPositive(t *testing.T) {
	var all []WifiChanNeighbor
	for i := 0; i < 50; i++ {
		all = append(all, WifiChanNeighbor{Channel: 6, Signal: -0.5})
	}
	score, _, _ := channelScoreDetailed(all, 6, 0)
	if score != maxChannelScore {
		t.Errorf("score = %d, want the cap", score)
	}
	scores := bandBlocks("2g", 20)
	for i := range scores {
		scores[i].Score, scores[i].Neighbors = maxChannelScore, 1
	}
	if got := channelScoreFor(scores, 6); got <= 0 {
		t.Errorf("sum of the scores around a channel = %d", got)
	}
}
