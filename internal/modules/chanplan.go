package modules

import (
	"math"
	"sort"
)

// Channel scoring, ported from NetPulse (server-go/internal/channelplan).
//
// The panel used to add "utilization + neighbours*12", which treats a
// neighbour at -85 dBm the same as one at -50: a router two floors away
// counted as much as the one on the other side of the wall. NetPulse already
// solved this, and its engine is what this file reproduces:
//
//   - every channel of the band is scored, not only the candidates, so the
//     page can show how congested the whole band is;
//   - neighbours weigh in the power domain, 10^((s+60)/10), where -50 counts
//     about 3000 times more than -85, and adjacent channels count a quarter;
//   - the recommendation is conservative: it only moves when the best block
//     is at least 30% quieter, because changing channel drops every client;
//   - a DFS current channel is left even without neighbours.
//
// NetGrip adds what NetPulse does not measure on the router: the real airtime
// utilization of the current channel (iw survey).

// ChannelScore is how one channel (2.4 GHz) or one block at its width
// (5/6 GHz) looks, plus whether it may be suggested.
type ChannelScore struct {
	Channel       int  `json:"channel"`
	Score         int  `json:"score"` // weighted neighbour load; lower is cleaner
	Neighbors     int  `json:"neighbors"`
	Strongest     int  `json:"strongest"` // dBm of the loudest neighbour counted
	DFS           bool `json:"dfs"`
	Recommendable bool `json:"recommendable"`
}

// blocks5g is the primary channel of every non-overlapping 5 GHz block at
// each width. A block has to sit inside a UNII segment (or the merged
// 160 MHz ranges 36-64 and 100-128); the gaps are not channels a radio can
// use (#1671). Channel 165 is a lone UNII-3 channel and is listed at every
// width so a radio on it always has a block to score.
var blocks5g = map[int][]int{
	20:  {36, 40, 44, 48, 52, 56, 60, 64, 100, 104, 108, 112, 116, 120, 124, 128, 132, 136, 140, 144, 149, 153, 157, 161, 165},
	40:  {36, 44, 52, 60, 100, 108, 116, 124, 132, 140, 149, 157, 165},
	80:  {36, 52, 100, 116, 132, 149, 165},
	160: {36, 100, 165},
}

// bandBlocks returns every scorable channel of the band at the given width.
// Ported from NetPulse bandBlocks, including the reasons for each rule.
func bandBlocks(band string, widthMhz int) []ChannelScore {
	mk := func(ch int, dfs bool) ChannelScore {
		return ChannelScore{Channel: ch, DFS: dfs, Recommendable: !dfs}
	}
	switch band {
	case "2g":
		// All 13 are scored, but only the non-overlapping 1/6/11 are ever
		// suggested: the rest inform of the real congestion without being
		// recommendable.
		out := make([]ChannelScore, 0, 13)
		for ch := 1; ch <= 13; ch++ {
			c := mk(ch, false)
			c.Recommendable = ch == 1 || ch == 6 || ch == 11
			out = append(out, c)
		}
		return out
	case "5g":
		width := widthMhz
		if width != 40 && width != 80 && width != 160 {
			width = 20
		}
		// Blocks are listed explicitly per width: a stride over the whole
		// range invented blocks in the gap 68-96 (not assigned to RLAN) and
		// a 132-160 block at 160 MHz that crosses it (#1671). Channel 165
		// is UNII-3 and valid on its own at every width, so it is listed
		// too: a radio on it had no block and was told it was DFS.
		blocks := blocks5g[width]
		out := make([]ChannelScore, 0, len(blocks))
		for _, ch := range blocks {
			dfs := dfsChannels[ch]
			c := mk(ch, dfs)
			// Only UNII-1 (36-48) and UNII-3 (149-161) are suggested: the
			// rest is ETSI DFS or not assigned. A radio can sit on 165 at
			// 40 or 80 MHz and it needs its block scored, but 165 is a lone
			// 20 MHz channel and must not become a target at wider widths.
			c.Recommendable = !dfs && (ch <= 48 || ch >= 149) && (ch != 165 || width == 20)
			out = append(out, c)
		}
		return out
	case "6g":
		n := widthMhz / 20
		if n < 1 {
			n = 1
		}
		stride := n * 4
		out := make([]ChannelScore, 0, 60)
		for ch := 1; ch <= 233; ch += stride {
			if ch+(n-1)*4 > 233 {
				break
			}
			c := mk(ch, false)
			// At 20 MHz only the PSC (5, 21, 37...) are suggested: they are
			// the ones a client scans to discover the network.
			c.Recommendable = n > 1 || isPSC6(ch)
			out = append(out, c)
		}
		return out
	default:
		return nil
	}
}

