package kernel

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"
)

// A stream's pool is started before its activity: N conversations, each with the sample in its
// sandbox and the priming message by .format; none of it of any game.
func TestALiveStreamStartsItsPoolWithTheSampleAndThePrimingMessage(t *testing.T) {
	var mu sync.Mutex
	var prompts []string
	var files [][]ForkFile
	end := map[int64]chan struct{}{}
	s := &LiveStream{
		Name: "bus", Role: "live_test", N: 3, Deadline: 10 * time.Second,
		Sample: []ForkFile{{Name: "sample.bin", Data: []byte("abc")}},
		Prime:  "prime {name} {n} deadline={deadline} src={source}",
		Fields: func() map[string]string { return map[string]string{"source": "x://y"} },
		ForkFn: func(p string, f []ForkFile) (int64, error) {
			mu.Lock()
			defer mu.Unlock()
			prompts, files = append(prompts, p), append(files, f)
			pid := int64(len(prompts))
			end[pid] = make(chan struct{})
			return pid, nil
		},
		WaitFn: func(pid int64) { mu.Lock(); c := end[pid]; mu.Unlock(); <-c },
	}
	forks := func() int { mu.Lock(); defer mu.Unlock(); return len(prompts) }
	waitFor := func(f func() bool) {
		for i := 0; i < 200 && !f(); i++ {
			time.Sleep(5 * time.Millisecond)
		}
	}
	s.Ensure()
	waitFor(func() bool { return forks() == 3 })
	s.Ensure() // nothing missing: nothing started
	time.Sleep(20 * time.Millisecond)
	if forks() != 3 {
		t.Fatalf("started %d, want 3", forks())
	}
	for i, p := range prompts {
		if p != "prime bus 3 deadline=10s src=x://y" || len(files[i]) != 1 || files[i][0].Name != "sample.bin" || string(files[i][0].Data) != "abc" {
			t.Fatalf("conversation %d: %q %v", i, p, files[i])
		}
	}
	// one ends: the next Ensure starts the one missing, and only that
	mu.Lock()
	close(end[2])
	mu.Unlock()
	waitFor(func() bool { return strings.Contains(s.Stat(), "2 of 3") })
	s.Ensure()
	waitFor(func() bool { return forks() == 4 })
	if forks() != 4 || !strings.Contains(s.Stat(), "3 of 3 conversations, 4 started") {
		t.Fatalf("after one ended: %d forks, %s", forks(), s.Stat())
	}
	mu.Lock()
	for pid, c := range end {
		if pid != 2 {
			close(c)
		}
	}
	mu.Unlock()
	waitFor(func() bool { return strings.Contains(s.Stat(), "0 of 3") })
}

// A stream is found by its role: what asks, when a conversation's round is over, which stream it
// belongs to.
func TestALiveStreamIsFoundByItsRole(t *testing.T) {
	s := &LiveStream{Name: "n", Role: "live_role_x"}
	RegisterLiveStream(s)
	if got, ok := LiveStreamOf("live_role_x"); !ok || got != s {
		t.Fatalf("not found")
	}
	if _, ok := LiveStreamOf("another"); ok {
		t.Fatalf("found a stream of no role")
	}
}

