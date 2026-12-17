package nnmj

import (
	"fmt"
	"sort"
)

func num(v any) int {
	switch x := v.(type) {
	case int:
		return x
	case int64:
		return int(x)
	case float64: // events read back from JSON
		return int(x)
	}
	return 0
}

func strs(v any) []string {
	var out []string
	for _, x := range v.([]any) {
		out = append(out, x.(string))
	}
	return out
}

// Check replays a hand from its events and holds it to the settlement: each seat's tile count,
// this player's tiles one by one, the sequence numbers without a gap, the claims against the
// settled melds, and the coins changing hands summing to nothing.  Empty means it agrees.
func Check(events []Event) []string {
	var deal, st Event
	for _, e := range events {
		switch e["ev"] {
		case "deal":
			if deal == nil {
				deal = e
			}
		case "settle":
			if st == nil {
				st = e
			}
		}
	}
	if deal == nil || st == nil {
		return []string{"no deal or no settlement"}
	}
	var fails []string
	dealer, mySeat := -1, -1
	for _, e := range events {
		if dealer < 0 && (e["ev"] == "draw" || e["ev"] == "discard") {
			dealer = num(e["seat"])
		}
		if mySeat < 0 && e["ev"] == "draw" && e["tile"] != "?" {
			mySeat = num(e["seat"])
		}
	}
	if dealer < 0 || mySeat < 0 {
		return []string{"no draw of this player's"}
	}
	size := []int{13, 13, 13, 13}
	size[dealer] = 14
	mine := map[string]int{}
	for _, t := range strs(deal["hand"]) {
		mine[t]++
	}
	seq, melds := -1, 0
	for _, e := range events {
		ev := e["ev"]
		if ev == "draw" || ev == "discard" || ev == "meld" {
			if seq >= 0 && num(e["seq"]) != seq+1 {
				fails = append(fails, fmt.Sprintf("seq %d after %d", num(e["seq"]), seq))
			}
			seq = num(e["seq"])
		}
		s := num(e["seat"])
		switch ev {
		case "draw":
			size[s]++
			if s == mySeat {
				mine[e["tile"].(string)]++
			}
		case "discard":
			size[s]--
			if s == mySeat {
				mine[e["tile"].(string)]--
			}
		case "meld":
			size[s] -= 2
			melds++
			if s == mySeat {
				mine[e["tile"].(string)] -= 2
			}
		}
	}
	hands := st["hands"].([]any)
	delta := st["delta"].([]any)
	sum := 0
	for s := 0; s < 4; s++ {
		h := strs(hands[s])
		want := size[s]
		if num(delta[s]) > 0 && len(h) == size[s]+1 {
			want++ // the winner's hand holds the winning tile
		}
		if len(h) != want {
			fails = append(fails, fmt.Sprintf("seat %d: %d tiles settled, %d replayed", s, len(h), size[s]))
		}
		sum += num(delta[s])
	}
	var mh []string
	for t, c := range mine {
		for i := 0; i < c; i++ {
			mh = append(mh, t)
		}
	}
	got := strs(hands[mySeat])
	sort.Strings(mh)
	sort.Strings(got)
	if fmt.Sprint(mh) != fmt.Sprint(got) {
		fails = append(fails, fmt.Sprintf("my hand replayed %v, settled %v", mh, got))
	}
	if sum != 0 {
		fails = append(fails, fmt.Sprintf("coins do not sum to 0: %v", delta))
	}
	settled := 0
	for _, m := range st["melds"].([]any) {
		settled += len(m.([]any))
	}
	if settled != melds {
		fails = append(fails, fmt.Sprintf("%d melds settled, %d claims made", settled, melds))
	}
	return fails
}
