package mjlayout

import (
	"sort"
	"strconv"
)

// mjlean MjLayout/Sort.lean and Position.lean

var honors = map[string]int{"E": 0x31, "S": 0x32, "W": 0x33, "N": 0x34, "C": 0x35, "F": 0x36, "P": 0x37}

// CardValue (mjlean cardValue): 1m-9m 0x01-09 万, 1s-9s 0x11-19 条, 1p-9p 0x21-29 筒, E..P 0x31-37
func CardValue(t string) (int, bool) {
	if v, ok := honors[t]; ok {
		return v, true
	}
	if len(t) != 2 || t[0] < '1' || t[0] > '9' {
		return 0, false
	}
	n := int(t[0] - '0')
	switch t[1] {
	case 'm':
		return n, true
	case 's':
		return 0x10 + n, true
	case 'p':
		return 0x20 + n, true
	}
	return 0, false
}

// NameOf (mjlean nameOf)
func NameOf(v int) string {
	for k, h := range honors {
		if h == v {
			return k
		}
	}
	s := "p"
	if v < 0x10 {
		s = "m"
	} else if v < 0x20 {
		s = "s"
	}
	return strconv.Itoa(v%16) + s
}

// DingQueOf (mjlean dingQueOf): 0 万, 1 条, 2 筒; -1 for 字
func DingQueOf(v int) int {
	switch {
	case v >= 0x01 && v <= 0x09:
		return 0
	case v >= 0x11 && v <= 0x19:
		return 1
	case v >= 0x21 && v <= 0x29:
		return 2
	}
	return -1
}

// Classify (mjlean classify): the stable partition, the cards p holds for first
func Classify(t []int, p func(int) bool) []int {
	out := make([]int, 0, len(t))
	for _, x := range t {
		if p(x) {
			out = append(out, x)
		}
	}
	for _, x := range t {
		if !p(x) {
			out = append(out, x)
		}
	}
	return out
}

// SortBody (mjlean sortBody): by value, laizi first, the ding que suit last (dingQue -1: none)
func SortBody(t []int, laizis []int, dingQue int) []int {
	b := append([]int(nil), t...)
	sort.SliceStable(b, func(i, j int) bool { return b[i] < b[j] })
	if len(laizis) > 0 {
		b = Classify(b, func(x int) bool {
			for _, l := range laizis {
				if l == x {
					return true
				}
			}
			return false
		})
	}
	if dingQue >= 0 {
		b = Classify(b, func(x int) bool { return DingQueOf(x) != dingQue })
	}
	return b
}

// SortDataByChair (mjlean sortDataByChair): the last notSortLast cards kept last and unsorted
func SortDataByChair(t []int, notSortLast int, laizis []int, dingQue int) []int {
	k := len(t) - notSortLast
	if k < 0 {
		k = 0
	}
	return append(SortBody(t[:k], laizis, dingQue), t[k:]...)
}

// OrderOf (mjlean orderOf): the drawn card last when the hand can play and holds it (drawn -1: none)
func OrderOf(vals []int, drawn int) []int {
	if drawn >= 0 && len(vals)%3 == 2 {
		for i, v := range vals {
			if v == drawn {
				rest := append(append([]int(nil), vals[:i]...), vals[i+1:]...)
				return SortDataByChair(append(rest, drawn), 1, nil, -1)
			}
		}
	}
	return SortDataByChair(vals, 0, nil, -1)
}

// PlaceOf (mjlean placeOf): the 1-based place of the first card c from the left; 0 when none
func PlaceOf(order []int, c int) int {
	for i, v := range order {
		if v == c {
			return i + 1
		}
	}
	return 0
}

// MeldsOf (mjlean meldsOf)
func MeldsOf(n int) int {
	if n%3 == 2 {
		return (14 - min(n, 14)) / 3
	}
	return (13 - min(n, 13)) / 3
}

// Position (mjlean Position): Index 0 when the card is not held; Slot nil without a canvas
type Position struct {
	Order []int
	Index int
	Melds int
	Slot  *Slot
}

// Canvas3 is a canvas as the game window has it: width, height, titlebar
type Canvas3 struct{ W, H, Titlebar float64 }

// PositionOf (mjlean positionOf): hand the cards held (the drawn one among them), drawn the one drawn
// or "-", choice the card to play; canvas nil for the place alone
func PositionOf(hand []string, drawn, choice string, canvas *Canvas3) Position {
	var vals []int
	for _, t := range hand {
		if v, ok := CardValue(t); ok {
			vals = append(vals, v)
		}
	}
	d := -1
	if v, ok := CardValue(drawn); ok {
		d = v
	}
	p := Position{Order: OrderOf(vals, d), Melds: MeldsOf(len(vals))}
	if c, ok := CardValue(choice); ok {
		p.Index = PlaceOf(p.Order, c)
	}
	if canvas != nil && p.Index > 0 {
		L := HandLayoutOf(canvas.W, canvas.H, len(vals), p.Melds, MeldWidthGuess, HandMaxCountDef, canvas.Titlebar, nil)
		if p.Index-1 < len(L.Slots) {
			s := L.Slots[p.Index-1]
			p.Slot = &s
		}
	}
	return p
}
