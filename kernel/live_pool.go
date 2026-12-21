package kernel

// live_pool: a stream of pointers — a repository's commits, a bus's frames, whatever the owner
// watches — answered within a deadline by a pool of conversations that are started BEFORE the
// stream's activity, each given a sample of the stream in its sandbox and a message to build, there,
// its own tools and its own templates from it.  What a stream is, what its sample is and what the
// conversations are told are the owner's CONFIG (LiveStream's fields: files, .format templates); this
// file knows none of them — not a game, not a capture, not a tile — so that what is watched next
// (apollo cyber's channels, say) is a new sample and new templates, and no new kernel code.

import (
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
	Deadline time.Duration
	// Fields are the owner's {fields} for the templates (the stream's address, its branch, …)
	Fields func() map[string]string

	// ForkFn starts a conversation with a prompt and files; WaitFn returns when it has ended. Nil:
	// ForkWithRole on Role, and the kernel's wait for the pid.
	ForkFn func(prompt string, files []ForkFile) (int64, error)
	WaitFn func(pid int64)

	mu    sync.Mutex
	live  int // conversations started and not ended
	forks int
}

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
	if missing < 0 {
		missing = 0
	}
	s.live += missing
	s.mu.Unlock()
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
	s.mu.Lock()
	s.live--
	s.mu.Unlock()
}

// Stat is the pool's state, one line.
func (s *LiveStream) Stat() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return fmt.Sprintf("live %s: %d of %d conversations, %d started", s.Name, s.live, s.N, s.forks)
}
