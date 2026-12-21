package nnmj

import "strconv"

// Greedy is a hint for the decision pending, made at once, for a conversation to read in its state
// line and decide from within its deadline ("10 秒内给出个贪心时间内最优解": the greedy is the best
// found in the time, the conversation's — each better choice it finds replaces the one before until
// the deadline, as DDS keeps the newest sample).  It is not an answer and nothing pushes it: 12/21
// nine answers PC1 showed were this function's tile and no conversation's, and a rule of the
// hand's neighbours that picks the last of three honours by their letters (W over E, F and P) is
// worse than a tile drawn at random.  For a claim, pong when the hand holds the pair; for a
// discard, the tile with the fewest tiles of the hand beside it — the same tile three, a
// neighbour two, one apart one — honours before terminals before the middle on a tie.  "" when
// nothing is pending.
func Greedy(h *Hand) string {
	switch h.Pending {
	case "claim":
		if h.Tiles[h.Offer] >= 2 {
			return "pong"
		}
		return "pass"
	case "discard":
		best, bestScore, bestRank := "", 1<<30, 1<<30
		for t, n := range h.Tiles {
			if n <= 0 {
				continue
			}
			score := (n - 1) * 3
			rank, s := tileRank(t)
			if s != "" {
				for d, w := range map[int]int{-2: 1, -1: 2, 1: 2, 2: 1} {
					if r := rank + d; r >= 1 && r <= 9 {
						score += h.Tiles[strconv.Itoa(r)+s] * w
					}
				}
			}
			order := 2 // the middle
			if s == "" {
				order = 0
			} else if rank == 1 || rank == 9 {
				order = 1
			}
			if score < bestScore || score == bestScore && (order < bestRank || order == bestRank && t > best) {
				best, bestScore, bestRank = t, score, order
			}
		}
		return best
	}
	return ""
}

// tileRank: "5m" -> 5, "m"; an honour -> 0, "".
func tileRank(t string) (int, string) {
	if len(t) == 2 && t[0] >= '1' && t[0] <= '9' {
		return int(t[0] - '0'), t[1:]
	}
	return 0, ""
}
