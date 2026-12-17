package kernel

import (
	"bytes"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/adk/v2/include"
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
