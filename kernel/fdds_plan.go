package kernel

// fdds_plan: the live conversation's next choices written ahead of its turn — `einsteinos fdds plan
// <sha> <discard>,<discard>,… [pong:<tile>,…]`: the discards it would make, its first choice first,
// and the tiles it would pong — while the others draw and discard; when its decision comes, the first
// of its own choices that applies is its answer at once, not after a read and a step of its own.  The
// choosing is the conversation's, its order; here it is only kept and applied.  The person, 12/30:
// 提前读取策略 … 别人出牌、摸牌的时候，模型就先把轮到自己时怎么打想好.

import (
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"google.golang.org/adk/v2/net/nnmj"
)

// fddsPlan is the newest plan written.
type fddsPlan struct {
	Sha      string            // the commit it was written at
	Discards []string          // its discards, the first choice first
	Pong     []string          // the tiles it would pong; nil: claims not planned
	PongSet  bool              // pong: given (an empty list: pass every offer)
	If       map[string]string // if:<drawn>=<discard>,… — the discard when that tile is the one drawn
	Deal     int               // the hand's deal at its commit, 0 until read
	Key      string            // the decision pending at its commit, answered by the conversation itself: never by the plan
	At       time.Time
}

var fddsPlans struct {
	mu      sync.Mutex
	plan    *fddsPlan
	applied map[string]bool   // the decisions (<deal>.<seq> <kind>) a plan answered
	direct  map[string]string // those answered at PC1's segment, by their choice, not yet on the answers branch
	used    int
	// planned, conv: each decision's plan's answer and the conversation's own, the first of each, and
	// when — the first to answer a decision is the one shown and pushed (fddsPlanFirst)
	planned, conv     map[string]string
	plannedAt, convAt map[string]time.Time
}

// fddsPlanNoteLocked keeps the plan's answer to a decision and when; fddsPlans.mu held.
func fddsPlanNoteLocked(key, choice string) {
	if fddsPlans.planned == nil {
		fddsPlans.planned, fddsPlans.plannedAt = map[string]string{}, map[string]time.Time{}
	}
	if _, ok := fddsPlans.planned[key]; !ok {
		fddsPlans.planned[key], fddsPlans.plannedAt[key] = choice, time.Now()
	}
}

// fddsPlanFirstFn: the conversation answered a decision — its answer kept, and the plan's, when the
// plan answered it first (a test's own).
var fddsPlanFirstFn = fddsPlanFirst

// fddsPlanFirst keeps the conversation's first answer to a decision and says whether the plan had
// answered it before: then the plan's stands, shown and pushed, and the conversation's is kept beside
// it for the comparison, not sent — 12/30 06:58 5.71 the plan's 4m up at 0.1 s and the conversation's
// 1p after it, two discs; the person, 12/30: 先到先得.
func fddsPlanFirst(key, choice string) (string, bool) {
	fddsPlans.mu.Lock()
	defer fddsPlans.mu.Unlock()
	if fddsPlans.conv == nil {
		fddsPlans.conv, fddsPlans.convAt = map[string]string{}, map[string]time.Time{}
	}
	if _, ok := fddsPlans.conv[key]; !ok {
		fddsPlans.conv[key], fddsPlans.convAt[key] = choice, time.Now()
	}
	p, ok := fddsPlans.planned[key]
	return p, ok
}

