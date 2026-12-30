package kernel

import (
	"strings"
	"testing"
	"time"

	"google.golang.org/adk/v2/net/nnmj"
)

// A plan's answer is the conversation's own: the first of its discards the hand holds, pong for an
// offered tile it named, nothing for an offer it did not name, nothing it did not plan.
func TestAPlansAnswerIsTheFirstOfItsChoicesThatApplies(t *testing.T) {
	p := &fddsPlan{Discards: []string{"F", "9m", "4m"}}
	h := nnmj.NewHand()
	h.Pending, h.Tiles["9m"], h.Tiles["4m"] = "discard", 1, 2
	if c := fddsPlanChoice(p, h); c != "9m" {
		t.Fatalf("discard: %q", c)
	}
	h.Tiles = map[string]int{"1p": 1}
	if c := fddsPlanChoice(p, h); c != "" {
		t.Fatalf("no tile of the plan held: %q", c)
	}
	h.Pending, h.Offer = "claim", "W"
	if c := fddsPlanChoice(p, h); c != "" {
		t.Fatalf("claims not planned: %q", c)
	}
	p.Pong, p.PongSet = []string{"W"}, true
	if c := fddsPlanChoice(p, h); c != "pong" {
		t.Fatalf("an offer it named: %q", c)
	}
	h.Offer = "E"
	if c := fddsPlanChoice(p, h); c != "" {
		t.Fatalf("an offer it did not name, left to the conversation: %q", c)
	}
}

