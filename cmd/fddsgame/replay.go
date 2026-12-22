package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"strings"

	"google.golang.org/adk/v2/net/fiddler"
	"google.golang.org/adk/v2/net/nnmj"
)

// Decision is one decision of a recorded game: the state line a conversation would have read when it
// came, and what the player did.
type Decision struct {
	Line   string
	Played string
}

// Replay follows a recorded game record by record and is each decision of the hand — the line made by
// line(), as a run's — with the move the player made after it (my_discard, my_claim).  The sample a
// conversation is given before a game is made by it, not written: a sample is the program's own lines.
func Replay(capture string, recs []any) []Decision {
	tb, h := nnmj.NewTable(), nnmj.NewHand()
	var out []Decision
	open, last, events := -1, "", 0
	for i, r := range recs {
		for _, e := range tb.Feed(r) {
			events++
			if open >= 0 && (e["ev"] == "my_discard" || e["ev"] == "my_claim") {
				out[open].Played = nnmj.Line(e)
				open = -1
			}
			h.Follow(e)
			key := fmt.Sprintf("%d/%d/%s", h.Deals, h.Seq, h.Pending)
			if h.Pending != "" && !h.Settled && key != last {
				out = append(out, Decision{Line: line(capture, i+1, events, h, "-")})
				open = len(out) - 1
			}
			last = key
		}
	}
	return out
}

// ReadTap is the records of a game socket file (fiddler_tap's).
func ReadTap(path string) ([]any, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	rd := fiddler.NewReader(bytes.NewReader(data))
	var recs []any
	for {
		rec, err := rd.Next()
		if err == io.EOF {
			return recs, nil
		}
		if err != nil {
			return nil, err
		}
		recs = append(recs, rec)
	}
}

// FormatReplay is the decisions as the text of a sample.
func FormatReplay(ds []Decision) string {
	var b strings.Builder
	for i, d := range ds {
		fmt.Fprintf(&b, "# decision %d of %d\n%s\nplayed: %s\n\n", i+1, len(ds), d.Line, d.Played)
	}
	return b.String()
}
