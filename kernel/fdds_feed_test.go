package kernel

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"google.golang.org/adk/v2/net/nnmj"
)

// The feed listens on loopback only, and an answer taken goes to its listener at once with the hand
// it was made for — commit, choice, decision, pending, drawn, hand — as fddspc1 places its disc by.
func TestTheFeedSendsAnAnswerTakenWithItsHand(t *testing.T) {
	oldAddr, oldHand, oldPush := FddsFeedAddr, fddsFeedHandFn, fddsSazAnswerPushFn
	defer func() {
		FddsFeedAddr, fddsFeedHandFn, fddsSazAnswerPushFn = oldAddr, oldHand, oldPush
		fddsFeedStop(context.Background())
		fddsFeed.mu.Lock()
		fddsFeed.sentAt = nil
		fddsFeed.mu.Unlock()
		fddsSaz = fddsSazState{seenAt: map[string]time.Time{}, answers: map[string]*fddsSazAnswer{}}
	}()
	FddsFeedAddr = "0.0.0.0:0"
	if err := FddsFeedStart(); err == nil {
		t.Fatalf("listening on a non-loopback address")
	}
	FddsFeedAddr = "127.0.0.1:0"
	if err := FddsFeedStart(); err != nil {
		t.Fatal(err)
	}
	fddsFeed.mu.Lock()
	addr := fddsFeed.addr
	fddsFeed.mu.Unlock()
	resp, err := http.Get("http://" + addr + "/answers")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	rd := bufio.NewReader(resp.Body)
	rd.ReadString('\n') // the opening comment
	rd.ReadString('\n')
	h := nnmj.NewHand()
	h.Deals, h.Seq, h.Pending, h.Drawn = 1, 65, "discard", "4m"
	h.Tiles["4m"], h.Tiles["F"] = 1, 1
	sha := "4b1c66309beaa7a3b9d540b24c2f6f3ee771bc15"
	fddsFeedHandFn = func(s string) (*nnmj.Hand, string, error) { return h, sha, nil }
	fddsSazAnswerPushFn = func(string, string) {}
	now := time.Now()
	fddsSaz = fddsSazState{seenAt: map[string]time.Time{sha: now}, order: []string{sha}, answers: map[string]*fddsSazAnswer{}}
	if out := HandleEinsteinCommand("c-live-f", "einsteinos fdds answer "+sha[:7]+" 4m"); !strings.Contains(out, `"answer":"4m"`) {
		t.Fatalf("taken: %s", out)
	}
	got := make(chan string, 1)
	go func() {
		for {
			l, err := rd.ReadString('\n')
			if err != nil {
				return
			}
			if strings.HasPrefix(l, "data: ") {
				got <- strings.TrimSpace(strings.TrimPrefix(l, "data: "))
				return
			}
		}
	}()
	select {
	case l := <-got:
		var a FddsFeedAnswer
		if err := json.Unmarshal([]byte(l), &a); err != nil {
			t.Fatalf("%v: %s", err, l)
		}
		if a.Sha != sha || a.Choice != "4m" || a.Seq != "1.65" || a.Kind != "discard" || a.Drawn != "4m" || len(a.Hand) != 2 {
			t.Fatalf("the answer sent: %+v", a)
		}
		for i := 0; i < 50 && fddsFeedSentAt()["1.65 discard"].IsZero(); i++ {
			time.Sleep(10 * time.Millisecond)
		}
		if at := fddsFeedSentAt()["1.65 discard"]; at.IsZero() || time.Since(at) > 5*time.Second {
			t.Fatalf("when the decision's answer reached PC1: %v", at)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("no answer sent")
	}
}

// An answer for a commit at which no decision is before the player — the lobby, a settled hand, by
// the hand read from the mirror — is refused: not taken, not sent to PC1, not pushed.
func TestAnAnswerWhereNoDecisionIsPendingIsRefused(t *testing.T) {
	oldHand, oldFeed, oldPush := fddsFeedHandFn, fddsFeedPublishFn, fddsSazAnswerPushFn
	defer func() {
		fddsFeedHandFn, fddsFeedPublishFn, fddsSazAnswerPushFn = oldHand, oldFeed, oldPush
		fddsSaz = fddsSazState{seenAt: map[string]time.Time{}, answers: map[string]*fddsSazAnswer{}}
	}()
	sha := "9f1627eb77fb150b9749176ab3605e66965a4fd7"
	fddsSaz = fddsSazState{seenAt: map[string]time.Time{sha: time.Now()}, order: []string{sha}, answers: map[string]*fddsSazAnswer{}}
	h := nnmj.NewHand()
	h.Deals, h.Settled = 3, true
	fddsFeedHandFn = func(string) (*nnmj.Hand, string, error) { return h, sha, nil }
	var sent []string
	fddsFeedPublishFn = func(s, c string) { sent = append(sent, "feed "+c) }
	fddsSazAnswerPushFn = func(s, c string) { sent = append(sent, "push "+c) }
	out := HandleEinsteinCommand("c-live-l", "einsteinos fdds answer "+sha[:7]+" C next:C,S")
	if !strings.Contains(out, "no decision before the player") || len(sent) != 0 || fddsSaz.refused != 1 || fddsSaz.answers[sha] != nil {
		t.Fatalf("in the lobby: %s, sent %v, refused %d", out, sent, fddsSaz.refused)
	}
	h.Settled, h.Pending = false, "discard"
	h.Tiles["C"] = 1
	if out := HandleEinsteinCommand("c-live-l", "einsteinos fdds answer "+sha[:7]+" C"); !strings.Contains(out, `"answer":"C"`) {
		t.Fatalf("a decision pending: %s", out)
	}
}