// fddsPlanTake keeps a plan the conversation wrote: its commit one this machine read, its discards
// tiles; the deal at its commit read in the background (a plan applies within its deal).
func fddsPlanTake(sha, discards string, rest []string) error {
	s := &fddsSaz
	s.mu.Lock()
	full, _ := fddsSazReadLocked(sha)
	s.mu.Unlock()
	if full == "" {
		return fmt.Errorf("commit %s: not one this machine has read", sha)
	}
	p := &fddsPlan{Sha: full, At: fddsSazNow()}
	for _, t := range strings.Split(discards, ",") {
		if t = strings.TrimSpace(t); t != "" {
			p.Discards = append(p.Discards, t)
		}
	}
	for _, r := range rest {
		if v, ok := strings.CutPrefix(r, "if:"); ok {
			for _, kv := range strings.Split(v, ",") {
				if d, c, ok := strings.Cut(strings.TrimSpace(kv), "="); ok && d != "" && c != "" {
					if p.If == nil {
						p.If = map[string]string{}
					}
					p.If[d] = c
				}
			}
		}
		if v, ok := strings.CutPrefix(r, "pong:"); ok {
			p.PongSet = true
			for _, t := range strings.Split(v, ",") {
				if t = strings.TrimSpace(t); t != "" && t != "-" {
					p.Pong = append(p.Pong, t)
				}
			}
		}
	}
	if len(p.Discards) == 0 && !p.PongSet && len(p.If) == 0 {
		return fmt.Errorf("a plan with no discard and no pong:")
	}
	fddsPlans.mu.Lock()
	fddsPlans.plan = p
	fddsPlans.mu.Unlock()
	go func() {
		h, _, err := fddsPlanHandFn(full)
		if err != nil {
			log.Printf("[fdds_plan] the plan at %s: its deal not read: %v", short7(full), fddsTail(err.Error(), 120))
			return
		}
		fddsPlans.mu.Lock()
		if fddsPlans.plan == p {
			p.Deal = h.Deals
			if h.Pending != "" {
				p.Key = fmt.Sprintf("%d.%d %s", h.Deals, h.Seq, h.Pending)
			}
		}
		fddsPlans.mu.Unlock()
	}()
	log.Printf("[fdds_plan] at %s: discards %s, pong %v", short7(full), strings.Join(p.Discards, ","), p.Pong)
	return nil
}

// fddsPlanHandFn: the hand at a commit (a test's own).
var fddsPlanHandFn = fddsLiveHand

// fddsPlanChoice: the plan's answer for the hand's pending decision — the first of its discards the
// hand holds, or pong for an offered tile it named; "" when the plan does not say.
func fddsPlanChoice(p *fddsPlan, h *nnmj.Hand) string {
	switch h.Pending {
	case "discard":
		// the tile drawn named: its discard, written for it (12/30 06:58-06:59 the plan's 4m, W
		// written before the draw, the conversation's 1p after it: two answers)
		if c, ok := p.If[h.Drawn]; ok && h.Drawn != "" && h.Tiles[c] > 0 {
			return c
		}
		for _, t := range p.Discards {
			if h.Tiles[t] > 0 {
				return t
			}
		}
	case "claim":
		// only an offer it named: pong — an offer it did not name is not "pass" by the plan but left to
		// the conversation (12/30 07:38-07:39 6.12, 6.30: the plan "passed" offers its pong: did not
		// name, the conversation pong'd them, and the plan's pass stood — said by this program, not by it)
		for _, t := range p.Pong {
			if t == h.Offer {
				return "pong"
			}
		}
	}
	return ""
}

// fddsPlanApplyFn answers a commit by the plan, when it puts a decision the plan says (a test's own).
var fddsPlanApplyFn = fddsPlanApply

