package kernel

import (
	"bytes"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/adk/v2/include"
	"google.golang.org/adk/v2/net/fiddler"
	"google.golang.org/adk/v2/net/nnmj"
)

// The device on the reference hand's records (net/nnmj/testdata/1215_game.tap, fiddler_tap's
// output with nothing personal left), driven by the kernel clock by hand.
func TestFddsFramesTheLineAtFiveHertzOnTheKernelClock(t *testing.T) {
	if include.Current == nil {
		include.Current = &include.TaskStruct{Counter: 1 << 30}
	}
	fddsResetForTest()
	data, err := os.ReadFile("../net/nnmj/testdata/1215_game.tap")
	if err != nil {
		t.Fatal(err)
	}
	var digests []string
	var dmu sync.Mutex
	FddsDigest = func(s, b string) error { dmu.Lock(); digests = append(digests, s+"\n"+b); dmu.Unlock(); return nil }
	defer func() { FddsDigest = nil }()

	id := FddsOpen()
	defer FddsClose(id)
	if err := FddsAttachReader(bytes.NewReader(data)); err != nil { // the line: every record queued
		t.Fatal(err)
	}
	// 19 jiffies: not yet a tick
	for i := 0; i < include.HZ/FddsHz-1; i++ {
		DoTimer(1)
	}
	got := make(chan FddsFrame, 4)
	go func() {
		for {
			f, ok := FddsRead(id)
			if !ok {
				close(got)
				return
			}
			got <- f
		}
	}()
	select {
	case f := <-got:
		t.Fatalf("a frame before 200 ms of the kernel clock: tick %d", f.Tick)
	case <-time.After(100 * time.Millisecond):
	}
	DoTimer(1) // the 20th: 200 ms
	var f FddsFrame
	select {
	case f = <-got:
	case <-time.After(2 * time.Second):
		t.Fatal("no frame at the tick")
	}
	if len(f.Events) != 72 {
		t.Fatalf("%d events in the frame, 72 in the hand", len(f.Events))
	}
	// the frame, read back as a reader gets it, replays to the hand's settlement
	if fails := nnmj.Check(f.Events); len(fails) != 0 {
		t.Fatalf("check: %v", fails)
	}
	// nothing new: the next ticks send nothing
	for i := 0; i < 3*include.HZ/FddsHz; i++ {
		DoTimer(1)
	}
	select {
	case f := <-got:
		t.Fatalf("a frame with nothing new: %d events", len(f.Events))
	case <-time.After(100 * time.Millisecond):
	}
	time.Sleep(50 * time.Millisecond)
	dmu.Lock()
	defer dmu.Unlock()
	if len(digests) != 1 || !strings.HasPrefix(digests[0], "南宁麻将 第1局\n") || !strings.Contains(digests[0], "#40 1号位 打 9s") {
		t.Fatalf("digests: %q", digests)
	}
	if s := FddsStat(); !strings.Contains(s, "72 events in 1 frames, 1 hands settled") {
		t.Fatal(s)
	}
}

// a device as at boot: its tick disarmed (run out on the clock), nothing seen
func fddsResetForTest() {
	fdds.mu.Lock()
	armed := fdds.attached
	fdds.stopTick = true
	fdds.mu.Unlock()
	for i := 0; armed && i < include.HZ/FddsHz; i++ {
		DoTimer(1)
	}
	fdds.mu.Lock()
	readers := fdds.readers
	fdds.attached, fdds.stopTick, fdds.table, fdds.queue, fdds.hand = false, false, nil, nil, nil
	fdds.readers = map[int64]bool{}
	fdds.tick, fdds.frames, fdds.events, fdds.records, fdds.hands, fdds.tapRuns, fdds.lastErr = 0, 0, 0, 0, 0, 0, ""
	fdds.mu.Unlock()
	for id := range readers {
		AgentPipeClose(id)
	}
}

