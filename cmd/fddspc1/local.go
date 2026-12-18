package main

import (
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"google.golang.org/adk/v2/net/fddsanswers"
	"google.golang.org/adk/v2/net/fiddler"
	"google.golang.org/adk/v2/net/nnmj"
)

// follower reads the capture on PC1 itself — the segments Fiddler seals at 5 Hz into
// <root>/<capture>/seg<N>.saz, moved to sent/ once pushed — as they come, and follows the hand
// (nnmj.Table, nnmj.Hand), so that a decision's greedy answer (nnmj.Greedy) is marked a moment after
// the frame that brings it, with no round trip through GitHub: 12/18 a marker came 9-12 s after the
// draw (PC1's push ~3 s, the sandbox's fetch, decode and push of its answer 2-3 s, PC1's fetch of
// it through SSR 3-4 s), and the player plays in about 10.
type follower struct {
	root    string
	capture string
	last    int // the newest segment read
	tb      *nnmj.Table
	h       *nnmj.Hand
	shown   string // the decision last answered, "<deal>.<seq> <kind>"
}

func newFollower(root string) *follower { return &follower{root: root} }

func segNum(name string) int {
	n, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(filepath.Base(name), "seg"), ".saz"))
	if err != nil {
		return -1
	}
	return n
}

// newest: the capture Fiddler writes now, the last fiddler-* by name
func (f *follower) newest() string {
	ds, _ := filepath.Glob(filepath.Join(f.root, "fiddler-*"))
	sort.Strings(ds)
	if len(ds) == 0 {
		return ""
	}
	return filepath.Base(ds[len(ds)-1])
}

// step reads the segments sealed since the last and says the decision now pending, if it is a new one:
// the answer to mark (Kind, Choice the greedy one, Hand, Drawn, Seq "<deal>.<seq>")
func (f *follower) step() (fddsanswers.Answer, bool) {
	if c := f.newest(); c != f.capture { // a new capture (Fiddler restarted): from its start
		f.capture, f.last, f.tb, f.h, f.shown = c, 0, nnmj.NewTable(), nnmj.NewHand(), ""
	}
	if f.capture == "" {
		return fddsanswers.Answer{}, false
	}
	dir := filepath.Join(f.root, f.capture)
	var names []string
	for _, pat := range []string{filepath.Join(dir, "seg*.saz"), filepath.Join(dir, "sent", "seg*.saz")} {
		m, _ := filepath.Glob(pat)
		names = append(names, m...)
	}
	sort.Slice(names, func(i, j int) bool { return segNum(names[i]) < segNum(names[j]) })
	for _, n := range names {
		k := segNum(n)
		if k <= f.last {
			continue
		}
		b, err := os.ReadFile(n)
		if err != nil {
			break // moved to sent/ meanwhile, or being written: the next step reads it
		}
		recs, err := fiddler.ReadSaz(strings.NewReader(string(b)), int64(len(b)), f.capture)
		if err != nil {
			break
		}
		for _, r := range recs {
			for _, e := range f.tb.Feed(r) {
				f.h.Follow(e)
			}
		}
		f.last = k
	}
	h := f.h
	if h.Pending == "" || h.Settled {
		return fddsanswers.Answer{}, false
	}
	key := strconv.Itoa(h.Deals) + "." + strconv.Itoa(h.Seq) + " " + h.Pending
	g := nnmj.Greedy(h)
	if key == f.shown || g == "" {
		return fddsanswers.Answer{}, false
	}
	f.shown = key
	return fddsanswers.Answer{Kind: h.Pending, Pending: h.Pending, Choice: g, Drawn: h.Drawn, Offer: h.Offer,
		Seq: strconv.Itoa(h.Deals) + "." + strconv.Itoa(h.Seq), Hand: strings.Fields(h.Text())}, true
}
