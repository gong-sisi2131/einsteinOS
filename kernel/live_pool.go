package kernel

// live_pool: a stream of pointers — a repository's commits, a bus's frames, whatever the owner
// watches — answered within a deadline by a pool of conversations that are started BEFORE the
// stream's activity, each given a sample of the stream in its sandbox and a message to build, there,
// its own tools and its own templates from it.  What a stream is, what its sample is and what the
// conversations are told are the owner's CONFIG (LiveStream's fields: files, .format templates); this
// file knows none of them — not a game, not a capture, not a tile — so that what is watched next
// (apollo cyber's channels, say) is a new sample and new templates, and no new kernel code.

import (
	"context"
	"fmt"
	"log"
	"sync"
	"time"
)

// LiveStream is one stream and its pool.
type LiveStream struct {
	Name     string     // for the log
	Role     string     // the fork role of its conversations (their termination, their sandbox)
	N        int        // conversations kept alive and primed
	Sample   []ForkFile // given to each conversation: uploaded to its sandbox before its first message
	Prime    string     // .format template of that first message: {name} {n} {deadline} and the owner's Fields
	Message  string     // .format template of the message for each pointer: {round} {pointer} {prev} {deadline} and the owner's Fields
	Deadline time.Duration
	// Stream: the conversation sent a pointer reads the stream on itself, in that one round — the
	// pointers that come while its round runs are not sent to the others (each message a request of
	// the account's window: 12/28 the proxy refused the second within 2 s); the newest is kept, and
	// given to the conversation whose round ends, to go on from.  12/21 the person: 不是每个对话一个
	// 决策，而是流线跑监测.
	Stream bool
	// Fields are the owner's {fields} for the templates (the stream's address, its branch, …)
	Fields func() map[string]string
	// State: a pointer's state as {state} in its message — the line its conversation would read first
	// with a tool call, given with the pointer instead; nil: "-"
	State func(pointer string) string

	// ForkFn starts a conversation with a prompt and files; WaitFn returns when it has ended. Nil:
	// ForkWithRole on Role, and the kernel's wait for the pid.
	ForkFn func(prompt string, files []ForkFile) (int64, error)
	WaitFn func(pid int64)

	mu      sync.Mutex
	live    int // conversations started and not ended
	forks   int
	last    string          // the newest pointer dispatched
	prev    string          // the one before it
	pending *livePointer    // the newest pointer no conversation was waiting for: KEEP_LAST(1)
	waiters []*liveWaiter   // the conversations whose round is over, longest waiting first
	stopped bool            // Stop was called: no message is sent, no conversation started
	asked   int             // conversations that asked for a message: the next waiter\'s id
	sent    int             // messages sent
	dropped int             // pointers no one was sent: an older one while a newer came, or past its deadline
	reading bool            // Stream: a conversation's round reads the stream since a pointer was sent to it
	reader  context.Context // Stream: that conversation's context, which it asks with when its round is over
	read    int             // Stream: pointers that came while a conversation's round was reading them
}

type livePointer struct {
	id, prev string
	at       time.Time
}

// liveWaiter is a conversation whose round is over, in the line for its next message; id numbers it
// in the log, from 1, as the stream saw it ask
type liveWaiter struct {
	id   int
	ch   chan liveMsg
	ctx  context.Context // its conversation's: the same for every round of it (claudeweb's completionLoop)
	acct string          // the account its conversation is in ("" not said): a refusal in one goes to another (HandOn)
}

type liveMsg struct {
	text string
	ok   bool
}

// liveNow is the clock of the pointers' ages
var liveNow = time.Now

var liveStreams = struct {
	mu sync.Mutex
	m  map[string]*LiveStream
}{m: map[string]*LiveStream{}}

// RegisterLiveStream makes the stream the one of its role: a conversation of that role, asked what
// to do when its round is over, is answered by it (LiveStreamOf).
func RegisterLiveStream(s *LiveStream) {
	liveStreams.mu.Lock()
	liveStreams.m[s.Role] = s
	liveStreams.mu.Unlock()
}

// LiveStreamOf is the stream a role belongs to, if any.
func LiveStreamOf(role string) (*LiveStream, bool) {
	liveStreams.mu.Lock()
	defer liveStreams.mu.Unlock()
	s, ok := liveStreams.m[role]
	return s, ok
}

// liveForkMu: the fork's slots (role, files) are the kernel's, one fork at a time
var liveForkMu sync.Mutex

func (s *LiveStream) fork(prompt string, files []ForkFile) (int64, error) {
	if s.ForkFn != nil {
		return s.ForkFn(prompt, files)
	}
	liveForkMu.Lock()
	defer liveForkMu.Unlock()
	if len(files) > 0 {
		SetForkFiles(files)
	}
	return ForkWithRole(prompt, ".", s.Role)
}

