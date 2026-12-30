package kernel

import (
	"strings"
	"testing"
	"time"

	"google.golang.org/adk/v2/net/nnmj"
)

// A plan's answer is the conversation's own: the first of its discards the hand holds, pong for an
// offered tile it named, pass for another once its pong: was given, nothing it did not plan.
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
	if c := fddsPlanChoice(p, h); c != "pass" {
		t.Fatalf("an offer it did not name: %q", c)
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
