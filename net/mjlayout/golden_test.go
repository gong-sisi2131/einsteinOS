package mjlayout

import (
	"bufio"
	"compress/gzip"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"testing"
)

func f6(x float64) string { return fmt.Sprintf("%.6f", x) }

// layoutLine: a layout as mjlean's Golden.lean prints it
func layoutLine(w, h float64, hand, melds int, mw, tb float64, mws []float64, acts []string) string {
	L := HandLayoutOf(w, h, hand, melds, mw, HandMaxCountDef, tb, mws)
	c := L.Canvas
	var slots, ms, bs, mwsS []string
	for _, s := range L.Slots {
		slots = append(slots, fmt.Sprintf("%d %s %s %s %s %s %s %v", s.Index, f6(s.Left), f6(s.Top), f6(s.Right), f6(s.Bottom), f6(s.CX), f6(s.CY), s.IsLastSeparate))
	}
	for _, m := range L.Melds {
		ms = append(ms, fmt.Sprintf("%d %s %s %s", m.Index, f6(m.Left), f6(m.Right), f6(m.Bottom)))
	}
	for _, b := range ButtonLayoutOf(w, h, acts, tb) {
		bs = append(bs, fmt.Sprintf("%s %s %s %s %s %s %s", b.Name, f6(b.CX), f6(b.CY), f6(b.Left), f6(b.Right), f6(b.Top), f6(b.Bottom)))
	}
	for _, x := range mws {
		mwsS = append(mwsS, f6(x))
	}
	return fmt.Sprintf("layout %s %s %d %d %s %s %s %s | %s %s %s %s %s %s %v | %s | %s | %s",
		f6(w), f6(h), hand, melds, f6(mw), f6(tb), strings.Join(mwsS, ","), strings.Join(acts, ","),
		f6(c.K), f6(c.DispW), f6(c.DispH), f6(L.Scale), f6(L.HandStartDX), f6(L.Overflow), L.CanOut,
		strings.Join(slots, ";"), strings.Join(ms, ";"), strings.Join(bs, ";"))
}

func names(vs []int) string {
	var s []string
	for _, v := range vs {
		s = append(s, NameOf(v))
	}
	return strings.Join(s, " ")
}

// Every layout and placement the Lean specification printed (mjlean's mjgolden) is the Go's, character
// for character.
func TestTheGoIsTheLeanSpecification(t *testing.T) {
	fh, err := os.Open("testdata/mjlean_golden.txt.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer fh.Close()
	gz, err := gzip.NewReader(fh)
	if err != nil {
		t.Fatal(err)
	}
	sc := bufio.NewScanner(gz)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	layouts, places, bad := 0, 0, 0
	for sc.Scan() {
		line := sc.Text()
		var got string
		switch {
		case strings.HasPrefix(line, "layout "):
			a := strings.Fields(strings.SplitN(line, " | ", 2)[0])
			// layout w h hand melds mw tb mws acts (mws, acts may be empty)
			num := func(s string) float64 { v, _ := strconv.ParseFloat(s, 64); return v }
			hand, _ := strconv.Atoi(a[3])
			melds, _ := strconv.Atoi(a[4])
			var mws []float64
			var acts []string
			rest := a[7:]
			if len(rest) == 2 {
				for _, p := range strings.Split(rest[0], ",") {
					mws = append(mws, num(p))
				}
				rest = rest[1:]
			}
			if len(rest) == 1 {
				acts = strings.Split(rest[0], ",")
			}
			got = layoutLine(num(a[1]), num(a[2]), hand, melds, num(a[5]), num(a[6]), mws, acts)
			layouts++
		case strings.HasPrefix(line, "place "):
			parts := strings.Split(line, " | ")
			hand := strings.Fields(strings.TrimPrefix(parts[0], "place "))
			dc := strings.Fields(parts[1])
			p := PositionOf(hand, dc[0], dc[1], nil)
			idx := "-"
			if p.Index > 0 {
				idx = strconv.Itoa(p.Index)
			}
			got = fmt.Sprintf("place %s | %s %s | %s | %s | %d", strings.Join(hand, " "), dc[0], dc[1], names(p.Order), idx, p.Melds)
			places++
		default:
			continue
		}
		if got != line {
			bad++
			if bad <= 3 {
				t.Errorf("Lean: %s\nGo:   %s", line, got)
			}
		}
	}
	if layouts < 1700 || places != 3000 || bad != 0 {
		t.Fatalf("%d layouts, %d placements, %d differing", layouts, places, bad)
	}
}

// mjlean's theorems (Sort.lean, Position.lean) as properties of the Go, over drawn hands
func TestTheLeanTheoremsHoldForTheGo(t *testing.T) {
	seed := uint64(20261218)
	next := func() int { seed = seed*6364136223846793005 + 1442695040888963407; return int(seed >> 33) }
	tiles := []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 0x11, 0x12, 0x13, 0x14, 0x15, 0x16, 0x17, 0x18, 0x19,
		0x21, 0x22, 0x23, 0x24, 0x25, 0x26, 0x27, 0x28, 0x29, 0x31, 0x32, 0x33, 0x34, 0x35, 0x36, 0x37}
	sorted := func(xs []int) []int { c := append([]int(nil), xs...); sort.Ints(c); return c }
	for n := 0; n < 20000; n++ {
		l := next() % 15
		h := make([]int, l)
		for i := range h {
			h[i] = tiles[next()%len(tiles)]
		}
		a := 0
		if l > 0 {
			a = next() % (l + 1)
		}
		o := SortDataByChair(h, a, nil, -1)
		// sortDataByChair_perm, _length
		if fmt.Sprint(sorted(o)) != fmt.Sprint(sorted(h)) {
			t.Fatalf("not a permutation: %v of %v", o, h)
		}
		// sortDataByChair_keepsLast
		if fmt.Sprint(o[l-a:]) != fmt.Sprint(h[l-a:]) {
			t.Fatalf("last %d not kept: %v of %v", a, o, h)
		}
		// sortBody_sorted
		if !sort.IntsAreSorted(o[:l-a]) {
			t.Fatalf("not sorted: %v", o[:l-a])
		}
		// orderOf_perm, orderOf_drawnLast
		if l > 0 {
			d := h[next()%l]
			ord := OrderOf(h, d)
			if fmt.Sprint(sorted(ord)) != fmt.Sprint(sorted(h)) {
				t.Fatalf("order not the hand: %v of %v", ord, h)
			}
			if l%3 == 2 && ord[l-1] != d {
				t.Fatalf("drawn %d not last: %v", d, ord)
			}
			// placeOf_sound, placeOf_first
			c := tiles[next()%len(tiles)]
			if i := PlaceOf(ord, c); i > 0 {
				if ord[i-1] != c {
					t.Fatalf("place %d of %d is %d", i, c, ord[i-1])
				}
				for j := 0; j < i-1; j++ {
					if ord[j] == c {
						t.Fatalf("an earlier %d at %d", c, j+1)
					}
				}
			}
		}
	}
}