func (s *LiveStream) wait(pid int64) {
	if s.WaitFn != nil {
		s.WaitFn(pid)
		return
	}
	fddsWaitFn(pid)
}

// format puts the stream's own fields and the owner's into a template, by .format as the prompts are
func (s *LiveStream) format(tmpl string, extra map[string]string) string {
	args := map[string]string{"name": s.Name, "n": fmt.Sprint(s.N), "deadline": s.Deadline.String()}
	if s.Fields != nil {
		for k, v := range s.Fields() {
			args[k] = v
		}
	}
	for k, v := range extra {
		args[k] = v
	}
	return fddsFormat(tmpl, args)
}

// Ensure keeps N conversations alive: each one missing is started, in the background, with the
// sample and the priming message — before the stream's activity, so that what a conversation has to
// learn of it (its tools, its templates, in its own sandbox) is learned when no decision waits.  It
// is called again whenever one may have ended; it starts only what is missing.
func (s *LiveStream) Ensure() {
	s.mu.Lock()
	missing := s.N - s.live
	if missing < 0 || s.stopped {
		missing = 0
	}
	s.live += missing
	live, stopped := s.live, s.stopped
	s.mu.Unlock()
	if missing > 0 {
		log.Printf("[live %s] Ensure: %d conversations to start (%d of %d alive after)", s.Name, missing, live, s.N)
	} else if stopped {
		log.Printf("[live %s] Ensure: stopped, none started", s.Name)
	}
	for i := 0; i < missing; i++ {
		go s.run()
	}
}

// run holds one conversation of the pool until it ends.
func (s *LiveStream) run() {
	s.mu.Lock()
	s.forks++
	n := s.forks
	s.mu.Unlock()
	pid, err := s.fork(s.format(s.Prime, nil), s.Sample)
	if err != nil {
		log.Printf("[live %s] conversation %d: fork: %v", s.Name, n, err)
	} else {
		log.Printf("[live %s] conversation %d is pid %d, primed with %d file(s)", s.Name, n, pid, len(s.Sample))
		s.wait(pid)
		log.Printf("[live %s] conversation %d (pid %d) ended", s.Name, n, pid)
	}
	s.gone()
}

// atWork: the conversations alive whose round runs — alive, less those waiting in the line.  s.mu held.
func (s *LiveStream) atWork() int { return s.live - len(s.waiters) }

// gone is a conversation of the pool ended.  With Stream, when it leaves none at work the one that
// read the stream was it — ended without asking for its next message (starved, a retry failed, its
// termination), which a round's end would have done — and the newest pointer kept, within its
// deadline, goes to the one waiting longest, whose round reads on: no reading flag left on a
// conversation that is no more, every pointer after it kept for no one.
func (s *LiveStream) gone() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.live--
	if !s.Stream || !s.reading || s.atWork() > 0 {
		return
	}
	s.reading = false
	log.Printf("[live %s] the reading conversation ended without asking (%d pointers read in its round)", s.Name, s.read)
	p := s.pending
	if p == nil || len(s.waiters) == 0 || s.stopped {
		return
	}
	s.pending = nil
	if age := liveNow().Sub(p.at); s.Deadline > 0 && age > s.Deadline {
		s.dropped++
		log.Printf("[live %s] pointer %s dropped: %.1fs old when the reader ended, past %s (%d dropped)", s.Name, short7(p.id), age.Seconds(), s.Deadline, s.dropped)
		return
	}
	w := s.waiters[0]
	s.waiters = s.waiters[1:]
	w.ch <- liveMsg{text: s.message(p), ok: true}
	s.reading, s.reader = true, w.ctx
	log.Printf("[live %s] pointer %s (prev %s) -> waiter #%d, round %d: reads on after the reader ended", s.Name, short7(p.id), short7(p.prev), w.id, s.sent)
}

// Stat is the pool's state, one line.
func (s *LiveStream) Stat() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := fmt.Sprintf("live %s: %d of %d conversations, %d started, %d messages sent, %d pointers dropped", s.Name, s.live, s.N, s.forks, s.sent, s.dropped)
	if s.Stream {
		st += fmt.Sprintf(", %d read in a round (reading: %v, %d at work)", s.read, s.reading, s.atWork())
	}
	return st
}

// message is the text for a pointer by the stream's template, .format as the prompts are; the
// pointer alone when the stream has none.  s.mu held.
func (s *LiveStream) message(p *livePointer) string {
	s.sent++
	if s.Message == "" {
		return p.id
	}
	state := "-"
	if s.State != nil {
		state = s.State(p.id)
	}
	return s.format(s.Message, map[string]string{"round": fmt.Sprint(s.sent), "pointer": p.id, "prev": p.prev, "state": state})
}

