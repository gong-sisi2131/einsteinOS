package kernel

// fdds_saz: the capture is the conversation's to fetch, not this machine's.  PC1 pushes what
// Fiddler sealed to a repository of its own (fiddler_dds send_segments.ps1 -GitRepo); this machine
// reads only the name of that repository's newest commit — `git ls-remote` over SSH, never HTTPS,
// whose handshakes hang on its lines, and never a file of it — and is the pid that times the
// decisions: no conversation is started a commit.  One conversation (RoleFddsLive, whose commands
// are its sandbox's) is forked when the first new commit comes, with the repository, the commit and
// the one before put in FddsSazTemplate's {fields}; it fetches the segments in its sandbox, finds
// this player's decision points itself and answers each with `einsteinos fdds answer <sha> <choice>`
// — many in one round, a round being one request — and asks `einsteinos fdds state` for the newest
// commit this machine has read.  An answer is timed from when this machine read its commit and
// refused past FddsShadowDeadline.  When the conversation ends, the next new commit forks another,
// no sooner than FddsSazRestart after the last.  The answers are given to FddsDigest every
// FddsMailTicks ticks (5 s).

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// FddsSazRepo is the capture's repository as SSH reaches it (git@github.com:<owner>/<name>.git);
// empty: off.
var FddsSazRepo string

// FddsSazBranch is the branch PC1 pushes to.
var FddsSazBranch = "main"

// FddsSazKey is the deploy key ls-remote uses; empty: ssh's own.
var FddsSazKey string

// FddsSazURL is the repository as the conversation fetches it in its sandbox; empty: FddsSazRepo.
var FddsSazURL string

// FddsSazEvery is the time between two reads of the newest commit.
var FddsSazEvery = time.Second

// FddsSazTimeout bounds one read.
var FddsSazTimeout = 10 * time.Second

// FddsSazRestart is the least time between two forks of the live conversation.
var FddsSazRestart = 30 * time.Second

// FddsSazTemplate is the live conversation's prompt; each {field} is put in by .format.
var FddsSazTemplate = "saz live deadline={deadline} effort={effort} last_in_time={last_in_time}\n" +
	"repo={saz_url} branch={saz_branch} sha={saz_sha} prev={saz_prev}\n" +
	"answer: einsteinos fdds answer <sha> <a tile|pong|pass>   state: einsteinos fdds state\n"

// FddsSazIdle: how long the live conversation's next message waits for a new commit before the
// conversation is ended (the hand is over, or PC1 stopped pushing)
var FddsSazIdle = 5 * time.Minute

// FddsLiveGap: the least time between two messages the kernel sends the live conversation — a
// message is a request, and the proxy answers 10 in 10 minutes for every conversation of the
// account (12/18 01:18:49 429 "默认最近10分钟内 提问10次" with 8 of ours); the conversation polls
// the repository itself between them, in its own tool calls
var FddsLiveGap = 90 * time.Second

// fddsSazKeep bounds the commits remembered for timing answers.
const fddsSazKeep = 4096

type fddsSazAnswer struct {
	sha, choice string
	at          time.Duration // from the commit's read
}

type fddsSazState struct {
	mu       sync.Mutex
	head     string               // the newest commit read
	prev     string               // the one before it
	seenAt   map[string]time.Time // when each commit was first read
	order    []string
	live     bool      // the live conversation runs
	forkedAt time.Time // its last fork
	forks    int
	reads    uint64
	fails    uint64
	lastErr  string
	inTime   int
	late     int
	refused  int                       // for commits not read
	given    string                    // the newest commit the live conversation has been given
	sentAt   time.Time                 // when the kernel last sent it a message (or forked it)
	answers  map[string]*fddsSazAnswer // since the last digest, by commit
}

var fddsSaz = fddsSazState{seenAt: map[string]time.Time{}, answers: map[string]*fddsSazAnswer{}}

var fddsSazLsRemoteFn = fddsSazLsRemote
var fddsSazNow = time.Now

// fddsSazSSH is the address taken as SSH's: git@host:path or ssh://.
func fddsSazSSH(repo string) bool {
	return strings.HasPrefix(repo, "ssh://") || (strings.Contains(repo, "@") && strings.Contains(repo, ":") && !strings.Contains(repo, "://"))
}