// A pointer goes to one conversation, the one that has waited longest; with all at work the newest is
// kept for the first free and an older one dropped; one past the deadline is not sent; a pointer
// dispatched again is not a new one.
func TestALiveStreamGivesAPointerToOneConversation(t *testing.T) {
	oldNow := liveNow
	defer func() { liveNow = oldNow }()
	now := time.Unix(1000, 0)
	var nmu sync.Mutex
	liveNow = func() time.Time { nmu.Lock(); defer nmu.Unlock(); return now }
	advance := func(d time.Duration) { nmu.Lock(); now = now.Add(d); nmu.Unlock() }
	s := &LiveStream{Name: "bus", Role: "live_test2", N: 2, Deadline: 10 * time.Second,
		Message: "round={round} ptr={pointer} prev={prev} src={source}",
		Fields:  func() map[string]string { return map[string]string{"source": "x://y"} }}
	type got struct {
		who int
		msg string
		ok  bool
	}
	out := make(chan got, 8)
	ask := func(who int) { go func() { m, ok := s.Next(); out <- got{who, m, ok} }() }
	recv := func() got {
		select {
		case g := <-out:
			return g
		case <-time.After(time.Second):
			t.Fatalf("no message")
			return got{}
		}
	}
	none := func() {
		select {
		case g := <-out:
			t.Fatalf("a message nobody was due: %+v", g)
		case <-time.After(60 * time.Millisecond):
		}
	}
	ask(1)
	time.Sleep(20 * time.Millisecond)
	ask(2)
	time.Sleep(20 * time.Millisecond)
	s.Dispatch("p1")
	if g := recv(); g.who != 1 || g.msg != "round=1 ptr=p1 prev= src=x://y" {
		t.Fatalf("first: %+v", g)
	}
	s.Dispatch("p1") // again: not a new pointer
	none()
	s.Dispatch("p2")
	if g := recv(); g.who != 2 || g.msg != "round=2 ptr=p2 prev=p1 src=x://y" {
		t.Fatalf("second: %+v", g)
	}
	// both at work: p3, p4, p5 come, the newest is kept, two dropped
	s.Dispatch("p3")
	s.Dispatch("p4")
	s.Dispatch("p5")
	ask(1)
	if g := recv(); g.who != 1 || !strings.Contains(g.msg, "ptr=p5 prev=p4") {
		t.Fatalf("the newest kept: %+v", g)
	}
	if !strings.Contains(s.Stat(), "3 messages sent, 2 pointers dropped") {
		t.Fatalf("stat: %s", s.Stat())
	}
	// one kept and left past the deadline is dropped, and the next waited for
	s.Dispatch("p6")
	advance(11 * time.Second)
	ask(2)
	none()
	s.Dispatch("p7")
	if g := recv(); g.who != 2 || !strings.Contains(g.msg, "ptr=p7 prev=p6") {
		t.Fatalf("after the stale: %+v", g)
	}
	if !strings.Contains(s.Stat(), "3 pointers dropped") {
		t.Fatalf("stat: %s", s.Stat())
	}
}

// A conversation ended while it waits gives up its place: the next pointer goes to one that is there.
// Stop tells the ones waiting there is no next message; after it nothing is sent and none started.
func TestALiveStreamGivesUpTheDeadsPlaceAndStops(t *testing.T) {
	s := &LiveStream{Name: "bus", Role: "live_test3", N: 1, Message: "ptr={pointer}",
		ForkFn: func(string, []ForkFile) (int64, error) { t.Errorf("forked after Stop"); return 0, nil }}
	type got struct {
		msg string
		ok  bool
	}
	ctx, cancel := context.WithCancel(context.Background())
	dead, live := make(chan got, 1), make(chan got, 1)
	go func() { m, ok := s.NextCtx(ctx); dead <- got{m, ok} }()
	time.Sleep(30 * time.Millisecond)
	go func() { m, ok := s.Next(); live <- got{m, ok} }()
	time.Sleep(30 * time.Millisecond)
	cancel() // the first waiter is killed
	if g := <-dead; g.ok {
		t.Fatalf("the ended one was sent %+v", g)
	}
	s.Dispatch("p1") // the first in line was the dead: the live one is sent it
	select {
	case g := <-live:
		if !g.ok || g.msg != "ptr=p1" {
			t.Fatalf("the live one: %+v", g)
		}
	case <-time.After(time.Second):
		t.Fatalf("the pointer was lost on the dead one")
	}
	stopped := make(chan got, 1)
	go func() { m, ok := s.Next(); stopped <- got{m, ok} }()
	time.Sleep(30 * time.Millisecond)
	s.Stop()
	if g := <-stopped; g.ok {
		t.Fatalf("sent after Stop: %+v", g)
	}
	s.Dispatch("p2")
	if m, ok := s.Next(); ok {
		t.Fatalf("a message after Stop: %q", m)
	}
	s.Ensure()
	time.Sleep(30 * time.Millisecond)
}

// The pointer that was there before is the prev of the first one dispatched, and is sent to no one;
// once one was dispatched, a seed changes nothing.
func TestALiveStreamIsSeededWithThePointerThatWasThereBefore(t *testing.T) {
	s := &LiveStream{Name: "bus", Role: "live_test6", Message: "ptr={pointer} prev={prev}"}
	s.Seed("p0")
	s.Seed("p9")     // a second seed: the first stands
	s.Dispatch("p0") // the one that was there is not a new pointer
	got := make(chan string, 1)
	go func() { m, _ := s.Next(); got <- m }()
	time.Sleep(30 * time.Millisecond)
	s.Dispatch("p1")
	if m := <-got; m != "ptr=p1 prev=p0" {
		t.Fatalf("the first dispatched: %q", m)
	}
	s.Seed("p7")
	go func() { m, _ := s.Next(); got <- m }()
	time.Sleep(30 * time.Millisecond)
	s.Dispatch("p2")
	if m := <-got; m != "ptr=p2 prev=p1" {
		t.Fatalf("after a late seed: %q", m)
	}
}

