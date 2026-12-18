package nnmj

import "testing"

func TestGreedyGivesAnAnswerAtOnce(t *testing.T) {
	h := NewHand()
	for _, x := range []string{"1m", "2m", "3m", "5p", "6p", "7s", "7s", "9s", "N", "E", "E", "3p", "4p", "8m"} {
		h.Tiles[x]++
	}
	h.Pending = "discard"
	if g := Greedy(h); g != "N" {
		t.Fatalf("discard: %s, want the lone honour N", g)
	}
	delete(h.Tiles, "N")
	if g := Greedy(h); g != "8m" && g != "9s" {
		t.Fatalf("discard without a lone honour: %s", g)
	}
	h.Pending, h.Offer = "claim", "E"
	if g := Greedy(h); g != "pong" {
		t.Fatalf("claim with the pair: %s", g)
	}
	h.Offer = "W"
	if g := Greedy(h); g != "pass" {
		t.Fatalf("claim without it: %s", g)
	}
	h.Pending = ""
	if g := Greedy(h); g != "" {
		t.Fatalf("nothing pending: %q", g)
	}
}