// Dispatch is a new pointer of the stream: it goes to one conversation, the one that has waited
// longest for it; with none waiting — all are at work on an older one — it is kept for the first that
// is free, and an older one kept is dropped: the pointer's decision is the newest's, as DDS keeps the
// newest sample (KEEP_LAST(1)), an answer to an older one being past its deadline.  A pointer
// dispatched again is not a new one.
func (s *LiveStream) Dispatch(pointer string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if pointer == "" || pointer == s.last || s.stopped {
		return
	}
	s.prev, s.last = s.last, pointer
	p := &livePointer{id: pointer, prev: s.prev, at: liveNow()}
	if s.Stream && s.reading {
		if s.atWork() > 0 { // the round at work reads it itself: kept for the one whose round ends
			s.read++
			s.pending = p
			return
		}
		s.reading = false // no conversation at work: the one that read is gone
		log.Printf("[live %s] the reading conversation is gone (none at work, %d waiting): %s goes to a waiting one", s.Name, len(s.waiters), short7(pointer))
	}
	if len(s.waiters) > 0 {
		w := s.waiters[0]
		s.waiters = s.waiters[1:]
		w.ch <- liveMsg{text: s.message(p), ok: true}
		s.reading, s.reader = s.Stream, w.ctx
		log.Printf("[live %s] pointer %s (prev %s) -> waiter #%d, round %d; %d still waiting", s.Name, short7(pointer), short7(p.prev), w.id, s.sent, len(s.waiters))
		return
	}
	if s.pending != nil {
		s.dropped++
		log.Printf("[live %s] pointer %s dropped: %s came with every conversation at work (%d dropped)", s.Name, short7(s.pending.id), short7(pointer), s.dropped)
	} else {
		log.Printf("[live %s] pointer %s (prev %s) kept: every conversation is at work", s.Name, short7(pointer), short7(p.prev))
	}
	s.pending = p
}

// Lobby is a message for the conversations whose round is over, with no pointer — what came while no
// decision waits (a layer made between hands): each waiting is sent it, by the template .format as the
// prompts are, and comes back to the line when it has answered; none is sent it twice, and the
// conversations at work are not waited for.  It returns how many were sent it.
func (s *LiveStream) Lobby(tmpl string) int {
	text := s.format(tmpl, nil)
	s.mu.Lock()
	ws := s.waiters
	s.waiters = nil
	stopped := s.stopped
	if stopped {
		s.waiters = ws
		ws = nil
	}
	s.mu.Unlock()
	for _, w := range ws {
		w.ch <- liveMsg{text: text, ok: true}
	}
	log.Printf("[live %s] lobby: %d waiting conversation(s) sent it", s.Name, len(ws))
	return len(ws)
}

// Seed is the pointer that was there before the stream's activity: no conversation is sent it, and
// it is the prev of the first one dispatched.  A stream that has dispatched one is not seeded.
func (s *LiveStream) Seed(pointer string) {
	s.mu.Lock()
	seeded := s.last == ""
	if seeded {
		s.last = pointer
	}
	s.mu.Unlock()
	if seeded {
		log.Printf("[live %s] seed %s: what was there before, sent to no one", s.Name, short7(pointer))
	}
}

// Next is a conversation's next message, asked when its round is over: the pointer kept for it, if
// it is not past the deadline, else the next one dispatched, waited for; false when the stream is
// stopped.
func (s *LiveStream) Next() (string, bool) { return s.NextCtx(context.Background()) }

// NextCtx is Next for a conversation that can be ended while it waits (a hand over, a kill): its
// place in the line is given up when ctx is done, so that the next pointer goes to one that is there
// and is not lost on one that is not.
func (s *LiveStream) NextCtx(ctx context.Context) (string, bool) { return s.NextAs(ctx, "") }