// The lobby's message goes to each conversation waiting, once, by .format with the owner's fields — no
// round counted, no pointer — and they come back to the line: the next pointer goes to one of them.
func TestALiveStreamSendsTheLobbyToEachWaiting(t *testing.T) {
	s := &LiveStream{Name: "bus", Role: "live_test_lobby", N: 2, Deadline: 10 * time.Second,
		Message: "round={round} ptr={pointer}",
		Fields:  func() map[string]string { return map[string]string{"layers": "L2 L1"} }}
	out := make(chan string, 8)
	ask := func() { go func() { m, _ := s.Next(); out <- m }() }
	recv := func() string {
		select {
		case m := <-out:
			return m
		case <-time.After(time.Second):
			t.Fatalf("no message")
			return ""
		}
	}
	if n := s.Lobby("lobby {layers}"); n != 0 {
		t.Fatalf("none waiting, %d sent", n)
	}
	ask()
	ask()
	time.Sleep(40 * time.Millisecond)
	if n := s.Lobby("lobby {layers}"); n != 2 {
		t.Fatalf("2 waiting, %d sent", n)
	}
	for i := 0; i < 2; i++ {
		if m := recv(); m != "lobby L2 L1" {
			t.Fatalf("the lobby's message: %q", m)
		}
	}
	ask()
	time.Sleep(20 * time.Millisecond)
	s.Dispatch("p1")
	if m := recv(); m != "round=1 ptr=p1" {
		t.Fatalf("the pointer after the lobby: %q", m)
	}
}

// A stream read in a round: the pointer goes to one conversation, whose round reads the stream on
// itself — the pointers that come while it runs are sent to no other conversation and none is dropped
// for it; when that round ends, the conversation that asks is sent the newest, within its deadline,
// and its round reads on.
func TestALiveStreamReadInARoundSendsNoMessagePerPointer(t *testing.T) {
	oldNow := liveNow
	defer func() { liveNow = oldNow }()
	now := time.Unix(1000, 0)
	var nmu sync.Mutex
	liveNow = func() time.Time { nmu.Lock(); defer nmu.Unlock(); return now }
	s := &LiveStream{Name: "bus", Role: "live_test_stream", N: 3, Deadline: 10 * time.Second, Stream: true,
		Message: "round={round} ptr={pointer} prev={prev}"}
	s.live = 3 // three conversations alive
	type got struct {
		who int
		msg string
	}
	out := make(chan got, 8)
	ask := func(who int) { go func() { m, _ := s.Next(); out <- got{who, m} }() }
	recv := func() got {
		select {
		case g := <-out:
			return g
		case <-time.After(time.Second):
			t.Fatalf("no message")
			return got{}
		}
	}
	none := func() {
		select {
		case g := <-out:
			t.Fatalf("a message per pointer: %+v", g)
		case <-time.After(60 * time.Millisecond):
		}
	}
	ask(1)
	time.Sleep(20 * time.Millisecond)
	ask(2)
	time.Sleep(20 * time.Millisecond)
	ask(3)
	time.Sleep(20 * time.Millisecond)
	s.Dispatch("p1")
	if g := recv(); g.who != 1 || g.msg != "round=1 ptr=p1 prev=" {
		t.Fatalf("the first: %+v", g)
	}
	for _, p := range []string{"p2", "p3", "p4"} { // read in 1's round: no one else is sent them
		s.Dispatch(p)
	}
	none()
	if st := s.Stat(); !strings.Contains(st, "1 messages sent, 0 pointers dropped, 3 read in a round (reading: true, 1 at work)") {
		t.Fatalf("stat: %s", st)
	}
	ask(1) // its round ended (its tool calls' limit, say): the newest goes to one waiting, 2, which reads on
	if g := recv(); g.who != 2 || g.msg != "round=2 ptr=p4 prev=p3" {
		t.Fatalf("going on: %+v", g)
	}
	s.Dispatch("p5")
	none()
	if st := s.Stat(); !strings.Contains(st, "2 messages sent, 0 pointers dropped") || !strings.Contains(st, "reading: true") {
		t.Fatalf("stat: %s", st)
	}
}

