package nnmj

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"strings"
	"testing"

	"google.golang.org/adk/v2/net/fiddler"
)

// Through 1215's hand, every move the player made (my_discard, my_claim) comes after a decision
// Hand said was before it, of that kind; and the hand at the settlement is the settlement's.
func TestHandSaysEachDecisionThePlayerMade(t *testing.T) {
	data, err := os.ReadFile("testdata/1215_game.tap")
	if err != nil {
		t.Fatal(err)
	}
	tb, h := NewTable(), NewHand()
	rd := fiddler.NewReader(bytes.NewReader(data))
	moves, matched := 0, 0
	var last Event
	for {
		rec, err := rd.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range tb.Feed(rec) {
			switch e["ev"] {
			case "my_discard":
				moves++
				if h.Pending == "discard" {
					matched++
				}
			case "my_claim":
				moves++
				if h.Pending == "claim" {
					matched++
				}
			}
			if e["ev"] == "settle" {
				last = e
			}
			h.Follow(e)
		}
	}
	if moves == 0 || matched != moves {
		t.Fatalf("%d of the player's %d moves came after the decision Hand said", matched, moves)
	}
	if last == nil || !h.Settled || h.MySeat < 0 {
		t.Fatalf("settled=%v seat=%d", h.Settled, h.MySeat)
	}
}

// A hand followed to its settlement has this player's score change — its seat's delta.
func TestAHandHasItsResultAtTheSettlement(t *testing.T) {
	evs, _ := decodeAll(t, readTap(t))
	h := NewHand()
	var settle Event
	for _, e := range evs {
		h.Follow(e)
		if e["ev"] == "settle" {
			settle = e
		}
	}
	d, _ := settle["delta"].([]any)
	if !h.Settled || h.MySeat < 0 || len(d) != 4 {
		t.Fatalf("settled %v seat %d delta %v", h.Settled, h.MySeat, d)
	}
	if want := int64(num(d[h.MySeat])); h.Result != want {
		t.Fatalf("result %d, the seat's delta %d", h.Result, want)
	}
	t.Logf("seat %d result %+d of %v", h.MySeat, h.Result, d)
}

// The state line of a hand followed to a decision has its fields as the decoder prints them.
func TestAHandsStateLine(t *testing.T) {
	evs, _ := decodeAll(t, readTap(t))
	h := NewHand()
	for _, e := range evs {
		h.Follow(e)
		if h.Pending == "discard" {
			break
		}
	}
	l := StateLine("1215_game", 9, 40, h, "")
	for _, want := range []string{"capture=1215_game segments=9 events=40 ", " pending=discard ", " hand=[" + h.Text() + "] ", " layer=- settled=false"} {
		if !strings.Contains(l, want) {
			t.Fatalf("%q not in %s", want, l)
		}
	}
}

// A table and hand followed part of the way, set down, carried as JSON and taken up again, then
// followed on, end where they end followed straight through: the same events after, the same hand.
func TestATableAndHandSetDownAndTakenUpGoOnAsIfNeverStopped(t *testing.T) {
	recs := readTap(t)
	tbAll, hAll := NewTable(), NewHand()
	var after []Event
	cut := -1
	for i, r := range recs {
		for _, e := range tbAll.Feed(r) {
			hAll.Follow(e)
			if cut >= 0 {
				after = append(after, e)
			}
		}
		if cut < 0 && i >= len(recs)/2 {
			if _, ok := tbAll.Save(); ok {
				cut = i
			}
		}
	}
	if cut < 0 {
		t.Fatal("no point to set the table down")
	}
	tb, h := NewTable(), NewHand()
	for _, r := range recs[:cut+1] {
		for _, e := range tb.Feed(r) {
			h.Follow(e)
		}
	}
	ts, ok := tb.Save()
	if !ok {
		t.Fatal("not set down where it was before")
	}
	b, err := json.Marshal(struct {
		T TableSave
		H HandSave
	}{ts, h.Save()})
	if err != nil {
		t.Fatal(err)
	}
	var back struct {
		T TableSave
		H HandSave
	}
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	tb2, h2 := RestoreTable(back.T), RestoreHand(back.H)
	var got []Event
	for _, r := range recs[cut+1:] {
		for _, e := range tb2.Feed(r) {
			h2.Follow(e)
			got = append(got, e)
		}
	}
	gb, _ := json.Marshal(got)
	wb, _ := json.Marshal(after)
	if string(gb) != string(wb) || len(got) == 0 {
		t.Fatalf("the events after: %d, straight through %d", len(got), len(after))
	}
	if StateLine("c", 1, h2.Events, h2, "") != StateLine("c", 1, hAll.Events, hAll, "") {
		t.Fatalf("the hand:\n%s\n%s", StateLine("c", 1, h2.Events, h2, ""), StateLine("c", 1, hAll.Events, hAll, ""))
	}
}
