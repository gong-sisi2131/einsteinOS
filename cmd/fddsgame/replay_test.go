package main

import (
	"strings"
	"testing"
)

const tap1215 = "../../net/nnmj/testdata/1215_game.tap"

// Over 1215's game: the player's seven decisions — six discards and a pong — each with the move he
// made after it, and the line of each the one a run writes (the fields of State's).
func TestReplayOf1215IsTheSevenDecisionsWithTheirMoves(t *testing.T) {
	recs, err := ReadTap(tap1215)
	if err != nil {
		t.Fatal(err)
	}
	ds := Replay("1215_game", recs)
	if len(ds) != 7 {
		t.Fatalf("%d decisions, want 7", len(ds))
	}
	claims := 0
	for i, d := range ds {
		if !strings.HasPrefix(d.Line, "capture=1215_game segments=") || !strings.Contains(d.Line, " hand=[") || !strings.Contains(d.Line, " greedy=") {
			t.Fatalf("decision %d is not a state line: %s", i+1, d.Line)
		}
		switch {
		case strings.Contains(d.Line, "pending=discard"):
			if !strings.Contains(d.Played, "我出 ") {
				t.Fatalf("decision %d (a discard) played %q", i+1, d.Played)
			}
		case strings.Contains(d.Line, "pending=claim"):
			claims++
			if !strings.Contains(d.Played, "我选 ") {
				t.Fatalf("decision %d (a claim) played %q", i+1, d.Played)
			}
		default:
			t.Fatalf("decision %d pends nothing: %s", i+1, d.Line)
		}
	}
	if claims != 1 {
		t.Fatalf("%d claims, want 1", claims)
	}
	// the first is the discard of 8s drawn, with the hand of fourteen the player played 5p from
	if !strings.Contains(ds[0].Line, "drawn=8s") || !strings.Contains(ds[0].Played, "我出 5p") {
		t.Fatalf("the first: %s / %s", ds[0].Line, ds[0].Played)
	}
	if got := strings.Count(FormatReplay(ds), "# decision "); got != 7 {
		t.Fatalf("the text has %d decisions", got)
	}
}