// The conversation reading the stream ends without asking for its next message (starved, a retry
// failed): with none left at work the newest pointer kept goes to the one waiting longest, which
// reads on — not every pointer after it kept for a reader that is no more; and a pointer that comes
// with none at work goes to a waiting one.
func TestALiveStreamsReaderEndedHandsTheNewestToAWaitingOne(t *testing.T) {
	oldNow := liveNow
	defer func() { liveNow = oldNow }()
	now := time.Unix(1000, 0)
	liveNow = func() time.Time { return now }
	s := &LiveStream{Name: "bus", Role: "live_test_stream2", N: 3, Deadline: 10 * time.Second, Stream: true,
		Message: "round={round} ptr={pointer} prev={prev}"}
	s.live = 3
	type got struct {
		who int
		msg string
	}
	out := make(chan got, 8)
	ask := func(who int) { go func() { m, _ := s.Next(); out <- got{who, m} }() }
	recv := func() got {
		select {
		case g := <-out:
			return g
		case <-time.After(time.Second):
			t.Fatalf("no message")
			return got{}
		}
	}
	for i := 1; i <= 3; i++ {
		ask(i)
		time.Sleep(20 * time.Millisecond)
	}
	s.Dispatch("p1")
	if g := recv(); g.who != 1 {
		t.Fatalf("the first: %+v", g)
	}
	s.Dispatch("p2")
	s.Dispatch("p3")
	s.gone() // 1's conversation ends without asking: none at work
	if g := recv(); g.who != 2 || g.msg != "round=2 ptr=p3 prev=p2" {
		t.Fatalf("after the reader ended: %+v", g)
	}
	if st := s.Stat(); !strings.Contains(st, "reading: true, 1 at work") {
		t.Fatalf("stat: %s", st)
	}
	s.gone() // 2's ends too, with no pointer kept: the next goes to the one waiting
	s.Dispatch("p4")
	if g := recv(); g.who != 3 || g.msg != "round=3 ptr=p4 prev=p3" {
		t.Fatalf("a pointer with none at work: %+v", g)
	}
}

// A conversation whose round was not the reading one asks while the reader still reads — 12/29
// 06:49:08 5486f30a's priming round ended in the hand 1cf627c0 was reading, and the reading was let
// go, its newest pointer dropped: the reader is known by its conversation's context, the asker waits;
// when the reader's round ends, the newest goes to the one waiting.
func TestALiveStreamsOtherRoundEndingLeavesTheReaderReading(t *testing.T) {
	oldNow := liveNow
	defer func() { liveNow = oldNow }()
	now := time.Unix(1000, 0)
	liveNow = func() time.Time { return now }
	s := &LiveStream{Name: "bus", Role: "live_test_stream3", N: 3, Deadline: 10 * time.Second, Stream: true,
		Message: "round={round} ptr={pointer} prev={prev}"}
	s.live = 3 // 1 waiting, 2 still priming
	c1, cancel1 := context.WithCancel(context.Background())
	c2, cancel2 := context.WithCancel(context.Background())
	defer cancel1()
	defer cancel2()
	out := make(chan string, 4)
	go func() { m, _ := s.NextCtx(c1); out <- "1:" + m }()
	time.Sleep(20 * time.Millisecond)
	s.Dispatch("p1") // to 1, whose round reads
	if g := <-out; g != "1:round=1 ptr=p1 prev=" {
		t.Fatalf("the first: %s", g)
	}
	s.Dispatch("p2")
	go func() { m, _ := s.NextCtx(c2); out <- "2:" + m }() // 2's priming round ends
	time.Sleep(30 * time.Millisecond)
	select {
	case g := <-out:
		t.Fatalf("the reading taken from the reader: %s", g)
	default:
	}
	if st := s.Stat(); !strings.Contains(st, "reading: true") || !strings.Contains(st, "0 pointers dropped") {
		t.Fatalf("stat: %s", st)
	}
	go func() { m, _ := s.NextCtx(c1); out <- "1:" + m }() // the reader's round ends, the third still priming
	if g := <-out; g != "2:round=2 ptr=p2 prev=p1" {
		t.Fatalf("the one waiting reading on: %s", g)
	}
}

