package nnmj

import (
	"fmt"
	"sort"
	"strings"
)

// Hand follows this player's hand through a hand's events — the same steps the kernel's shadow
// decisions take (kernel/fdds_shadow.go fddsShadowTake) — and says the decision before the player,
// if one is: "discard" after this player's draw or claim, "claim" when a discard is offered to it.
type Hand struct {
	MySeat  int            // known from this player's first draw (its tile is not hidden); -1 before
	Tiles   map[string]int // the hand, by tile
	Seen    []string       // the discards on the table, "seat:tile", in order
	Pending string         // "discard", "claim" or ""
	Seq     int            // the event the pending decision follows
	Drawn   string         // the tile drawn, for a discard after a draw
	Offer   string         // the tile offered, for a claim
	Settled bool
	Deals   int    // the hands dealt so far in the capture: a decision is (Deals, Seq), seq starting at 1 each hand
	mine    string // the tile this player said it discards (my_discard), until its discard is seen
	claimed bool   // this player answered an offer (my_claim), until a meld is seen
}

func NewHand() *Hand { return &Hand{MySeat: -1, Tiles: map[string]int{}} }

// Follow takes one event.
func (h *Hand) Follow(e Event) {
	switch e["ev"] {
	case "deal":
		deals := h.Deals + 1
		*h = *NewHand()
		h.Deals = deals
		dealt := strs(e["hand"])
		for _, t := range dealt {
			h.Tiles[t]++
		}
		// the dealer is dealt 14 and plays first with no draw: a discard is pending, the 14th card
		// (dealt last, unsorted) the one drawn — 12/18 00:12:31 the hand 1m 7m 3s 3s 3s 7s 7s 7s 8s 8s 5p 8p 8p 4p
		if len(dealt) == 14 {
			h.Pending, h.Seq, h.Drawn, h.Offer = "discard", 0, dealt[13], ""
		}
	case "draw":
		t, _ := e["tile"].(string)
		if t == "?" || t == "" {
			h.Pending = ""
			return
		}
		h.MySeat = num(e["seat"])
		h.Tiles[t]++
		h.Pending, h.Seq, h.Drawn, h.Offer = "discard", num(e["seq"]), t, ""
	case "discard":
		t, _ := e["tile"].(string)
		// this player's seat from its own discard, when no draw has told it yet (the dealer's first):
		// the discard of the tile it said it discards — 12/18 00:12:46 the dealer's 8p went unseen as
		// its own and the hand kept a 15th card to the end
		if h.MySeat < 0 && h.mine != "" && t == h.mine {
			h.MySeat = num(e["seat"])
		}
		if num(e["seat"]) == h.MySeat {
			h.mine = ""
		}
		h.Seen = append(h.Seen, fmt.Sprintf("%d:%s", num(e["seat"]), t))
		if num(e["seat"]) == h.MySeat {
			h.Tiles[t]--
			if h.Tiles[t] <= 0 {
				delete(h.Tiles, t)
			}
		}
		h.Pending = ""
		if o, _ := e["offers"].([]any); len(o) > 0 {
			h.Pending, h.Seq, h.Drawn, h.Offer = "claim", num(e["seq"]), "", t
		}
	case "meld":
		h.Pending = ""
		if h.MySeat < 0 && h.claimed {
			h.MySeat = num(e["seat"])
		}
		h.claimed = false
		if num(e["seat"]) == h.MySeat {
			t, _ := e["tile"].(string)
			h.Tiles[t] -= 2
			if h.Tiles[t] <= 0 {
				delete(h.Tiles, t)
			}
			h.Pending, h.Seq, h.Drawn, h.Offer = "discard", num(e["seq"]), "", ""
		}
	case "my_discard":
		h.Pending = ""
		h.mine, _ = e["tile"].(string)
	case "my_claim":
		h.Pending = ""
		k, _ := e["kind"].(string)
		h.claimed = k == "pong"
	case "settle":
		h.Pending, h.Settled = "", true
	}
}

// Text is the hand, sorted, tiles apart.
func (h *Hand) Text() string {
	var t []string
	for k, n := range h.Tiles {
		for i := 0; i < n; i++ {
			t = append(t, k)
		}
	}
	sort.Strings(t)
	return strings.Join(t, " ")
}