// FddsSazCommitArg: an argument of `einsteinos fdds answer` that names a commit — 7 hex characters
// or more — not a game's seq (two or three digits in a hand).
func FddsSazCommitArg(a string) bool {
	if len(a) < 7 || len(a) > 40 {
		return false
	}
	for _, c := range a {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// fddsSazLsRemote reads the branch's newest commit over SSH.
func fddsSazLsRemote(ctx context.Context) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, FddsSazTimeout)
	defer cancel()
	ssh := "ssh -o BatchMode=yes -o ConnectTimeout=8 -o StrictHostKeyChecking=accept-new"
	if FddsSazKey != "" {
		ssh += " -i " + FddsSazKey + " -o IdentitiesOnly=yes"
	}
	cmd := exec.CommandContext(ctx, "git", "ls-remote", FddsSazRepo, "refs/heads/"+FddsSazBranch)
	cmd.Env = append(os.Environ(), "GIT_SSH_COMMAND="+ssh, "GIT_TERMINAL_PROMPT=0")
	out, err := cmd.Output()
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok && len(ee.Stderr) > 0 {
			return "", fmt.Errorf("%v: %s", err, strings.TrimSpace(string(ee.Stderr)))
		}
		return "", err
	}
	f := strings.Fields(string(out))
	if len(f) == 0 {
		return "", fmt.Errorf("no branch %s on %s", FddsSazBranch, FddsSazRepo)
	}
	return f[0], nil
}

// FddsSazWatch reads the newest commit every FddsSazEvery until ctx is done.  An address SSH does
// not take is not read.
func FddsSazWatch(ctx context.Context) {
	if !fddsSazSSH(FddsSazRepo) {
		log.Printf("[fdds_saz] %q is not an SSH address: the capture's repository is read over SSH alone, not read", FddsSazRepo)
		return
	}
	log.Printf("[fdds_saz] the newest commit of %s (%s) read over SSH every %s; one conversation (%s) on them, its answers due %s after their commit is read",
		FddsSazRepo, FddsSazBranch, FddsSazEvery, RoleFddsLive, FddsShadowDeadline)
	go fddsSazMail(ctx)
	for {
		h, err := fddsSazLsRemoteFn(ctx)
		s := &fddsSaz
		s.mu.Lock()
		s.reads++
		if err != nil {
			s.fails++
			if e := err.Error(); e != s.lastErr {
				s.lastErr = e
				log.Printf("[fdds_saz] ls-remote: %v; again in %s", err, FddsSazEvery)
			}
		} else {
			s.lastErr = ""
		}
		s.mu.Unlock()
		if err == nil {
			fddsSazSaw(h)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(FddsSazEvery):
		}
	}
}

// fddsSazSaw takes a newest commit read: the first is what was there before; a new one is timed
// from now, and forks the live conversation when it does not run.
func fddsSazSaw(h string) {
	s := &fddsSaz
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.head == "" {
		s.head = h
		return
	}
	if h == s.head {
		return
	}
	s.prev, s.head = s.head, h
	if _, ok := s.seenAt[h]; !ok {
		s.seenAt[h] = fddsSazNow()
		s.order = append(s.order, h)
		if len(s.order) > fddsSazKeep {
			delete(s.seenAt, s.order[0])
			s.order = s.order[1:]
		}
	}
	if !s.live && (s.forks == 0 || fddsSazNow().Sub(s.forkedAt) >= FddsSazRestart) {
		s.live, s.forkedAt, s.given, s.sentAt = true, fddsSazNow(), h, time.Now()
		s.forks++
		url := FddsSazURL
		if url == "" {
			url = FddsSazRepo
		}
		prompt := fddsFormat(FddsSazTemplate, map[string]string{
			"deadline": FddsShadowDeadline.String(), "effort": os.Getenv("EINSTEINOS_FDDS_EFFORT"),
			"last_in_time": fddsSazLastIn(), "saz_url": url, "saz_branch": FddsSazBranch, "saz_sha": s.head, "saz_prev": s.prev,
		})
		go s.run(prompt, s.forks)
	}
}

// fddsSazLastIn: whether the last answer came in time, as the shadow decisions say it.
func fddsSazLastIn() string {
	fddsSh.mu.Lock()
	defer fddsSh.mu.Unlock()
	return fddsSh.lastIn
}

// fddsSazForkFn starts the live conversation.
var fddsSazForkFn = func(prompt string) (int64, error) { return ForkWithRole(prompt, ".", RoleFddsLive) }

// run holds the live conversation until it ends.
func (s *fddsSazState) run(prompt string, n int) {
	pid, err := fddsSazForkFn(prompt)
	if err != nil {
		log.Printf("[fdds_saz] live conversation %d: fork: %v", n, err)
	} else {
		log.Printf("[fdds_saz] live conversation %d is pid %d", n, pid)
		fddsWaitFn(pid)
		log.Printf("[fdds_saz] live conversation %d (pid %d) ended; the next new commit forks another, no sooner than %s after this one's fork", n, pid, FddsSazRestart)
	}
	s.mu.Lock()
	s.live = false
	s.mu.Unlock()
}