// A plan written for a commit this machine read is kept, its deal read at its commit; one for a
// commit never read is refused.
func TestAPlanIsKeptForACommitRead(t *testing.T) {
	oldHand := fddsPlanHandFn
	defer func() {
		fddsPlanHandFn = oldHand
		fddsPlans.plan = nil
		fddsSaz = fddsSazState{seenAt: map[string]time.Time{}, answers: map[string]*fddsSazAnswer{}}
	}()
	sha := "7db589f14dfc5732936f88cf74d688952cf0d2d0"
	fddsSaz = fddsSazState{seenAt: map[string]time.Time{sha: time.Now()}, order: []string{sha}, answers: map[string]*fddsSazAnswer{}}
	h := nnmj.NewHand()
	h.Deals = 1
	fddsPlanHandFn = func(string) (*nnmj.Hand, string, error) { return h, sha, nil }
	if out := HandleEinsteinCommand("c-live-p", "einsteinos fdds plan "+sha[:7]+" F,9m pong:W"); !strings.Contains(out, `"plan":"F,9m pong:W"`) {
		t.Fatalf("kept: %s", out)
	}
	for i := 0; i < 50; i++ {
		fddsPlans.mu.Lock()
		p := *fddsPlans.plan
		fddsPlans.mu.Unlock()
		if p.Deal == 1 {
			if p.Sha != sha || strings.Join(p.Discards, ",") != "F,9m" || !p.PongSet || len(p.Pong) != 1 {
				t.Fatalf("the plan: %+v", p)
			}
			if out := HandleEinsteinCommand("c-live-p", "einsteinos fdds plan 1234567 F"); !strings.Contains(out, "not one this machine has read") {
				t.Fatalf("a commit never read: %s", out)
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("the plan's deal not read")
}

// A commit that puts a decision the plan says before the player is answered by it at once — taken,
// sent to the feed and put on the answers branch — once; one in another deal, or one the plan does
// not say, is left to the conversation.
func TestAPlanAnswersTheDecisionWhenItComes(t *testing.T) {
	oldHand, oldFeed, oldPush := fddsPlanHandFn, fddsFeedPublishFn, fddsSazAnswerPushFn
	defer func() {
		fddsPlanHandFn, fddsFeedPublishFn, fddsSazAnswerPushFn = oldHand, oldFeed, oldPush
		fddsPlans.plan, fddsPlans.applied = nil, nil
		fddsSaz = fddsSazState{seenAt: map[string]time.Time{}, answers: map[string]*fddsSazAnswer{}}
	}()
	sha := "7ec1f8b411cf2894a42897a9e845ff5aea31fd38"
	fddsSaz = fddsSazState{seenAt: map[string]time.Time{sha: time.Now()}, order: []string{sha}, answers: map[string]*fddsSazAnswer{}}
	h := nnmj.NewHand()
	h.Deals, h.Seq, h.Pending, h.Tiles["9m"] = 1, 113, "discard", 1
	fddsPlanHandFn = func(string) (*nnmj.Hand, string, error) { return h, sha, nil }
	var sent []string
	fddsFeedPublishFn = func(s, c string) { sent = append(sent, "feed "+c) }
	fddsSazAnswerPushFn = func(s, c string) { sent = append(sent, "push "+c) }
	fddsPlans.plan = &fddsPlan{Sha: sha, Discards: []string{"F", "9m"}, Deal: 2}
	fddsPlanApply(sha)
	if len(sent) != 0 {
		t.Fatalf("a plan of another deal applied: %v", sent)
	}
	fddsPlans.plan.Deal = 1
	fddsPlanApply(sha)
	fddsPlanApply(sha)
	if strings.Join(sent, ",") != "feed 9m,push 9m" || fddsSaz.inTime != 1 || fddsSaz.answers[sha] == nil {
		t.Fatalf("answered by the plan: %v, in time %d", sent, fddsSaz.inTime)
	}
	h.Pending, h.Seq = "claim", 114
	fddsPlanApply(sha)
	if len(sent) != 2 {
		t.Fatalf("a claim the plan does not say: %v", sent)
	}
}

// A decision a segment straight from PC1 puts before the player is answered by the plan through the
// feed at once — once, with the segment's hand — and kept to go on the answers branch with its commit;
// one of another deal, or one the plan does not say, is not.
func TestAPlanAnswersAtPC1sSegment(t *testing.T) {
	defer func() {
		fddsPlans.plan, fddsPlans.applied, fddsPlans.direct = nil, nil, nil
		fddsFeed.mu.Lock()
		fddsFeed.subs, fddsFeed.sentAt = nil, nil
		fddsFeed.mu.Unlock()
	}()
	ch := make(chan []byte, 4)
	fddsFeed.mu.Lock()
	fddsFeed.subs = map[chan []byte]bool{ch: true}
	fddsFeed.mu.Unlock()
	h := nnmj.NewHand()
	h.Deals, h.Seq, h.Pending, h.Tiles["9m"] = 3, 41, "discard", 1
	fddsPlans.plan = &fddsPlan{Sha: "7ec1f8b411cf2894a42897a9e845ff5aea31fd38", Discards: []string{"F", "9m"}, Deal: 2}
	fddsPlanDirect("fiddler-x", 120, "3.41 discard", h, time.Now())
	if len(ch) != 0 {
		t.Fatalf("a plan of another deal sent")
	}
	fddsPlans.plan.Deal = 3
	fddsPlanDirect("fiddler-x", 120, "3.41 discard", h, time.Now())
	fddsPlanDirect("fiddler-x", 121, "3.41 discard", h, time.Now())
	if len(ch) != 1 || fddsPlans.direct["3.41 discard"] != "9m" {
		t.Fatalf("sent %d, kept %v", len(ch), fddsPlans.direct)
	}
	if b := string(<-ch); !strings.Contains(b, `"sha":"pc1:fiddler-x:120"`) || !strings.Contains(b, `"choice":"9m"`) || !strings.Contains(b, `"seq":"3.41"`) {
		t.Fatalf("the answer sent: %s", b)
	}
	h.Pending, h.Seq = "claim", 42
	fddsPlanDirect("fiddler-x", 125, "3.42 claim", h, time.Now())
	if len(ch) != 0 {
		t.Fatalf("a claim the plan does not say sent")
	}
}

// A plan's answer sent at PC1's segment goes on the answers branch when the decision's commit is
// read — taken and pushed with that commit, not sent to the feed again.
func TestAPlansAnswerAtPC1sSegmentGoesOnTheBranchWithItsCommit(t *testing.T) {
	oldHand, oldFeed, oldPush := fddsPlanHandFn, fddsFeedPublishFn, fddsSazAnswerPushFn
	defer func() {
		fddsPlanHandFn, fddsFeedPublishFn, fddsSazAnswerPushFn = oldHand, oldFeed, oldPush
		fddsPlans.plan, fddsPlans.applied, fddsPlans.direct = nil, nil, nil
		fddsSaz = fddsSazState{seenAt: map[string]time.Time{}, answers: map[string]*fddsSazAnswer{}}
	}()
	sha := "226d36e382d9a1de5624ab9cdde792270c146590"
	fddsSaz = fddsSazState{seenAt: map[string]time.Time{sha: time.Now()}, order: []string{sha}, answers: map[string]*fddsSazAnswer{}}
	h := nnmj.NewHand()
	h.Deals, h.Seq, h.Pending, h.Tiles["E"] = 3, 33, "discard", 1
	fddsPlanHandFn = func(string) (*nnmj.Hand, string, error) { return h, sha, nil }
	var sent []string
	fddsFeedPublishFn = func(s, c string) { sent = append(sent, "feed "+c) }
	fddsSazAnswerPushFn = func(s, c string) { sent = append(sent, "push "+c) }
	fddsPlans.plan = &fddsPlan{Sha: sha, Discards: []string{"E"}, Deal: 3}
	fddsPlans.applied = map[string]bool{"3.33 discard": true}
	fddsPlans.direct = map[string]string{"3.33 discard": "E"}
	fddsPlanApply(sha)
	fddsPlanApply(sha)
	if strings.Join(sent, ",") != "push E" || fddsSaz.answers[sha] == nil || len(fddsPlans.direct) != 0 {
		t.Fatalf("with its commit: %v, taken %v", sent, fddsSaz.answers[sha] != nil)
	}
}

// An answer's line may carry its next choices — next:<discard>,… pong:<tile>,… — kept as the plan at
// that commit, which never answers the decision the line answered itself.
func TestAnAnswersNextChoicesAreItsPlan(t *testing.T) {
	oldHand, oldFeed, oldPush := fddsPlanHandFn, fddsFeedPublishFn, fddsSazAnswerPushFn
	defer func() {
		fddsPlanHandFn, fddsFeedPublishFn, fddsSazAnswerPushFn = oldHand, oldFeed, oldPush
		fddsPlans.plan, fddsPlans.applied, fddsPlans.direct = nil, nil, nil
		fddsSaz = fddsSazState{seenAt: map[string]time.Time{}, answers: map[string]*fddsSazAnswer{}}
	}()
	sha := "fad86dd430a88438cb7b6e05c29a49b823d6827a"
	fddsSaz = fddsSazState{seenAt: map[string]time.Time{sha: time.Now()}, order: []string{sha}, answers: map[string]*fddsSazAnswer{}}
	h := nnmj.NewHand()
	h.Deals, h.Seq, h.Pending, h.Tiles["1m"], h.Tiles["5p"] = 3, 85, "discard", 1, 1
	fddsPlanHandFn = func(string) (*nnmj.Hand, string, error) { return h, sha, nil }
	var sent []string
	fddsFeedPublishFn = func(s, c string) { sent = append(sent, "feed "+c) }
	fddsSazAnswerPushFn = func(s, c string) { sent = append(sent, "push "+c) }
	if out := HandleEinsteinCommand("c-live-n", "einsteinos fdds answer "+sha[:7]+" 1m next:5p,9s pong:W"); !strings.Contains(out, `"answer":"1m"`) {
		t.Fatalf("the answer: %s", out)
	}
	var p fddsPlan
	for i := 0; i < 50; i++ {
		fddsPlans.mu.Lock()
		if fddsPlans.plan != nil {
			p = *fddsPlans.plan
		}
		fddsPlans.mu.Unlock()
		if p.Deal == 3 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if strings.Join(p.Discards, ",") != "5p,9s" || !p.PongSet || p.Key != "3.85 discard" {
		t.Fatalf("the plan: %+v", p)
	}
	sent = nil
	fddsPlanApply(sha) // the same decision still pending: the line answered it, the plan does not
	if len(sent) != 0 {
		t.Fatalf("the plan answered the decision its line answered: %v", sent)
	}
}

// First come, first served: a decision the plan answered first keeps the plan's — the conversation's
// later answer taken and kept beside it, not sent to PC1 or pushed; a decision the conversation answered
// first is not answered by the plan.
func TestTheFirstToAnswerADecisionStands(t *testing.T) {
	oldHand, oldFeed, oldPush, oldPlanHand := fddsFeedHandFn, fddsFeedPublishFn, fddsSazAnswerPushFn, fddsPlanHandFn
	defer func() {
		fddsFeedHandFn, fddsFeedPublishFn, fddsSazAnswerPushFn, fddsPlanHandFn = oldHand, oldFeed, oldPush, oldPlanHand
		fddsPlans.plan, fddsPlans.applied, fddsPlans.direct = nil, nil, nil
		fddsPlans.planned, fddsPlans.conv, fddsPlans.plannedAt, fddsPlans.convAt = nil, nil, nil, nil
		fddsSaz = fddsSazState{seenAt: map[string]time.Time{}, answers: map[string]*fddsSazAnswer{}}
		fddsFeed.mu.Lock()
		fddsFeed.subs = nil
		fddsFeed.mu.Unlock()
	}()
	sha := "1690ae4d5735c5b0d8a757ea6c7a1bb1a2c01c7c"
	fddsSaz = fddsSazState{seenAt: map[string]time.Time{sha: time.Now()}, order: []string{sha}, answers: map[string]*fddsSazAnswer{}}
	h := nnmj.NewHand()
	h.Deals, h.Seq, h.Pending, h.Tiles["4m"], h.Tiles["1p"] = 5, 71, "discard", 1, 1
	fddsFeedHandFn = func(string) (*nnmj.Hand, string, error) { return h, sha, nil }
	fddsPlanHandFn = fddsFeedHandFn
	var sent []string
	fddsFeedPublishFn = func(s, c string) { sent = append(sent, "feed "+c) }
	fddsSazAnswerPushFn = func(s, c string) { sent = append(sent, "push "+c) }
	ch := make(chan []byte, 4)
	fddsFeed.mu.Lock()
	fddsFeed.subs = map[chan []byte]bool{ch: true}
	fddsFeed.mu.Unlock()
	fddsPlans.plan = &fddsPlan{Sha: sha, Discards: []string{"4m"}, Deal: 5}
	fddsPlanDirect("fiddler-x", 2712, "5.71 discard", h, time.Now())
	if len(ch) != 1 || fddsPlans.planned["5.71 discard"] != "4m" {
		t.Fatalf("the plan's first: sent %d, planned %v", len(ch), fddsPlans.planned)
	}
	out := HandleEinsteinCommand("c-live-ff", "einsteinos fdds answer "+sha[:7]+" 1p next:W pong:-")
	if !strings.Contains(out, `"kept":"beside the plan's"`) || len(sent) != 0 || fddsPlans.conv["5.71 discard"] != "1p" {
		t.Fatalf("the conversation's after the plan's: %s, sent %v, conv %v", out, sent, fddsPlans.conv)
	}
	// the conversation first, at another decision: the plan does not answer it
	h.Seq = 79
	fddsPlans.plan = &fddsPlan{Sha: sha, Discards: []string{"4m"}, Deal: 5}
	if out := HandleEinsteinCommand("c-live-ff", "einsteinos fdds answer "+sha[:7]+" 1p"); !strings.Contains(out, `"answer":"1p"`) || strings.Contains(out, "kept") {
		t.Fatalf("the conversation's first: %s", out)
	}
	fddsPlanDirect("fiddler-x", 2723, "5.79 discard", h, time.Now())
	if len(ch) != 1 || fddsPlans.planned["5.79 discard"] != "" {
		t.Fatalf("the plan answered a decision the conversation answered first: %d sent", len(ch))
	}
}

// A plan's next discard may be written for the tile drawn — if:<drawn>=<discard>,… — taken when that
// tile is the one drawn and held, the plan's order otherwise; kept from an answer's line.
func TestAPlansDiscardMayBeWrittenForTheTileDrawn(t *testing.T) {
	p := &fddsPlan{Discards: []string{"4m", "W"}, If: map[string]string{"1p": "1p", "5s": "9s"}}
	h := nnmj.NewHand()
	h.Pending, h.Tiles["4m"], h.Tiles["W"], h.Tiles["1p"] = "discard", 1, 1, 1
	h.Drawn = "1p"
	if c := fddsPlanChoice(p, h); c != "1p" {
		t.Fatalf("drew 1p: %q", c)
	}
	h.Drawn = "5s" // its discard 9s not held: the order
	if c := fddsPlanChoice(p, h); c != "4m" {
		t.Fatalf("drew 5s: %q", c)
	}
	h.Drawn = "2m"
	if c := fddsPlanChoice(p, h); c != "4m" {
		t.Fatalf("drew 2m: %q", c)
	}
	next, rest := fddsNextOf([]string{"next:4m,W", "if:1p=1p,5s=9s", "pong:8m"})
	if next != "4m,W" || len(rest) != 2 {
		t.Fatalf("the line: %q %v", next, rest)
	}
	oldHand := fddsPlanHandFn
	defer func() {
		fddsPlanHandFn = oldHand
		fddsPlans.plan = nil
		fddsSaz = fddsSazState{seenAt: map[string]time.Time{}, answers: map[string]*fddsSazAnswer{}}
	}()
	sha := "9ef2456e6f98e57241d86d66b12d90b8fc1e0c41"
	fddsSaz = fddsSazState{seenAt: map[string]time.Time{sha: time.Now()}, order: []string{sha}, answers: map[string]*fddsSazAnswer{}}
	fddsPlanHandFn = func(string) (*nnmj.Hand, string, error) { return nnmj.NewHand(), sha, nil }
	if err := fddsPlanTake(sha, next, rest); err != nil {
		t.Fatal(err)
	}
	fddsPlans.mu.Lock()
	kept := fddsPlans.plan.If
	fddsPlans.mu.Unlock()
	if kept["1p"] != "1p" || kept["5s"] != "9s" || len(kept) != 2 {
		t.Fatalf("the plan's if: %v", kept)
	}
}
