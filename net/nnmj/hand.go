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
	Deals   int // the hands dealt so far in the capture: a decision is (Deals, Seq), seq starting at 1 each hand
	// Played is this player's last action as the server took it — its discard's tile, its meld's kind,
	// or pass for an offer it let go — whatever was clicked; After, the others' actions since it, each
	// [seat, action] (draw, a discard's tile, a meld's kind): what the conversation reads its answer's
	// outcome by.  12/29 the person: 要知道自己出的是什么，以及出了这个别人怎么应对的.
	Played string
	After  []Act
	Acts   int // this player's actions so far in the hand: one more each time Played is set
	// Result: this player's score change at the hand's settlement (its seat's delta), when Settled
	// and its seat known — the hand's outcome the answers are judged by, not whether the player
	// followed them (12/30: the person, 对照加上这一局的结果（结算里的输赢分数）)
	Result  int64
	Events  int    // events followed, as the state line's events=
	mine    string // the tile this player said it discards (my_discard), until its discard is seen
	claimed bool   // this player answered an offer (my_claim), until a meld is seen
}

// Act is one action of a seat: [seat, action] in the state line, as a game's trajectory writes it.
type Act struct {
	Seat int
	Do   string
}

func NewHand() *Hand { return &Hand{MySeat: -1, Tiles: map[string]int{}} }

// act notes an action: this player's is Played, the others' after it go to After; an offer to this
// player that the next action of another passes over was passed.
func (h *Hand) act(seat int, do string) {
	if h.MySeat < 0 {
		return
	}
	if seat == h.MySeat {
		h.Played, h.After = do, nil
		h.Acts++
		return
	}
	if h.Pending == "claim" {
		h.Played, h.After = "pass", nil
		h.Acts++
	}
	h.After = append(h.After, Act{seat, do})
}

// Follow takes one event.
func (h *Hand) Follow(e Event) {
	h.Events++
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
			h.act(num(e["seat"]), "draw")
			h.Pending = ""
			return
		}
		h.MySeat = num(e["seat"])
		if h.Pending == "claim" { // an offer to this player, and it draws: it let the offer go
			h.Played, h.After = "pass", nil
			h.Acts++
		}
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
		h.act(num(e["seat"]), t)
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
		if k, _ := e["kind"].(string); k != "" {
			h.act(num(e["seat"]), k)
		}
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
		if d, ok := e["delta"].([]any); ok && h.MySeat >= 0 && h.MySeat < len(d) {
			h.Result = int64(num(d[h.MySeat]))
		}
	}
}

// AfterText is After as a trajectory's history: [[seat,"action"],…], no space in it.
func (h *Hand) AfterText() string {
	var b strings.Builder
	b.WriteByte('[')
	for i, a := range h.After {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, "[%d,%q]", a.Seat, a.Do)
	}
	b.WriteByte(']')
	return b.String()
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

// StateLine is the hand as the decoder's state line — the line the conversation reads, from the
// decoder (cmd/fddsgame) or put in a message of the kernel's, one line either way: capture, segments
// and events read, the deal and seat, the decision pending and its seq, the tile drawn and offered,
// the hand, the last tiles seen, the player's last action and what followed it, the newest layer's
// place, and whether the hand is settled.  layer= is a hint beside the line, not an answer; no tile of
// a program's own is on it (12/29 10:15-10:18 a greedy= on the line was copied as each answer; the
// person, 12/21: 本地程序不做决策).
func StateLine(capture string, segs, events int, h *Hand, layer string) string {
	seen := h.Seen
	if len(seen) > 8 {
		seen = seen[len(seen)-8:]
	}
	pending := h.Pending
	if pending == "" {
		pending = "none"
	}
	return fmt.Sprintf("capture=%s segments=%d events=%d deal=%d seat=%d pending=%s seq=%d drawn=%s offer=%s hand=[%s] seen=[%s] played=%s after=%s layer=%s settled=%v",
		capture, segs, events, h.Deals, h.MySeat, pending, h.Seq, orDash(h.Drawn), orDash(h.Offer), h.Text(), strings.Join(seen, " "), orDash(h.Played), h.AfterText(), orDash(layer), h.Settled)
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// HandSave is a hand set down beside its table (TableSave), its own fields and the two it keeps for
// itself (the tile this player said it discards, an offer it answered).
type HandSave struct {
	Hand
	Mine    string
	Claimed bool
}

// Save sets the hand down.
func (h *Hand) Save() HandSave {
	c := *h
	c.Tiles = map[string]int{}
	for k, v := range h.Tiles {
		c.Tiles[k] = v
	}
	c.Seen = append([]string(nil), h.Seen...)
	c.After = append([]Act(nil), h.After...)
	return HandSave{Hand: c, Mine: h.mine, Claimed: h.claimed}
}

// RestoreHand takes a hand up again as it was set down.
func RestoreHand(s HandSave) *Hand {
	h := s.Hand
	if h.Tiles == nil {
		h.Tiles = map[string]int{}
	}
	h.mine, h.claimed = s.Mine, s.Claimed
	return &h
}
