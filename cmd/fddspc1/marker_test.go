package main

import (
	"testing"

	"google.golang.org/adk/v2/net/fddsanswers"
	"google.golang.org/adk/v2/net/mjlayout"
)

// A discard is marked on its card's slot, a pong on 碰 and a pass on 过, as net/mjlayout places them.
func TestTheMarkerIsOnTheAdvisedAction(t *testing.T) {
	hand := []string{"1m", "6m", "9m", "9s", "1p", "2p", "5p", "9p", "E", "W", "C", "F", "P", "8s"}
	x, y, r, ok := target(fddsanswers.Answer{Kind: "discard", Choice: "9s", Drawn: "8s", Hand: hand}, "1726x971+85")
	p := mjlayout.PositionOf(hand, "8s", "9s", &mjlayout.Canvas3{W: 1726, H: 971, Titlebar: 85})
	if !ok || p.Index != 4 || x != p.Slot.CX || y != p.Slot.CY || r != (p.Slot.Right-p.Slot.Left)/2 {
		t.Fatalf("discard 9s: %.1f %.1f r=%.1f %v, the 4th slot at %.1f %.1f", x, y, r, ok, p.Slot.CX, p.Slot.CY)
	}
	bs := mjlayout.ButtonLayoutOf(1726, 971, []string{"guo", "peng"}, 85)
	for _, c := range []struct{ choice, button string }{{"pong", "peng"}, {"pass", "guo"}} {
		x, y, _, ok := target(fddsanswers.Answer{Kind: "claim", Choice: c.choice}, "1726x971+85")
		var b mjlayout.Button
		for _, bb := range bs {
			if bb.Name == c.button {
				b = bb
			}
		}
		if !ok || x != b.CX || y != b.CY {
			t.Fatalf("%s: %.1f %.1f, want %s at %.1f %.1f", c.choice, x, y, c.button, b.CX, b.CY)
		}
	}
	if _, _, _, ok := target(fddsanswers.Answer{Kind: "discard", Choice: "3m", Hand: hand}, "1726x971+85"); ok {
		t.Fatalf("a card not held marked")
	}
	if _, _, _, ok := target(fddsanswers.Answer{Kind: "discard", Choice: "9s", Hand: hand}, ""); ok {
		t.Fatalf("marked with no canvas")
	}
}