// isPSC6 reports whether a 6 GHz channel is a Preferred Scanning Channel
// (every fourth channel starting at 5).
func isPSC6(ch int) bool {
	return ch >= 5 && (ch-5)%16 == 0
}

// channelScoreDetailed weighs the neighbours of one channel. Ported from
// NetPulse: same channel is full weight in the power domain, a channel up to
// two away counts a quarter. Returns the score, how many neighbours counted
// and the loudest of them.
//
// span is blockSpanFor: a 40/80/160 MHz radio occupies every channel from
// channel to channel+span*4, so a neighbour whose primary channel is
// anywhere in that block is on the same channel, and "two away" is measured
// from the block (#1609). With span 0 (20 MHz and all of 2.4 GHz) the block
// is the channel itself.
func channelScoreDetailed(neighbors []WifiChanNeighbor, channel, span int) (score, count, strongest int) {
	total := 0.0
	strongest = math.MinInt
	last := channel + span*4
	for _, n := range neighbors {
		if n.Channel <= 0 {
			continue
		}
		// A scan with no "signal:" line, or one in "45/100" instead of dBm,
		// leaves Signal at 0, and 0 dBm would weigh a million neighbours at
		// -60 (#1609). Zero or above is not a measurement: the neighbour
		// stays in the list but is not scored.
		if n.Signal >= 0 {
			continue
		}
		diff := 0
		switch {
		case n.Channel < channel:
			diff = channel - n.Channel
		case n.Channel > last:
			diff = n.Channel - last
		}
		var weight float64
		switch {
		case diff == 0:
			weight = math.Pow(10, (n.Signal+60)/10)
		case diff <= 2:
			// Adjacent channel: about -6 dB, and it matters most on 2.4 GHz
			// where 20 MHz occupies five channel numbers.
			weight = math.Pow(10, (n.Signal+60)/10) / 4
		default:
			continue
		}
		total += weight
		count++
		if s := int(math.Round(n.Signal)); strongest == math.MinInt || s > strongest {
			strongest = s
		}
	}
	if count == 0 {
		// No neighbours is not "the loudest one is -infinity": 0 keeps JSON
		// sane and the UI shows a dash.
		strongest = 0
	}
	// x1000 keeps resolution when going to int.
	return int(math.Min(total*1000, maxChannelScore)), count, strongest
}

// maxChannelScore is one neighbour at -4 dBm, louder than any real one. An int
// has 32 bits on many routers, and up to five scores are added together.
const maxChannelScore = 400_000_000

// clearlyQuieter is the 30% rule. The products do not fit in 32 bits.
func clearlyQuieter(best, current int) bool {
	return int64(best)*100 <= int64(current)*70
}

// AddUtilization mixes the measured airtime of the current channel into the
// score. NetPulse does not measure it on the router; here it is the one real
// datum from the device, so the channel in use is scored with both signals.
func addUtilization(score int, utilization float64) int {
	if utilization <= 0 {
		return score
	}
	// Utilization is 0-100; the neighbour score for a single -50 dBm
	// neighbour is about 10^1 * 1000 = 10000. A fully busy channel adds as
	// much as a very loud neighbour, which is the right order of magnitude.
	return score + int(utilization*100)
}

// ChannelPlan is the scored plan of one radio.
type ChannelPlan struct {
	Radio   string `json:"radio"`
	Band    string `json:"band"`
	Channel int    `json:"channel"`
	Width   int    `json:"width"`
	Htmode  string `json:"htmode"`
	// Utilization of the current channel, from iw survey.
	Utilization float64 `json:"utilization"`
	// ScanError is why the last scan failed, empty when it worked. Without
	// it an empty band and a refused scan looked the same.
	ScanError string `json:"scan_error,omitempty"`
	// Scores for every channel/block of the band.
	Scores []ChannelScore `json:"scores"`
	// Recommendation: the channel to use. Equal to Channel when the current
	// one is fine. Zero when there is no data to compare.
	Recommended int `json:"recommended"`
	// CurrentScore and BestScore make the verdict legible ("now 4200, best
	// 1800"), the same way NetPulse shows them.
	CurrentScore int `json:"current_score"`
	BestScore    int `json:"best_score"`
	// Reason is the i18n key behind the recommendation, and Confidence says
	// how much to trust it, exactly as the previous engine did.
	Reason     string `json:"reason"`
	Confidence string `json:"confidence"`
}

