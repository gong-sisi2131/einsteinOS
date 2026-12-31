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
	"context"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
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
var fddsDirectDecisionFn = fddsPlanDirect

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
	// a capture's first segment: what of it is on GitHub already, read from the mirror, so PC1 sends
	// from the segment after the last there — not all of it again, one segment a round trip (12/30-31: 5000-7000
	// segments, 20-30 minutes after each restart with no answer at PC1's segment; the person, 12/31:
	// 更烂了)
	var mirN int
	var mirRecs []any
	if seq == 1 {
		if n, recs, err := fddsDirectMirrorFn(capture); err != nil {
			log.Printf("[fdds_direct] %s: its segments on GitHub not read (%v) — PC1 sends them all", capture, err)
		} else {
			mirN, mirRecs = n, recs
		}
	}
	fddsDirect.mu.Lock()
	if fddsDirect.caps == nil {
		fddsDirect.caps = map[string]*fddsDirectCap{}
	}
	c := fddsDirect.caps[capture]
	if seq == 1 {
		c = &fddsDirectCap{next: 1, tb: nnmj.NewTable(), h: nnmj.NewHand()}
		fddsDirect.caps[capture] = c
		if mirN > 1 {
			for _, rec := range mirRecs {
				for _, e := range c.tb.Feed(rec) {
					c.h.Follow(e)
				}
			}
			c.next = mirN + 1
			if c.h.Pending != "" && !c.h.Settled {
				c.key = fmt.Sprintf("%d.%d %s", c.h.Deals, c.h.Seq, c.h.Pending)
			}
			fddsDirect.mu.Unlock()
			log.Printf("[fdds_direct] %s: its segments 1-%d read from GitHub (the mirror) — PC1 sends from %d", capture, mirN, mirN+1)
			w.WriteHeader(http.StatusConflict)
			fmt.Fprintf(w, "next=%d\n", mirN+1)
			return
		}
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

// fddsDirectMirrorFn: the greatest number of a capture's segments on GitHub, and the records of those
// there in order, from the mirror brought to the capture's branch now (a test's own).
var fddsDirectMirrorFn = fddsDirectMirror

func fddsDirectMirror(capture string) (int, []any, error) {
	if FddsSazRepo == "" || FddsLayersDir == "" {
		return 0, nil, nil
	}
	fddsLive.mu.Lock()
	err := fddsLiveFetchLocked("")
	head := fddsLive.fetched
	fddsLive.mu.Unlock()
	if err != nil {
		return 0, nil, err
	}
	if head == "" {
		return 0, nil, nil
	}
	files, err := fddsLiveGit(time.Minute, "ls-tree", "-r", "--name-only", head, "--", capture)
	if err != nil {
		return 0, nil, err
	}
	n, most := fddsDirectLastOnGitHub(files)
	if n == 0 {
		return 0, nil, nil
	}
	if most != n {
		log.Printf("[fdds_direct] %s: %d of its segments on GitHub, numbered up to %d — the rest not pushed there, as the hand read on its commits", capture, n, most)
	}
	tmp, err := os.MkdirTemp("", "fdds-direct-")
	if err != nil {
		return 0, nil, err
	}
	defer os.RemoveAll(tmp)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	tar, err := exec.CommandContext(ctx, "git", "-C", fddsLiveDir(), "archive", "--format=tar", head, "--", capture).Output()
	if err != nil {
		return 0, nil, fmt.Errorf("git archive: %v", err)
	}
	x := exec.CommandContext(ctx, "tar", "-x", "-C", tmp)
	x.Stdin = bytes.NewReader(tar)
	if out, err := x.CombinedOutput(); err != nil {
		return 0, nil, fmt.Errorf("tar: %s", fddsTail(string(out), 120))
	}
	recs, _, err := fiddler.ReadSegments(filepath.Join(tmp, capture), capture)
	if err != nil {
		return 0, nil, err
	}
	return most, recs, nil
}

// fddsDirectLastOnGitHub: of the files listed, how many are segments (seg<n>.saz) and the greatest
// number among them — PC1 goes on from the one after it.  Numbers may be missing: PC1 does not push
// every segment it seals, and the hand read on GitHub is read from those it did (12/31 01:29: 7739 of
// a capture's segments on GitHub, numbered up to 11362, refused as "some missing", and PC1 sent all
// 11362 again).
func fddsDirectLastOnGitHub(files string) (n, most int) {
	for _, f := range strings.Split(files, "\n") {
		base := filepath.Base(f)
		if !strings.HasPrefix(base, "seg") || !strings.HasSuffix(base, ".saz") {
			continue
		}
		k, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(base, "seg"), ".saz"))
		if err != nil {
			continue
		}
		n++
		if k > most {
			most = k
		}
	}
	return n, most
}
