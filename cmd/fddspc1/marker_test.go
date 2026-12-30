package main

import (
	"time"
	"encoding/json"
	"strings"
	"testing"

	"google.golang.org/adk/v2/net/fddsanswers"
	"google.golang.org/adk/v2/net/mjlayout"
)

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

// locate says what target says, and what it was computed from
func TestLocateIsTargetWithItsInputs(t *testing.T) {
	hand := []string{"1m", "6m", "9m", "9s", "1p", "2p", "5p", "9p", "E", "W", "C", "F", "P", "8s"}
	a := fddsanswers.Answer{Kind: "discard", Choice: "9s", Drawn: "8s", Hand: hand}
	x, y, r, ok := target(a, "1726x971+85")
	l, ok2 := locate(a, "1726x971+85")
	if !ok || !ok2 || l.X != x || l.Y != y || l.R != r {
		t.Fatalf("target %v %v %v %v, locate %+v", x, y, r, ok, l)
	}
	if l.Name != "slot" || l.Index < 1 || l.Index > len(hand) || l.CanvasW != 1726 || l.CanvasH != 971 || l.Bar != 85 {
		t.Errorf("inputs not kept: %+v", l)
	}
	if !(l.Left < l.X && l.X < l.Right && l.Top < l.Y && l.Y < l.Bottom) {
		t.Errorf("the centre is not inside the slot: %+v", l)
	}
	if _, ok := locate(a, ""); ok {
		t.Error("placed on no canvas")
	}
	c, ok := locate(fddsanswers.Answer{Kind: "claim", Choice: "pong"}, "1726x971+85")
	if !ok || c.Name != "peng" || c.Right <= c.Left {
		t.Errorf("the pong button: %+v %v", c, ok)
	}
}

// a -jsonl line carries the inputs and the result
func TestPlaceRecordIsOneReadableLine(t *testing.T) {
	hand := []string{"1m", "6m", "9m", "9s", "1p", "2p", "5p", "9p", "E", "W", "C", "F", "P", "8s"}
	a := fddsanswers.Answer{Seq: "17", Kind: "discard", Choice: "9s", Drawn: "8s", Hand: hand}
	l, _ := locate(a, "1726x971+85")
	b, err := json.Marshal(placeRecord{T: "20:46:47.000", Seq: a.Seq, Kind: a.Kind, Choice: a.Choice, Hand: hand, Canvas: "1726x971+85", Titlebar: 85,
		Client: clientRec{W: 1726, H: 1056, OX: 100, OY: 50, Found: true}, Located: true, Loc: &l, Screen2: [3]int{100 + int(l.X), 50 + int(l.Y), int(l.R)}})
	if err != nil || strings.Contains(string(b), "\n") {
		t.Fatal(err, string(b))
	}
	var back map[string]any
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"canvas", "client", "loc", "disc_screen", "hand", "virtual_screen"} {
		if _, ok := back[k]; !ok {
			t.Errorf("no %q in %s", k, b)
		}
	}
}

// An answer from the feed is marked once: the same answer read from the answers branch after it is
// not marked again; another choice for the same commit is.
func TestAnAnswerIsMarkedOnceFromTheFeedOrTheBranch(t *testing.T) {
	once := newOnce()
	a := fddsanswers.Answer{Sha: "4b1c663", Choice: "4m"}
	if !once(a) || once(a) || !once(fddsanswers.Answer{Sha: "4b1c663", Choice: "F"}) {
		t.Fatalf("once")
	}
}

// -tunnel forwards the port the feed's URL names, from the host to here, ssh exiting when the port
// cannot be forwarded.
func TestTheTunnelForwardsTheFeedsPort(t *testing.T) {
	a, err := tunnelArgs("tokyo", "http://127.0.0.1:8867/answers")
	if err != nil || strings.Join(a, " ") != "-N -o ExitOnForwardFailure=yes -o ServerAliveInterval=15 -o ServerAliveCountMax=2 -L 8867:127.0.0.1:8867 tokyo" {
		t.Fatalf("%v %q", err, a)
	}
	if a, _ := tunnelArgs("tokyo", "http://127.0.0.1:9001/answers"); !strings.Contains(strings.Join(a, " "), "-L 9001:127.0.0.1:9001") {
		t.Fatalf("another port: %q", a)
	}
}

// The segments go to the feed's address, /segments for /answers.
func TestTheSegmentsGoWhereTheFeedIs(t *testing.T) {
	if u := segmentsURL("http://127.0.0.1:8867/answers"); u != "http://127.0.0.1:8867/segments" {
		t.Fatalf("%s", u)
	}
}

// The plan's answer sent at PC1's segment, before its commit, and the same answer read with its
// commit later are one decision: marked once.
func TestAnAnswerAtPC1sSegmentAndWithItsCommitAreMarkedOnce(t *testing.T) {
	once := newOnce()
	early := fddsanswers.Answer{Sha: "pc1:fiddler-x:120", Choice: "9m", Seq: "3.41", Kind: "discard"}
	later := fddsanswers.Answer{Sha: "226d36e382d9a1de5624ab9cdde792270c146590", Choice: "9m", Seq: "3.41", Kind: "discard"}
	if !once(early) || once(later) || !once(fddsanswers.Answer{Sha: later.Sha, Choice: "E", Seq: "3.41", Kind: "discard"}) {
		t.Fatalf("once by the decision")
	}
}

// A disc going up closes the one before it: one disc on the screen.
func TestADiscUpClosesTheOneBefore(t *testing.T) {
	var d oneDisc
	closed := []string{}
	d.up(func() { closed = append(closed, "plan 4m") })
	d.up(func() { closed = append(closed, "conversation 1p") })
	if strings.Join(closed, ",") != "plan 4m" {
		t.Fatalf("closed: %v", closed)
	}
	d.up(func() {})
	if strings.Join(closed, ",") != "plan 4m,conversation 1p" {
		t.Fatalf("closed: %v", closed)
	}
}

// Only the kernel's answers are marked: a conversation's own push, or one with no by: line, is not.
func TestOnlyTheKernelsAnswersAreMarked(t *testing.T) {
	if !shownOnPC1(fddsanswers.Answer{By: "kernel"}) || shownOnPC1(fddsanswers.Answer{By: "conversation"}) || shownOnPC1(fddsanswers.Answer{}) {
		t.Fatalf("shown")
	}
}

// A disc stays up by default past the game's timeout, the next disc replacing it before.
func TestADiscStaysUpPastTheGamesTimeout(t *testing.T) {
	if defaultMarker < 13*time.Second {
		t.Fatalf("the disc's default %s, shorter than the game's timeout", defaultMarker)
	}
}
