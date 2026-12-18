package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"google.golang.org/adk/v2/net/fiddler"
	"google.golang.org/adk/v2/net/nnmj"
)

// The follower, reading the segments as Fiddler seals them (every third already moved to sent/), gives
// each decision of the 1215 game once, in order, with the greedy answer the whole capture's hand gives.
func TestTheFollowerMarksEachDecisionAsItComes(t *testing.T) {
	src := t.TempDir()
	recs := tapRecordsFrom(t)
	n := writeSegs(t, src, recs, 1) // a frame a segment: the 5 Hz sealer is far quicker than any decision
	// what reading it all gives, decision by decision
	var want []string
	tb, h := nnmj.NewTable(), nnmj.NewHand()
	last := ""
	for _, r := range recs {
		for _, e := range tb.Feed(r) {
			h.Follow(e)
			if h.Pending != "" && !h.Settled {
				k := fmt.Sprintf("%d.%d %s", h.Deals, h.Seq, nnmj.Greedy(h))
				if k != last {
					want, last = append(want, k), k
				}
			}
		}
	}
	root := t.TempDir()
	dir := filepath.Join(root, "fiddler-20261218-160808")
	os.MkdirAll(filepath.Join(dir, "sent"), 0o755)
	f := newFollower(root)
	var got []string
	for i := 1; i <= n; i++ {
		name := fmt.Sprintf("seg%06d.saz", i)
		b, _ := os.ReadFile(filepath.Join(src, name))
		to := dir
		if i%3 == 0 {
			to = filepath.Join(dir, "sent") // the sender pushed it already
		}
		os.WriteFile(filepath.Join(to, name), b, 0o644)
		if a, ok := f.step(); ok {
			got = append(got, a.Seq+" "+a.Choice)
		}
	}
	if len(want) == 0 || strings.Join(got, ";") != strings.Join(want, ";") {
		t.Fatalf("marked:\n%v\nthe hand's decisions:\n%v", got, want)
	}
	if a, ok := f.step(); ok {
		t.Fatalf("marked again with nothing new: %+v", a)
	}
}

func tapRecordsFrom(t *testing.T) []any {
	fh, err := os.Open("../../net/nnmj/testdata/1215_game.tap")
	if err != nil {
		t.Fatal(err)
	}
	defer fh.Close()
	rd := fiddler.NewReader(fh)
	var out []any
	for {
		r, err := rd.Next()
		if err != nil {
			return out
		}
		out = append(out, r)
	}
}

// writeSegs: the records as segments, each session with the frames since the segment before
func writeSegs(t *testing.T, dir string, recs []any, k int) int {
	t.Helper()
	sessions := map[int32]*fiddler.Session{}
	var order []int32
	var pending []*fiddler.Frame
	n := 0
	seal := func() {
		n++
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("seg%06d.saz", n)), sazOf(sessions, order, pending), 0o644); err != nil {
			t.Fatal(err)
		}
		pending = nil
	}
	for _, r := range recs {
		switch r := r.(type) {
		case *fiddler.Session:
			if sessions[r.SID] == nil {
				order = append(order, r.SID)
			}
			sessions[r.SID] = r
		case *fiddler.Frame:
			pending = append(pending, r)
			if len(pending) == k {
				seal()
			}
		}
	}
	if len(pending) > 0 {
		seal()
	}
	return n
}
