package kernel

// fdds_saz: the capture is the conversation's to fetch, not this machine's.  PC1 pushes what
// Fiddler sealed to a repository of its own (fiddler_dds send_segments.ps1 -GitRepo); this machine
// reads only the name of that repository's newest commit — `git ls-remote` over SSH, never HTTPS,
// whose handshakes hang on this machine's lines, and never a file of it — and on each new commit
// forks a decision conversation (spawn_judge_fdds, whose commands are its sandbox's:
// RoleRunsInSandbox) with the commit and the one the last decision covered put in
// FddsSazTemplate's {fields}.  The conversation fetches the segments between the two in its
// sandbox, decides, and answers with `einsteinos fdds answer <seq> <choice>` within
// FddsShadowDeadline.  One decision is open at a time: the commits pushed while it is open are the
// next one's range.  The decisions, as they end, are given to FddsDigest every FddsMailTicks ticks
// (5 s), not one mail each.

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
)

// FddsSazRepo is the capture's repository as SSH reaches it (git@github.com:<owner>/<name>.git);
// empty: no decision is started from it.
var FddsSazRepo string

// FddsSazBranch is the branch PC1 pushes to.
var FddsSazBranch = "main"

// FddsSazKey is the deploy key ls-remote uses; empty: ssh's own.
var FddsSazKey string

// FddsSazURL is the repository as the conversation fetches it in its sandbox, over the sandbox's
// network; empty: FddsSazRepo.
var FddsSazURL string

// FddsSazEvery is the time between two reads of the newest commit.
var FddsSazEvery = time.Second

// FddsSazTimeout bounds one read.
var FddsSazTimeout = 10 * time.Second

// FddsSazTemplate is the decision conversation's prompt; each {field} is put in by .format.
var FddsSazTemplate = "saz seq={seq} deadline={deadline} effort={effort} last_in_time={last_in_time}\n" +
	"repo={saz_url} branch={saz_branch} sha={saz_sha} prev={saz_prev}\n" +
	"answer: einsteinos fdds answer {seq} <a tile|pong|pass>   state: einsteinos fdds state\n"

// fddsSazSeqBase keeps a saz decision's seq apart from the game's seqs (fdds_shadow.go).
const fddsSazSeqBase = 1000000

type fddsSazState struct {
	mu        sync.Mutex
	head      string // the newest commit read
	done      string // the commit the last decision covered up to
	open      bool
	n         int
	reads     uint64
	fails     uint64
	lastErr   string
	decisions map[int]*fddsDecision
	ended     []string // lines of the decisions over since the last digest
}

var fddsSaz = fddsSazState{decisions: map[int]*fddsDecision{}}

var fddsSazLsRemoteFn = fddsSazLsRemote