// recommendFromScores is the decision, ported from NetPulse Recommend:
// conservative on purpose.
func recommendFromScores(scores []ChannelScore, current, width int, band string, utilization float64, scanComplete bool) (recommended int, reason, confidence string, bestScore int) {
	var (
		bestCh, best int
		currentScore = math.MaxInt
		// currentLoad is the neighbour load of the block in use, WITHOUT the
		// measured airtime: that is the number a candidate has to beat, and
		// it is copied, never recomputed by subtraction (#852).
		currentLoad          int
		currentRecommendable bool
		currentDFS           bool
	)
	best = math.MaxInt
	blockSpan := blockSpanFor(band, width)
	for _, b := range scores {
		score := b.Score
		// The block the radio is sitting on carries the measured airtime.
		if current >= b.Channel && current <= b.Channel+blockSpan*4 {
			score = addUtilization(score, utilization)
		}
		if current >= b.Channel && current <= b.Channel+blockSpan*4 {
			currentScore = score
			currentLoad = b.Score
			currentRecommendable = b.Recommendable
			currentDFS = b.DFS
		}
		if b.Recommendable && score < best {
			best = score
			bestCh = b.Channel
		}
	}
	// A 2.4 GHz channel that is not 1/6/11 (a 40 MHz block on 6 is numbered
	// 1) belongs to no block, so it is scored on its own. currentScore is
	// only MaxInt when there is nothing to score at all.
	if currentScore == math.MaxInt {
		currentScore = channelScoreFor(scores, current)
	}

	neighbors := 0
	for _, b := range scores {
		neighbors += b.Neighbors
	}

	// The measured airtime belongs to the channel in use: a new channel has
	// no history, not less noise, so the candidate is compared against the
	// neighbour load of the block in use and not against its score. The load
	// is read straight from the block (#852: subtracting the airtime from a
	// score that never contained it produced a negative load and froze the
	// verdict on 2.4 GHz).

	// A 2.4 GHz channel outside 1/6/11 is not represented as a block of its
	// own, so it is not a candidate to stay: it is scored directly and the
	// usual 30% rule decides.
	if currentScore == math.MaxInt {
		currentScore = channelScoreFor(scores, current)
		currentLoad = currentScore
		currentRecommendable = false
	}

	switch {
	case !channelInBand(band, current):
		return 0, "no_data", "low", best
	case !currentRecommendable && currentDFS && bestCh != 0 && bestCh != current:
		// Out of DFS even with no neighbours: radar kicks you out anyway.
		// Only a current block that really is DFS gets this reason: 165 at
		// 40 or 80 MHz has a block, is not DFS and must not read as radar
		// (#1671).
		return bestCh, "avoid_dfs", "high", best
	case bestCh != 0 && neighbors > 0 && best < currentLoad && clearlyQuieter(best, currentScore):
		// 30% quieter or it is not worth dropping every client. Compared
		// against the neighbour load, not the raw score: the airtime of the
		// channel in use is not something a new channel improves on, and a
		// strictly lower load does get through here (#850).
		return bestCh, "less_congested", "high", best
	case best >= currentLoad:
		// Same neighbour load: the rest of the current score is airtime of
		// the channel already in use, and a new channel has no history, not
		// less noise. Without this an idle 5 GHz radio would hop every time
		// it measures 2% busy and finds an empty block (#848). The best score
		// shown is the block's own load, not the score inflated by airtime,
		// which read as "now 3299, best 3299" on the deployed router (#855).
		return current, "current_ok", "high", currentLoad
	case !scanComplete:
		return current, "partial", "low", currentLoad
	default:
		return current, "current_ok", "high", currentLoad
	}
}

// blockSpanFor is how many 20 MHz channels a block covers above its first
// one. 2.4 GHz channels are single: a 40 MHz network on 6 is not block 6.
func blockSpanFor(band string, width int) int {
	if band == "2g" {
		return 0
	}
	span := width/20 - 1
	if span < 0 {
		span = 0
	}
	return span
}

// channelScoreFor scores a channel directly from the band's neighbour load,
// adding the measured utilization. Used when the channel is not the start of
// any block (2.4 GHz on 4-10) so the panel still shows a real number.
func channelScoreFor(scores []ChannelScore, channel int) int {
	total := 0
	for _, s := range scores {
		if s.Neighbors == 0 {
			continue
		}
		diff := s.Channel - channel
		if diff < 0 {
			diff = -diff
		}
		if diff <= 2 {
			total += s.Score
		}
	}
	return total
}

// channelInBand reports whether a channel number exists in the band: a
// Broadcom fallback reports hardware indexes (323, 195) that mean nothing.
func channelInBand(band string, ch int) bool {
	switch band {
	case "2g":
		return ch >= 1 && ch <= 14
	case "5g":
		return ch >= 32 && ch <= 177
	case "6g":
		return ch >= 1 && ch <= 233
	}
	return ch > 0
}

// sortScores orders by channel so the UI draws the band left to right.
func sortScores(scores []ChannelScore) {
	sort.Slice(scores, func(i, j int) bool { return scores[i].Channel < scores[j].Channel })
}