// fddsPlanApply: a commit of main read and mirrored — when a plan is kept and the hand at the commit,
// in the plan's deal, has a decision pending that the plan says and no plan has answered yet, the
// plan's answer is taken as the conversation's at once, and goes to PC1 through the feed and to the
// answers branch as any answer: no read and no step of the conversation's between.
func fddsPlanApply(sha string) {
	fddsPlans.mu.Lock()
	p := fddsPlans.plan
	pending := len(fddsPlans.direct)
	fddsPlans.mu.Unlock()
	if (p == nil || p.Deal == 0) && pending == 0 {
		return
	}
	h, full, err := fddsPlanHandFn(sha)
	if err != nil || h.Pending == "" || h.Settled {
		return
	}
	key := fmt.Sprintf("%d.%d %s", h.Deals, h.Seq, h.Pending)
	// answered already at PC1's segment, through the feed: now its commit is here, on the answers
	// branch with it — taken and pushed, not sent again
	fddsPlans.mu.Lock()
	dc, direct := fddsPlans.direct[key]
	delete(fddsPlans.direct, key)
	fddsPlans.mu.Unlock()
	if direct {
		if err := fddsSazAnswerSha(full, dc); err != nil {
			log.Printf("[fdds_plan] %s %s (%s): the plan's answer at PC1's segment not taken with its commit: %v", short7(full), dc, key, err)
			return
		}
		log.Printf("[fdds_plan] %s %s (%s): the plan's answer at PC1's segment, on the answers branch with its commit", short7(full), dc, key)
		fddsSazAnswerPushFn(full, dc)
		return
	}
	if p == nil || p.Deal == 0 || h.Deals != p.Deal || key == p.Key {
		return
	}
	c := fddsPlanChoice(p, h)
	if c == "" {
		return
	}
	fddsPlans.mu.Lock()
	if fddsPlans.applied == nil {
		fddsPlans.applied = map[string]bool{}
	}
	if _, convFirst := fddsPlans.conv[key]; fddsPlans.applied[key] || convFirst {
		fddsPlans.mu.Unlock()
		return
	}
	fddsPlans.applied[key] = true
	fddsPlans.used++
	fddsPlanNoteLocked(key, c)
	fddsPlans.mu.Unlock()
	if err := fddsSazAnswerSha(full, c); err != nil {
		log.Printf("[fdds_plan] %s %s (%s): not taken: %v", short7(full), c, key, err)
		return
	}
	took := -1.0
	if at := fddsSazReadAt(full); !at.IsZero() {
		took = fddsSazNow().Sub(at).Seconds()
	}
	log.Printf("[fdds_plan] %s %s (%s): the plan's, written at %s, taken %.1fs after the commit was read", short7(full), c, key, short7(p.Sha), took)
	fddsFeedPublishFn(full, c)
	fddsSazAnswerPushFn(full, c)
}

// fddsPlanDirect: a decision put before the player by a segment straight from PC1 — when the plan, in
// its deal, says it, its answer goes to PC1 through the feed at once, with the hand of that segment,
// before any commit of it is pushed or read: the disc up within a second of the game putting the
// decision; the commit, when read, puts it on the answers branch (fddsPlanApply).
func fddsPlanDirect(capture string, seq int, key string, h *nnmj.Hand, at time.Time) {
	fddsPlans.mu.Lock()
	p := fddsPlans.plan
	_, convFirst := fddsPlans.conv[key] // the conversation answered it first: its answer stands
	if p == nil || p.Deal == 0 || p.Deal != h.Deals || key == p.Key || fddsPlans.applied[key] || convFirst {
		fddsPlans.mu.Unlock()
		return
	}
	c := fddsPlanChoice(p, h)
	if c == "" {
		fddsPlans.mu.Unlock()
		return
	}
	if fddsPlans.applied == nil {
		fddsPlans.applied = map[string]bool{}
	}
	if fddsPlans.direct == nil {
		fddsPlans.direct = map[string]string{}
	}
	fddsPlans.applied[key] = true
	fddsPlans.direct[key] = c
	fddsPlans.used++
	fddsPlanNoteLocked(key, c)
	fddsPlans.mu.Unlock()
	a := fddsFeedAnswerOf(fmt.Sprintf("pc1:%s:%d", capture, seq), c, h)
	a.Took = time.Since(at).Seconds()
	sent := fddsFeedSend(a)
	log.Printf("[fdds_plan] %s %s: the plan's, written at %s, at PC1's segment %d — sent to %d listener(s) %.2fs after the segment came", key, c, short7(p.Sha), seq, sent, a.Took)
}

// fddsNextOf: an answer line's next choices — next:<discard>,… as the plan's discards, if:… and pong:… beside.
func fddsNextOf(extra []string) (string, []string) {
	next := ""
	var rest []string
	for _, a := range extra {
		if v, ok := strings.CutPrefix(a, "next:"); ok {
			next = v
		} else if strings.HasPrefix(a, "pong:") || strings.HasPrefix(a, "if:") {
			rest = append(rest, a)
		}
	}
	return next, rest
}