// fddsSazSSH is the address taken as SSH's: git@host:path or ssh://.
func fddsSazSSH(repo string) bool {
	return strings.HasPrefix(repo, "ssh://") || (strings.Contains(repo, "@") && strings.Contains(repo, ":") && !strings.Contains(repo, "://"))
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

// FddsSazWatch reads the newest commit every FddsSazEvery and starts a decision on each new one;
// it returns when ctx is done.  An address SSH does not take is not read.
func FddsSazWatch(ctx context.Context) {
	if !fddsSazSSH(FddsSazRepo) {
		log.Printf("[fdds_saz] %q is not an SSH address: the capture's repository is read over SSH alone, not read", FddsSazRepo)
		return
	}
	log.Printf("[fdds_saz] the newest commit of %s (%s) read over SSH every %s; each new one a decision of %s, fetched in its sandbox",
		FddsSazRepo, FddsSazBranch, FddsSazEvery, FddsShadowDeadline)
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

// fddsSazSaw takes a newest commit read: the first is where the decisions start from; a new one
// starts a decision when none is open.
func fddsSazSaw(h string) {
	s := &fddsSaz
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.head == "" {
		s.head, s.done = h, h
		return
	}
	s.head = h
	s.startLocked()
}

// startLocked (under s.mu) forks the next decision over done..head, if there is one to make.
func (s *fddsSazState) startLocked() {
	if s.open || s.head == s.done {
		return
	}
	s.n++
	seq, prev, sha := fddsSazSeqBase+s.n, s.done, s.head
	s.done, s.open = sha, true
	d := &fddsDecision{Seq: seq, Kind: "saz", Started: time.Now(), closed: make(chan struct{})}
	s.decisions[seq] = d
	url := FddsSazURL
	if url == "" {
		url = FddsSazRepo
	}
	prompt := fddsFormat(FddsSazTemplate, map[string]string{
		"seq": strconv.Itoa(seq), "deadline": FddsShadowDeadline.String(), "effort": os.Getenv("EINSTEINOS_FDDS_EFFORT"),
		"last_in_time": fddsSazLastIn(), "saz_url": url, "saz_branch": FddsSazBranch, "saz_sha": sha, "saz_prev": prev,
	})
	go s.run(d, prev, sha, prompt)
}

// fddsSazLastIn: whether the previous decision answered in time, as the shadow decisions say it.
func fddsSazLastIn() string {
	fddsSh.mu.Lock()
	defer fddsSh.mu.Unlock()
	return fddsSh.lastIn
}

// run holds a decision's conversation to its deadline, then starts the next one.
func (s *fddsSazState) run(d *fddsDecision, prev, sha, prompt string) {
	if pid, err := fddsForkFn(prompt); err != nil {
		log.Printf("[fdds_saz] decision %d: fork: %v", d.Seq-fddsSazSeqBase, err)
	} else {
		s.mu.Lock()
		d.pid = pid
		s.mu.Unlock()
		done := make(chan struct{})
		go func() { fddsWaitFn(pid); close(done) }()
		select {
		case <-done:
		case <-time.After(FddsShadowDeadline - time.Since(d.Started)):
			fddsKillFn(pid)
		}
	}
	s.mu.Lock()
	d.InTime = d.Answer != "" && d.AnswerAt <= FddsShadowDeadline
	fddsSh.mu.Lock() // said to the next decision, which starts below
	if d.InTime {
		fddsSh.lastIn = "yes"
	} else {
		fddsSh.lastIn = "no"
	}
	fddsSh.mu.Unlock()
	in := "超时"
	if d.InTime {
		in = fmt.Sprintf("%.1fs", d.AnswerAt.Seconds())
	}
	ans := d.Answer
	if ans == "" {
		ans = "-"
	}
	line := fmt.Sprintf("#%d %s..%s: 决策 %s (%s)", d.Seq-fddsSazSeqBase, short7(prev), short7(sha), ans, in)
	s.ended = append(s.ended, line)
	delete(s.decisions, d.Seq)
	s.open = false
	s.startLocked()
	s.mu.Unlock()
	log.Printf("[fdds_saz] %s", line)
	close(d.closed)
}

func short7(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}

// fddsSazAnswer takes a saz decision's answer; one after its deadline is refused.
func fddsSazAnswer(seq int, choice string) error {
	s := &fddsSaz
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.decisions[seq]
	if d == nil {
		return fmt.Errorf("no decision %d open", seq)
	}
	at := time.Since(d.Started)
	if at > FddsShadowDeadline {
		return fmt.Errorf("decision %d: past its deadline (%s)", seq, FddsShadowDeadline)
	}
	d.Answer, d.AnswerAt = choice, at
	return nil
}

// fddsSazMail gives the decisions over to FddsDigest every FddsMailTicks ticks.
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
	lines := s.ended
	s.ended = nil
	s.mu.Unlock()
	if len(lines) == 0 || FddsDigest == nil {
		return
	}
	if err := FddsDigest(fmt.Sprintf("fdds 影子决策 %d 个 (saz)", len(lines)), strings.Join(lines, "\n")+"\n"); err != nil {
		log.Printf("[fdds_saz] mail: %v", err)
	}
}

// FddsSazStat is the saz decisions' state, one line; empty when off.
func FddsSazStat() string {
	if FddsSazRepo == "" {
		return ""
	}
	s := &fddsSaz
	s.mu.Lock()
	defer s.mu.Unlock()
	return fmt.Sprintf("fdds_saz: %s %s head %s; %d reads, %d failed (last %q); %d decisions, open: %v",
		FddsSazRepo, FddsSazBranch, short7(s.head), s.reads, s.fails, s.lastErr, s.n, s.open)
}