// the review: a conversation forked when a hand is settled, held to its deadline from the fork
func withFakeConv(t *testing.T, answerAfter time.Duration, answer string) (killed *bool) {
	t.Helper()
	k := false
	killed = &k
	oldF, oldW, oldK, oldR, oldD := fddsForkFn, fddsWaitFn, fddsKillFn, fddsResFn, FddsConvDeadline
	t.Cleanup(func() {
		fddsForkFn, fddsWaitFn, fddsKillFn, fddsResFn, FddsConvDeadline = oldF, oldW, oldK, oldR, oldD
	})
	var mu sync.Mutex
	result := ""
	stop := make(chan struct{})
	fddsForkFn = func(prompt string) (int64, error) {
		if !strings.Contains(prompt, "#40 1号位 打 9s") || !strings.Contains(prompt, "settlement: PASS") {
			t.Errorf("the review was not given the hand: %s", prompt)
		}
		return 77, nil
	}
	fddsWaitFn = func(pid int64) { // the conversation: answers after answerAfter, unless killed
		select {
		case <-time.After(answerAfter):
			mu.Lock()
			result = answer
			mu.Unlock()
		case <-stop:
		}
	}
	fddsKillFn = func(pid int64) { k = true; close(stop) }
	fddsResFn = func(pid int64) string { mu.Lock(); defer mu.Unlock(); return result }
	return killed
}

func referenceHand(t *testing.T) ([]string, []nnmj.Event) {
	data, err := os.ReadFile("../net/nnmj/testdata/1215_game.tap")
	if err != nil {
		t.Fatal(err)
	}
	tb := nnmj.NewTable()
	rd := fiddler.NewReader(bytes.NewReader(data))
	var evs []nnmj.Event
	for {
		r, err := rd.Next()
		if err != nil {
			break
		}
		evs = append(evs, tb.Feed(r)...)
	}
	var lines []string
	for _, e := range evs {
		if l := nnmj.Line(e); l != "" {
			lines = append(lines, l)
		}
	}
	return lines, evs
}

func TestFddsReviewInTimeGoesIntoTheDigest(t *testing.T) {
	lines, evs := referenceHand(t)
	killed := withFakeConv(t, 50*time.Millisecond, "放炮 9s：2号位七对听 9s。")
	FddsReview, FddsConvDeadline = true, time.Second
	defer func() { FddsReview = false }()
	body := fddsDigestBody(lines, nnmj.Check(evs))
	if *killed || !strings.Contains(body, "重放校验: PASS") || !strings.Contains(body, "复盘 (") || !strings.Contains(body, "放炮 9s") {
		t.Fatalf("killed %v, body:\n%s", *killed, body)
	}
}

func TestFddsReviewIsCutAtItsDeadline(t *testing.T) {
	lines, evs := referenceHand(t)
	killed := withFakeConv(t, time.Hour, "never")
	FddsReview, FddsConvDeadline = true, 300*time.Millisecond
	defer func() { FddsReview = false }()
	start := time.Now()
	body := fddsDigestBody(lines, nnmj.Check(evs))
	took := time.Since(start)
	if !*killed || took > 600*time.Millisecond || !strings.Contains(body, "到点截断，没有回答") {
		t.Fatalf("killed %v after %s, body:\n%s", *killed, took, body)
	}
}

// the tap's bytes cut after its k-th record
func tapCut(data []byte, k int) ([]byte, []byte) {
	i := 0
	for n := 0; n < k && i+4 <= len(data); n++ {
		i += 4 + int(uint32(data[i])|uint32(data[i+1])<<8|uint32(data[i+2])<<16|uint32(data[i+3])<<24)
	}
	return data[:i], data[i:]
}