// NextAs is NextCtx for a conversation in account acct: its place in the line says its account, so
// that a request refused in one account hands its pointer to a conversation waiting in another
// (HandOn).
func (s *LiveStream) NextAs(ctx context.Context, acct string) (string, bool) {
	s.mu.Lock()
	if s.stopped {
		s.mu.Unlock()
		return "", false
	}
	s.asked++
	id := s.asked
	if s.reading {
		if ctx == s.reader { // the reader asks: the round that read the stream is over
			s.reading = false
			log.Printf("[live %s] the reading round ended (%d pointers read in it); waiter #%d asks", s.Name, s.read, id)
			// another conversation waiting reads on, not this one again at once: a conversation's
			// round right after its last is what the proxy refuses — 12/29 09:46:43 5d679c17, 3 s after
			// its round ended in the hand, 429 and 2 minutes, the rest of the hand read by no one; five
			// times so far, never a conversation's first round
			if p := s.pending; p != nil && len(s.waiters) > 0 {
				s.pending = nil
				if age := liveNow().Sub(p.at); s.Deadline <= 0 || age <= s.Deadline {
					w := s.waiters[0]
					s.waiters = s.waiters[1:]
					w.ch <- liveMsg{text: s.message(p), ok: true}
					s.reading, s.reader = true, w.ctx
					log.Printf("[live %s] pointer %s (prev %s) -> waiter #%d, round %d: another reads on, #%d waits", s.Name, short7(p.id), short7(p.prev), w.id, s.sent, id)
				} else {
					s.dropped++
					log.Printf("[live %s] pointer %s dropped: %.1fs old when the reading round ended, past %s (%d dropped)", s.Name, short7(p.id), age.Seconds(), s.Deadline, s.dropped)
				}
			}
		} else { // another conversation's round ended — a priming one, say: the reader reads on
			log.Printf("[live %s] waiter #%d asks while another conversation's round reads the stream: it waits", s.Name, id)
		}
	}
	if p := s.pending; p != nil && !s.reading {
		s.pending = nil
		age := liveNow().Sub(p.at)
		if s.Deadline <= 0 || age <= s.Deadline {
			msg := s.message(p)
			s.reading, s.reader = s.Stream, ctx
			log.Printf("[live %s] waiter #%d takes the pointer %s kept for it (%.1fs old), round %d", s.Name, id, short7(p.id), age.Seconds(), s.sent)
			s.mu.Unlock()
			return msg, true
		}
		s.dropped++
		log.Printf("[live %s] pointer %s dropped: %.1fs old when waiter #%d asked, past %s (%d dropped)", s.Name, short7(p.id), age.Seconds(), id, s.Deadline, s.dropped)
	}
	w := &liveWaiter{id: id, ch: make(chan liveMsg, 1), ctx: ctx, acct: acct}
	s.waiters = append(s.waiters, w)
	log.Printf("[live %s] waiter #%d waits for the next pointer (%d waiting)", s.Name, id, len(s.waiters))
	s.mu.Unlock()
	select {
	case m := <-w.ch:
		return m.text, m.ok
	case <-ctx.Done():
		s.mu.Lock()
		for i, x := range s.waiters {
			if x == w {
				s.waiters = append(s.waiters[:i], s.waiters[i+1:]...)
				s.mu.Unlock()
				log.Printf("[live %s] waiter #%d gave up its place: its conversation was ended", s.Name, id)
				return "", false
			}
		}
		s.mu.Unlock()
		m := <-w.ch // a pointer was sent in the same moment: it is not lost
		return m.text, m.ok
	}
}

// HandOn: the request of the conversation of ctx, in account acct, carrying msg (a pointer's message
// it was sent), was refused by the proxy for asking too often — msg goes at once to the conversation
// waiting longest in another account, which reads on; the refused conversation asks again for its next
// message and waits at the end of the line.  False when no conversation waits in another account: the
// refused one waits out the refusal as before.  12/30 09:48:32 the reading conversation's round ended
// after one tool, the next waiter's request was refused (429) and waited 2 minutes, the hand read by
// no one, all three waiters in one account and the other idle; the person, 12/30: 429 时立刻换账号.
func (s *LiveStream) HandOn(ctx context.Context, acct, msg string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped || acct == "" {
		return false
	}
	for i, w := range s.waiters {
		if w.acct == "" || w.acct == acct {
			continue
		}
		s.waiters = append(s.waiters[:i], s.waiters[i+1:]...)
		w.ch <- liveMsg{text: msg, ok: true}
		s.reading, s.reader = s.Stream, w.ctx
		log.Printf("[live %s] a request refused in account %s: its message goes to waiter #%d in account %s, which reads on", s.Name, short8(acct), w.id, short8(w.acct))
		return true
	}
	return false
}

// short8: an account's first 8 characters.
func short8(a string) string {
	if len(a) > 8 {
		return a[:8]
	}
	return a
}

// Stop ends the stream: the conversations waiting are told there is no next message, none is
// sent after and none is started.
func (s *LiveStream) Stop() {
	s.mu.Lock()
	s.stopped, s.pending = true, nil
	ws := s.waiters
	s.waiters = nil
	s.mu.Unlock()
	log.Printf("[live %s] Stop: %d waiting conversations told there is no next message", s.Name, len(ws))
	for _, w := range ws {
		w.ch <- liveMsg{}
	}
}
