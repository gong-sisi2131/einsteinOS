package nnmj

import (
	"bytes"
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