func TestFddsMailsAHandBeingPlayedEveryFiveSeconds(t *testing.T) {
	if include.Current == nil {
		include.Current = &include.TaskStruct{Counter: 1 << 30}
	}
	fddsResetForTest()
	data, err := os.ReadFile("../net/nnmj/testdata/1215_game.tap")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var subjects []string
	FddsDigest = func(s, b string) error { mu.Lock(); subjects = append(subjects, s); mu.Unlock(); return nil }
	defer func() { FddsDigest = nil }()
	first, rest := tapCut(data, 120) // the deal and the first turns, not the settlement
	if err := FddsAttachReader(bytes.NewReader(first)); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < int(FddsMailTicks)*include.HZ/FddsHz; i++ { // 5 s of the kernel clock
		DoTimer(1)
	}
	if err := FddsAttachReader(bytes.NewReader(rest)); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < include.HZ/FddsHz; i++ {
		DoTimer(1)
	}
	time.Sleep(50 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if len(subjects) != 2 || !strings.HasPrefix(subjects[0], "南宁麻将 第1局 进行中 tick 25") || subjects[1] != "南宁麻将 第1局" {
		t.Fatalf("digests: %q", subjects)
	}
}

func TestFddsShadowDecidesWithinItsDeadlineAndSaysNothingUntilTheHandIsOver(t *testing.T) {
	_, evs := referenceHand(t)
	oldF, oldW, oldK, oldD := fddsForkFn, fddsWaitFn, fddsKillFn, FddsShadowDeadline
	defer func() {
		fddsForkFn, fddsWaitFn, fddsKillFn, FddsShadowDeadline, FddsShadow = oldF, oldW, oldK, oldD, false
	}()
	FddsShadow, FddsShadowDeadline = true, 300*time.Millisecond
	var mu sync.Mutex
	prompts := map[int]string{}
	stops := map[int64]chan struct{}{}
	fddsForkFn = func(prompt string) (int64, error) {
		var seq int
		fmt.Sscanf(prompt[strings.Index(prompt, "seq=")+4:], "%d", &seq)
		mu.Lock()
		prompts[seq] = prompt
		stop := make(chan struct{})
		stops[int64(seq)] = stop
		mu.Unlock()
		go func() { // a conversation answering at once, then better, but #3 never
			if seq == 3 {
				return
			}
			FddsAnswer(seq, "E") // anything first
			time.Sleep(20 * time.Millisecond)
			switch {
			case strings.HasPrefix(prompt, "claim"):
				FddsAnswer(seq, "pong")
			case seq == 39:
				FddsAnswer(seq, "9s")
			}
		}()
		return int64(seq), nil
	}
	fddsWaitFn = func(pid int64) { mu.Lock(); c := stops[pid]; mu.Unlock(); <-c }
	fddsKillFn = func(pid int64) { mu.Lock(); close(stops[pid]); mu.Unlock() }

	var before, after []nnmj.Event
	for i, e := range evs {
		if e["ev"] == "settle" {
			before, after = evs[:i], evs[i:]
			break
		}
	}
	if got := fddsShadowTake(before, 1); got != nil {
		t.Fatalf("decisions given out before the hand was settled: %v", got)
	}
	time.Sleep(400 * time.Millisecond)
	ds := fddsShadowTake(after, 2)
	body := fddsShadowBody(ds)
	for _, want := range []string{"#3 discard: 决策 - (超时) 玩家 5p", "#38 claim: 决策 pong", "玩家 pong =", "#39 discard: 决策 9s", "玩家 9s ="} {
		if !strings.Contains(body, want) {
			t.Fatalf("no %q in:\n%s", want, body)
		}
	}
	p := prompts[38]
	if !strings.HasPrefix(p, "claim seq=38 ") || !strings.Contains(p, "offer=1m") || !strings.Contains(p, "pong|pass") {
		t.Fatalf("prompt of #38: %s", p)
	}
	if !strings.Contains(prompts[11], "last_in_time=") || strings.Contains(prompts[11], "{") {
		t.Fatalf("prompt of #11 not formatted: %s", prompts[11])
	}
}
