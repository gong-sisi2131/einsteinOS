package kernel

// fdds_direct: PC1's segments sent straight here as Fiddler seals them — through the same ssh -L
// as the feed, POST /segments on its loopback port — and followed as they come, each segment's
// records fed to the capture's one table, as the decoder would follow the capture: the hand as PC1
// sees it, 0.2-0.5 s after the game said it, not after a push to GitHub and a read of it here (12/30
// 03:20-03:24: 2.5-5 s to the branch, 0-1.6 s to the read).  The conversation still reads GitHub; what
// is answered here at once is what it wrote ahead — its plan (fdds_plan.go).  The person, 12/30:
// PC1 直接把段送给 tokyo … kernel 在 0.2～0.5 秒内就能拿到.

import (
	"bytes"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"sync"
	"time"

	"google.golang.org/adk/v2/net/fiddler"
	"google.golang.org/adk/v2/net/nnmj"
)

// fddsDirectCap is a capture as its segments came here: the next segment due, the table and the
// hand they were followed by, and the decision last put before the player.
type fddsDirectCap struct {
	next int
	tb   *nnmj.Table
	h    *nnmj.Hand
	key  string // "<deal>.<seq> <kind>" of the decision pending, "" for none
}

var fddsDirect struct {
	mu       sync.Mutex
	caps     map[string]*fddsDirectCap
	segments int
}

// fddsDirectDecisionFn: a decision put before the player by a segment that came straight from PC1 —
// its capture, the segment, the decision's key and the hand then (a copy) — when it came (a test's own).
var fddsDirectDecisionFn = func(capture string, seq int, key string, h *nnmj.Hand, at time.Time) {}

// fddsDirectServe takes one segment: POST /segments?capture=<name>&seq=<n>, its .saz the body.  The
// first segment of a capture (seq 1) starts it again; one out of order is refused with 409 and the
// segment due ("next=<n>"), so the sender sends again from there.
func fddsDirectServe(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST a segment", http.StatusMethodNotAllowed)
		return
	}
	capture := r.URL.Query().Get("capture")
	seq, err := strconv.Atoi(r.URL.Query().Get("seq"))
	if capture == "" || err != nil || seq < 1 {
		http.Error(w, "capture= and seq= (1, 2, …)", http.StatusBadRequest)
		return
	}
	b, err := io.ReadAll(io.LimitReader(r.Body, 16<<20))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	at := time.Now()
	fddsDirect.mu.Lock()
	if fddsDirect.caps == nil {
		fddsDirect.caps = map[string]*fddsDirectCap{}
	}
	c := fddsDirect.caps[capture]
	if seq == 1 {
		c = &fddsDirectCap{next: 1, tb: nnmj.NewTable(), h: nnmj.NewHand()}
		fddsDirect.caps[capture] = c
	}
	if c == nil || seq != c.next {
		next := 1
		if c != nil {
			next = c.next
		}
		fddsDirect.mu.Unlock()
		w.WriteHeader(http.StatusConflict)
		fmt.Fprintf(w, "next=%d\n", next)
		return
	}
	recs, err := fiddler.ReadSaz(bytes.NewReader(b), int64(len(b)), capture)
	if err != nil {
		fddsDirect.mu.Unlock()
		http.Error(w, "the segment: "+err.Error(), http.StatusBadRequest)
		return
	}
	for _, rec := range recs {
		for _, e := range c.tb.Feed(rec) {
			c.h.Follow(e)
		}
	}
	c.next++
	fddsDirect.segments++
	key := ""
	if c.h.Pending != "" && !c.h.Settled {
		key = fmt.Sprintf("%d.%d %s", c.h.Deals, c.h.Seq, c.h.Pending)
	}
	var snap *nnmj.Hand
	if key != "" && key != c.key {
		snap = fddsHandCopy(c.h)
	}
	c.key = key
	fddsDirect.mu.Unlock()
	w.WriteHeader(http.StatusNoContent)
	if seq == 1 {
		log.Printf("[fdds_direct] %s: its segments come straight from PC1", capture)
	}
	if snap != nil {
		fddsDirectDecisionFn(capture, seq, key, snap, at)
	}
}

// fddsHandCopy: a hand others may read while the segments go on following the original.
func fddsHandCopy(h *nnmj.Hand) *nnmj.Hand {
	c := *h
	c.Tiles = make(map[string]int, len(h.Tiles))
	for k, v := range h.Tiles {
		c.Tiles[k] = v
	}
	c.Seen = append([]string(nil), h.Seen...)
	c.After = append([]nnmj.Act(nil), h.After...)
	return &c
}