// The reading round ends and another conversation waits: the newest pointer goes to that one, and
// the one whose round ended waits — not sent again at once (12/29 09:46:43 the proxy refused
// 5d679c17's round 3 s after its last, and the rest of the hand was read by no one); with none other
// waiting it reads on itself.
func TestALiveStreamsEndedReaderLetsAnotherReadOn(t *testing.T) {
	oldNow := liveNow
	defer func() { liveNow = oldNow }()
	now := time.Unix(1000, 0)
	liveNow = func() time.Time { return now }
	s := &LiveStream{Name: "bus", Role: "live_test_stream4", N: 2, Deadline: 10 * time.Second, Stream: true,
		Message: "round={round} ptr={pointer} prev={prev}"}
	s.live = 2
	a, cancelA := context.WithCancel(context.Background())
	b, cancelB := context.WithCancel(context.Background())
	defer cancelA()
	defer cancelB()
	out := make(chan string, 4)
	go func() { m, _ := s.NextCtx(a); out <- "a:" + m }()
	time.Sleep(20 * time.Millisecond)
	go func() { m, _ := s.NextCtx(b); out <- "b:" + m }()
	time.Sleep(20 * time.Millisecond)
	s.Dispatch("p1")
	if g := <-out; g != "a:round=1 ptr=p1 prev=" {
		t.Fatalf("the first: %s", g)
	}
	s.Dispatch("p2")
	go func() { m, _ := s.NextCtx(a); out <- "a:" + m }() // a's round ends
	if g := <-out; g != "b:round=2 ptr=p2 prev=p1" {
		t.Fatalf("not another reading on: %s", g)
	}
	s.Dispatch("p3")
	go func() { m, _ := s.NextCtx(b); out <- "b:" + m }() // b's round ends, a waits: a reads on
	if g := <-out; g != "a:round=3 ptr=p3 prev=p2" {
		t.Fatalf("the waiting one: %s", g)
	}
	s.Dispatch("p4")
	cancelB() // b gives up its place; a's round ends with none other waiting: a reads on itself
	if g := <-out; g != "b:" {
		t.Fatalf("b giving up: %s", g)
	}
	go func() { m, _ := s.NextCtx(a); out <- "a:" + m }()
	if g := <-out; g != "a:round=4 ptr=p4 prev=p3" {
		t.Fatalf("alone, it reads on: %s", g)
	}
}

// A request refused in one account hands its message to the conversation waiting in another, which
// reads on; with none waiting in another account it is not handed on.
func TestARefusedRequestHandsItsPointerToAnotherAccount(t *testing.T) {
	s := &LiveStream{Name: "bus", Role: "live_test_handon", N: 3, Stream: true, Message: "ptr={pointer}"}
	type got struct {
		who string
		msg string
	}
	out := make(chan got, 8)
	ctxs := map[string]context.Context{}
	ask := func(who, acct string) {
		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)
		ctxs[who] = ctx
		go func() { m, _ := s.NextAs(ctx, acct); out <- got{who, m} }()
		time.Sleep(20 * time.Millisecond)
	}
	recv := func() got {
		select {
		case g := <-out:
			return g
		case <-time.After(time.Second):
			t.Fatalf("no message")
			return got{}
		}
	}
	ask("a1", "234960c9-acct")
	ask("a2", "234960c9-acct")
	ask("b1", "80008ad8-acct")
	s.Dispatch("p1")
	g := recv()
	if g.who != "a1" {
		t.Fatalf("first: %+v", g)
	}
	if !s.HandOn(ctxs["a1"], "234960c9-acct", g.msg) {
		t.Fatalf("not handed on with a conversation waiting in the other account")
	}
	if g := recv(); g.who != "b1" || g.msg != "ptr=p1" {
		t.Fatalf("handed on to: %+v", g)
	}
	s.mu.Lock()
	reader := s.reader
	s.mu.Unlock()
	if reader != ctxs["b1"] {
		t.Fatalf("the reader is not the conversation handed the pointer")
	}
	if s.HandOn(ctxs["b1"], "80008ad8-acct", "ptr=p1") == false {
		t.Fatalf("a2 waits in the other account: the message should go to it")
	}
	if g := recv(); g.who != "a2" {
		t.Fatalf("handed back to: %+v", g)
	}
	if s.HandOn(ctxs["a2"], "234960c9-acct", "ptr=p1") {
		t.Fatalf("handed on with no conversation waiting in another account")
	}
}

// A pointer's message carries its state, {state}, when the stream says it; "-" when it does not.
func TestAPointersMessageCarriesItsState(t *testing.T) {
	s := &LiveStream{Name: "bus", Role: "live_test_state", Stream: true, Message: "sha={pointer}\nstate: {state}"}
	if m := s.message(&livePointer{id: "e9cf27e"}); m != "sha=e9cf27e\nstate: -" {
		t.Fatalf("no state: %q", m)
	}
	s.State = func(p string) string { return "capture=c pending=discard seq=9 of " + p }
	if m := s.message(&livePointer{id: "e9cf27e"}); m != "sha=e9cf27e\nstate: capture=c pending=discard seq=9 of e9cf27e" {
		t.Fatalf("with state: %q", m)
	}
}
