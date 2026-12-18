package nnmj

import (
	"strings"
	"testing"
)

// The dealer (12/18 00:12:31, seat 3): dealt 14, a discard pending at once with the 14th card the one
// drawn; its own discard of 8p tells its seat, and the 8p leaves the hand — 13 cards, then 14 at its
// draw, never 15.
func TestTheDealerIsFollowed(t *testing.T) {
	h := NewHand()
	h.Follow(Event{"ev": "deal", "hand": []any{"1m", "7m", "3s", "3s", "3s", "7s", "7s", "7s", "8s", "8s", "5p", "8p", "8p", "4p"}})
	if h.Pending != "discard" || h.Drawn != "4p" || h.Deals != 1 || len(strings.Fields(h.Text())) != 14 {
		t.Fatalf("after the deal: pending %q drawn %q deals %d hand %s", h.Pending, h.Drawn, h.Deals, h.Text())
	}
	h.Follow(Event{"ev": "my_discard", "seq": 0, "tile": "8p"})
	h.Follow(Event{"ev": "discard", "seq": 2, "seat": 3, "tile": "8p"})
	if h.MySeat != 3 || len(strings.Fields(h.Text())) != 13 {
		t.Fatalf("after its discard: seat %d hand %s", h.MySeat, h.Text())
	}
	h.Follow(Event{"ev": "draw", "seq": 3, "seat": 0, "tile": "?"})
	h.Follow(Event{"ev": "discard", "seq": 4, "seat": 0, "tile": "F"})
	h.Follow(Event{"ev": "draw", "seq": 9, "seat": 3, "tile": "C"})
	if h.Pending != "discard" || h.Drawn != "C" || len(strings.Fields(h.Text())) != 14 {
		t.Fatalf("at its draw: pending %q drawn %q hand %s", h.Pending, h.Drawn, h.Text())
	}
	// a second hand in the capture: its number counts on
	h.Follow(Event{"ev": "deal", "hand": []any{"1m", "2m", "3m", "4m", "5m", "6m", "7m", "8m", "9m", "1s", "2s", "3s", "4s"}})
	if h.Deals != 2 || h.Pending != "" || h.MySeat != -1 {
		t.Fatalf("the next deal: deals %d pending %q seat %d", h.Deals, h.Pending, h.MySeat)
	}
}

// A seat learned from this player's pong when it has neither drawn nor discarded yet.
func TestTheSeatFromAPong(t *testing.T) {
	h := NewHand()
	h.Follow(Event{"ev": "deal", "hand": []any{"5s", "5s", "1m", "2m", "3m", "4m", "5m", "6m", "7m", "8m", "9m", "1p", "2p"}})
	h.Follow(Event{"ev": "discard", "seq": 2, "seat": 2, "tile": "5s", "offers": []any{Event{"kind": "pong"}}})
	h.Follow(Event{"ev": "my_claim", "seq": 2, "kind": "pong"})
	h.Follow(Event{"ev": "meld", "seq": 3, "seat": 1, "tile": "5s"})
	if h.MySeat != 1 || h.Pending != "discard" || len(strings.Fields(h.Text())) != 11 {
		t.Fatalf("after its pong: seat %d pending %q hand %s", h.MySeat, h.Pending, h.Text())
	}
}