// fddsSazAnswerSha takes an answer for a commit (its sha or a prefix of 7 or more); one past its
// deadline from the commit's read, or for a commit this machine has not read, is refused.
func fddsSazAnswerSha(sha, choice string) error {
	s := &fddsSaz
	s.mu.Lock()
	defer s.mu.Unlock()
	full := ""
	for i := len(s.order) - 1; i >= 0; i-- {
		if strings.HasPrefix(s.order[i], sha) {
			full = s.order[i]
			break
		}
	}
	if full == "" {
		s.refused++
		return fmt.Errorf("commit %s: not one this machine has read", sha)
	}
	at := fddsSazNow().Sub(s.seenAt[full])
	if at > FddsShadowDeadline {
		s.late++
		fddsSazSetLastIn("no")
		return fmt.Errorf("commit %s: past its deadline (%s from its read, %.1fs)", short7(full), FddsShadowDeadline, at.Seconds())
	}
	if s.answers[full] == nil {
		s.inTime++
	}
	s.answers[full] = &fddsSazAnswer{sha: full, choice: choice, at: at}
	fddsSazSetLastIn("yes")
	log.Printf("[fdds_saz] %s: 决策 %s (%.1fs)", short7(full), choice, at.Seconds())
	return nil
}

func fddsSazSetLastIn(v string) {
	fddsSh.mu.Lock()
	fddsSh.lastIn = v
	fddsSh.mu.Unlock()
}

func short7(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}

// fddsSazMail gives the answers since the last digest to FddsDigest every FddsMailTicks ticks.
func fddsSazMail(ctx context.Context) {
	every := time.Duration(FddsMailTicks) * time.Second / FddsHz
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(every):
		}
		fddsSazFlush()
	}
}

func fddsSazFlush() {
	s := &fddsSaz
	s.mu.Lock()
	var lines []string
	for _, sha := range s.order {
		if a := s.answers[sha]; a != nil {
			lines = append(lines, fmt.Sprintf("%s: 决策 %s (%.1fs)", short7(a.sha), a.choice, a.at.Seconds()))
		}
	}
	s.answers = map[string]*fddsSazAnswer{}
	s.mu.Unlock()
	if len(lines) == 0 || FddsDigest == nil {
		return
	}
	if err := FddsDigest(fmt.Sprintf("fdds 影子决策 %d 个 (saz)", len(lines)), strings.Join(lines, "\n")+"\n"); err != nil {
		log.Printf("[fdds_saz] mail: %v", err)
	}
}

// FddsSazStat is the saz line's state, one line; empty when off.
func FddsSazStat() string {
	if FddsSazRepo == "" {
		return ""
	}
	s := &fddsSaz
	s.mu.Lock()
	defer s.mu.Unlock()
	return fmt.Sprintf("fdds_saz: %s %s head %s; %d reads, %d failed (last %q); live conversation forked %d times, running: %v; %d answers in time, %d late",
		FddsSazRepo, FddsSazBranch, short7(s.head), s.reads, s.fails, s.lastErr, s.forks, s.live, s.inTime, s.late)
}

// fddsSazStateLine: what `einsteinos fdds state` says of the capture's commits, as the prompt's
// {fields} were put in at the fork, now — the newest commit read, the one before, how long ago it
// was read, the deadline and whether the last answer came in time; empty when off.
func fddsSazStateLine() string {
	if FddsSazRepo == "" {
		return ""
	}
	s := &fddsSaz
	s.mu.Lock()
	head, prev, age := s.head, s.prev, time.Duration(0)
	if t, ok := s.seenAt[head]; ok {
		age = fddsSazNow().Sub(t)
	}
	s.mu.Unlock()
	return fmt.Sprintf(" saz_sha=%s saz_prev=%s saz_read=%.1fs_ago deadline=%s last_in_time=%s",
		head, prev, age.Seconds(), FddsShadowDeadline, fddsSazLastIn())
}

// FddsSazStatForTest: the answers taken, in time and late, and refused for commits not read
func FddsSazStatForTest() [3]int {
	s := &fddsSaz
	s.mu.Lock()
	defer s.mu.Unlock()
	return [3]int{s.inTime, s.late, s.refused}
}

// FddsLiveNext is the live conversation's next message after a round: it waits until this machine
// has read a commit newer than the one the conversation was last given and is that commit's state
// line (the .format fields as they are now) — never an empty Continue: 12/18 01:11 a55753b4 was sent
// "这一轮没有工具调用" three times and answered "收到，待命中" three times, three requests for nothing.
// "" when no new commit comes within FddsSazIdle.
func FddsLiveNext() string {
	until := time.Now().Add(FddsSazIdle)
	for {
		s := &fddsSaz
		s.mu.Lock()
		h := s.head
		fresh := h != "" && h != s.given && time.Since(s.sentAt) >= FddsLiveGap
		if fresh {
			s.given, s.sentAt = h, time.Now()
		}
		s.mu.Unlock()
		if fresh {
			return strings.TrimSpace(fddsSazStateLine())
		}
		if time.Now().After(until) {
			return ""
		}
		time.Sleep(100 * time.Millisecond)
	}
}
