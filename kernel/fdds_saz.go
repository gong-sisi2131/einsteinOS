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
// at once — the request window is api_throttle's, measured from the proxy.  The answers are given to FddsDigest every
// FddsMailTicks ticks (5 s).

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// FddsSazRepo is the capture's repository as SSH reaches it (git@github.com:<owner>/<name>.git);
// empty: off.
var FddsSazRepo string

// FddsSazBranch is the branch PC1 pushes to.
var FddsSazBranch = "main"

// FddsSazHandRef: the branch PC1's sender moves only with a commit whose segment carries the hand
// (fiddler_dds send_segments.ps1, Test-Hand); read in place of FddsSazBranch when the repository has it
var FddsSazHandRef = "hand"

// FddsSazKey is the deploy key ls-remote uses; empty: ssh's own.
var FddsSazKey string

// FddsSazURL is the repository as the conversation fetches it in its sandbox; empty: FddsSazRepo.
var FddsSazURL string

// FddsSazEvery is the time between two reads of the newest commit.
var FddsSazEvery = time.Second

// FddsSazTimeout bounds one read.
var FddsSazTimeout = 10 * time.Second

// FddsSazTemplate is the live conversation's prompt; each {field} is put in by .format.
var FddsSazTemplate = "saz live deadline={deadline} effort={effort} last_in_time={last_in_time}\n" +
	"repo={saz_url} branch={saz_branch} sha={saz_sha} prev={saz_prev}\n" +
	"decoder={decoder} sha256={decoder_sha256} usage: fddsgame [-watch <duration>] [-choice <a tile|pong|pass>] [-deadline {deadline}] REPOSITORY\n" +
	"answer: fddsgame -choice <a tile|pong|pass> REPOSITORY (its line's answered=; to branch {answer_branch})\n" +
	FddsLayerHints

// FddsSazContinueTemplate is the message the live conversation is sent when its round is over and
// the hand is not: the newest commit and the one before it, the deadline and whether the last
// answer came in time, each {field} put in by .format as the prompt's are.  The conversation goes on
// from the commit it is told of, the older ones' decisions past their deadline being no answer
// (fddsgame's " expired") — 12/21 16:37-16:40 three conversations each ended after one round
// (round 1 of fdds_live over) and a decision came to no one between the end of one and the fork of
// the next, nine of some sixteen answered.
var FddsSazContinueTemplate = "saz live round={round} deadline={deadline} effort={effort} last_in_time={last_in_time}\n" +
	"repo={saz_url} branch={saz_branch} sha={saz_sha} prev={saz_prev}\n"

// fddsSazContinuePoll is the time between two looks at the newest commit while a round waits.
var fddsSazContinuePoll = 100 * time.Millisecond

// FddsSazContinue is the live conversation's next message: it waits until a commit newer than the
// one the conversation was last told of has been read, and returns the message that tells it —
// FddsSazContinueTemplate with that commit and the one before.  It returns false when the hand is
// over — no new commit for three deadlines, as fddsSazReap takes it, or no live conversation — and
// the conversation ends as before: the next new commit forks the next.
func FddsSazContinue() (string, bool) {
	s := &fddsSaz
	for {
		s.mu.Lock()
		if s.live && s.head != "" && s.head != s.told {
			s.told = s.head
			s.rounds++
			url := FddsSazURL
			if url == "" {
				url = FddsSazRepo
			}
			msg := fddsFormat(FddsSazContinueTemplate, map[string]string{
				"round": fmt.Sprint(s.rounds + 1), "deadline": FddsShadowDeadline.String(), "effort": os.Getenv("EINSTEINOS_FDDS_EFFORT"),
				"last_in_time": fddsSazLastIn(), "saz_url": url, "saz_branch": FddsSazBranch, "saz_sha": s.head, "saz_prev": s.prev,
			})
			s.mu.Unlock()
			return msg, true
		}
		over := !s.live || s.reaped || (!s.newAt.IsZero() && fddsSazNow().Sub(s.newAt) >= 3*FddsShadowDeadline)
		s.mu.Unlock()
		if over {
			return "", false
		}
		time.Sleep(fddsSazContinuePoll)
	}
}

// FddsSazDecoder and FddsSazDecoderSHA256: the capture's reader — cmd/fddsgame, Go as the kernel,
// built static for linux/amd64 and pinned by its commit on the branch fdds-bin — which reads the
// repository's incremental segments in their order and says the hand at the newest one, the decision
// pending, a hint (greedy=) that it never pushes and the line of linux1's newest layer for the commit
// (layer=, fdds_layers.go; - until pushed) — the answer is the conversation's -choice; put in the prompt by .format, so a conversation fetches and
// runs it and does not write a reader: 12/18 02:53-02:58 e6a5cacc and 1b6e800b spent 26 and 11 tool
// calls, 3 and 2 minutes, before one answer each, past its deadline
var FddsSazDecoder = "https://raw.githubusercontent.com/gong-sisi2131/einsteinOS/7583f60baf80bbc19b156f0b33a909ccf385a1bc/fddsgame"
var FddsSazDecoderSHA256 = "14ccbdc1d38c9a83b668f90572f539d7988d25c6fc03d205320ae7acb6950f1b"

// FddsSazAnswerBranch: the branch of the capture's repository the live conversation pushes its
// answers to, one commit an answer ("<sha> <choice>"), mailed from there by the repository's Action
// (answer-mail.yml) — the conversation's sandbox has no einsteinos and no way to this machine but
// GitHub: 12/18 03:31 3c2437e0, its `einsteinos fdds answer` not found there, pushed its answer to
// main, and PC1's next pushes were refused (fetch first, cannot lock ref)
var FddsSazAnswerBranch = "answers"

// fddsSazKeep bounds the commits remembered for timing answers.
const fddsSazKeep = 4096

type fddsSazAnswer struct {
	sha, choice string
	at          time.Duration // from the commit's read
}

type fddsSazState struct {
	mu          sync.Mutex
	head        string               // the newest commit read
	prev        string               // the one before it
	seenAt      map[string]time.Time // when each commit was first read
	order       []string
	live        bool      // the live conversation runs
	forkedAt    time.Time // its last fork
	forks       int
	reads       uint64
	fails       uint64
	lastErr     string
	inTime      int
	late        int
	refused     int                       // for commits not read
	missed      int                       // commits whose deadline passed with no answer
	settled     map[string]bool           // answered, or their deadline passed
	missedSince []string                  // missed since the last digest
	answers     map[string]*fddsSazAnswer // since the last digest, by commit
	livePid     int64                     // the live conversation
	newAt       time.Time                 // when the newest commit was first read
	reaped      bool                      // the live conversation was ended for the hand being over
	told        string                    // the newest commit the live conversation was told of: in its prompt, or by FddsSazContinue
	mainSha     string                    // the capture branch\'s newest commit read: the lobby\'s, with no hand yet
	mainSeenAt  map[string]time.Time      // the capture branch's commits read, when: an answer may name one (its decoder reads main)
	mainOrder   []string                  // mainSeenAt's, oldest first, fddsSazKeep at most
	readLast    time.Duration             // the last ls-remote\'s time
	readMax     time.Duration             // the longest since the last status line
	rounds      int                       // the messages it was sent after its prompt
}

var fddsSaz = fddsSazState{seenAt: map[string]time.Time{}, answers: map[string]*fddsSazAnswer{}, settled: map[string]bool{}}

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
	ssh := FddsSazSSHCommand()
	if FddsSazKey != "" {
		ssh += " -i " + FddsSazKey + " -o IdentitiesOnly=yes"
	}
	cmd := exec.CommandContext(ctx, "git", "ls-remote", FddsSazRepo, "refs/heads/"+FddsSazBranch, "refs/heads/"+FddsSazHandRef, "refs/heads/"+FddsSazAnswerBranch)
	cmd.Env = append(os.Environ(), "GIT_SSH_COMMAND="+ssh, "GIT_TERMINAL_PROMPT=0")
	out, err := cmd.Output()
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok && len(ee.Stderr) > 0 {
			return "", fmt.Errorf("%v: %s", err, strings.TrimSpace(string(ee.Stderr)))
		}
		return "", err
	}
	refs := map[string]string{}
	for _, l := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if f := strings.Fields(l); len(f) == 2 {
			refs[f[1]] = f[0]
		}
	}
	fddsSazMain(refs["refs/heads/"+FddsSazBranch]) // the stream is up when the branch moves, hand or none
	fddsSazAnswersTip(refs["refs/heads/"+FddsSazAnswerBranch], ssh)
	// the hand's ref alone: it moves only with a commit carrying the hand, so the lobby's heartbeats
	// start and keep no conversation (12/18 08:10-08:36); with no hand dealt yet there is none, and
	// nothing is read — main is no stand-in: 08:41:42 the hand ref not made yet, main's lobby commits
	// forked a conversation while the player chose a mode
	if h := refs["refs/heads/"+FddsSazHandRef]; h != "" {
		return h, nil
	}
	if refs["refs/heads/"+FddsSazBranch] == "" {
		return "", fmt.Errorf("no branch %s on %s", FddsSazBranch, FddsSazRepo)
	}
	return "", nil // no hand yet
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
	if err := FddsSazStartPool(); err != nil {
		log.Printf("[fdds_saz] %v: no pool, one conversation a hand as before", err)
	}
	defer fddsSazStopPool()
	// no mail from here: the answers are mailed, with their time, by the repository's Action on
	// each push to {answer_branch} (answer-mail.yml), and this machine no longer sees them — 12/18
	// 04:3x it mailed "N 个提交到期无答案（超时）" every 5 s, a mailbox of failures, for commits whose
	// answers it was never to see
	for tick := 1; ; tick++ {
		t0 := time.Now()
		h, err := fddsSazLsRemoteFn(ctx)
		took := time.Since(t0)
		s := &fddsSaz
		s.mu.Lock()
		s.reads++
		s.readLast = took
		if took > s.readMax {
			s.readMax = took
		}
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
		if err == nil && h != "" {
			fddsSazSaw(h)
		}
		fddsSazSweep()
		fddsSazReap()
		fddsLayerTick() // a hand over: the next layer is made, on this machine, before the next
		if tick%10 == 0 {
			log.Print(fddsSazStatusLine())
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
		if p := fddsSazPool; p != nil {
			p.Seed(h) // what was there before: the prev of the first commit of a hand
		}
		return
	}
	if h == s.head {
		return
	}
	gap := time.Duration(0)
	if !s.newAt.IsZero() {
		gap = fddsSazNow().Sub(s.newAt)
	}
	s.prev, s.head = s.head, h
	s.newAt = fddsSazNow()
	log.Printf("[fdds_saz] commit %s read (prev %s, %.1fs after it)", short7(h), short7(s.prev), gap.Seconds())
	if _, ok := s.seenAt[h]; !ok {
		s.seenAt[h] = fddsSazNow()
		s.order = append(s.order, h)
		if len(s.order) > fddsSazKeep {
			delete(s.seenAt, s.order[0])
			delete(s.settled, s.order[0])
			s.order = s.order[1:]
		}
	}
	// the newest layer's line for it, computed here and pushed for the decoder (fdds_layers.go)
	fddsLayerSaw(h)
	if p := fddsSazPool; p != nil { // the pool: this commit is the pointer one waiting conversation is sent
		p.Dispatch(h)
		p.Ensure() // and one started for each that ended
		return
	}
	if !s.live { // no writer alive: the next takes over at this commit (the request window is api_throttle's)
		s.live, s.forkedAt = true, fddsSazNow()
		s.forks++
		s.told, s.rounds = s.head, 0
		url := FddsSazURL
		if url == "" {
			url = FddsSazRepo
		}
		fields := map[string]string{
			"deadline": FddsShadowDeadline.String(), "effort": os.Getenv("EINSTEINOS_FDDS_EFFORT"),
			"last_in_time": fddsSazLastIn(), "saz_url": url, "saz_branch": FddsSazBranch, "saz_sha": s.head, "saz_prev": s.prev,
			"decoder": FddsSazDecoder, "decoder_sha256": FddsSazDecoderSHA256,
			"answer_branch": FddsSazAnswerBranch,
		}
		for k, v := range fddsLayerFields() {
			fields[k] = v
		}
		prompt := fddsFormat(FddsSazTemplate, fields)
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
		s.mu.Lock()
		s.livePid, s.reaped = pid, false
		s.mu.Unlock()
		fddsWaitFn(pid)
		log.Printf("[fdds_saz] live conversation %d (pid %d) ended; the next new commit forks the next", n, pid)
	}
	s.mu.Lock()
	s.live, s.livePid = false, 0
	s.mu.Unlock()
}

// fddsSazAnswers: the answers branch as this machine last read it, and the answer commits taken.
var fddsSazAnswers struct {
	mu       sync.Mutex
	tip      string          // the branch's newest commit, as the last ls-remote said it
	seeded   bool            // the answers there before this machine's start, taken as seen, not counted
	fetching bool            // a fetch of the branch runs
	seen     map[string]bool // answer commits taken
	byKernel map[string]bool // the commits answered by the kernel's own take: read back, not taken twice
}

// fddsSazAnswersDir is where the answers branch is fetched to: beside the layers, or in the temp dir.
func fddsSazAnswersDir() string {
	if FddsLayersDir != "" {
		return FddsLayersDir + ".answers"
	}
	return filepath.Join(os.TempDir(), "fdds_answers")
}

// fddsSazAnswersTip, at each read: the answers branch moved — fetched in the background, and each new
// answer commit ("<sha> <choice>", as the decoder's -choice writes it) taken for its commit, against
// the deadline from this machine's read of it.  The live conversation runs in its sandbox and pushes
// there; the kernel took an answer only from `einsteinos fdds answer` on this machine (spawn.go): 12/29
// 06:46-06:48 1cf627c0 pushed 8 answers for the hand's 30 commits, and the status said 0 in time and
// 30 with none.
func fddsSazAnswersTip(tip, ssh string) {
	a := &fddsSazAnswers
	a.mu.Lock()
	if tip == "" || tip == a.tip || a.fetching {
		a.mu.Unlock()
		return
	}
	a.fetching = true
	a.mu.Unlock()
	go func() {
		taken, err := fddsSazAnswersFetch(tip, ssh)
		a.mu.Lock()
		a.fetching = false
		if err == nil {
			a.tip = tip
		}
		a.mu.Unlock()
		if err != nil {
			log.Printf("[fdds_saz] the answers branch at %s: %v", short7(tip), fddsTail(err.Error(), 160))
		} else if taken > 0 {
			log.Printf("[fdds_saz] the answers branch at %s: %d answer(s) taken", short7(tip), taken)
		}
	}()
}

// fddsSazAnswersFetch fetches the answers branch's newest commits and takes each not taken before;
// on the first fetch the ones there are seen, none taken (this machine read none of their commits).
func fddsSazAnswersFetch(tip, ssh string) (int, error) {
	dir := fddsSazAnswersDir()
	if _, err := os.Stat(filepath.Join(dir, "HEAD")); err != nil {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return 0, err
		}
		if out, err := exec.Command("git", "init", "-q", "--bare", dir).CombinedOutput(); err != nil {
			return 0, fmt.Errorf("git init: %v %s", err, out)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	f := exec.CommandContext(ctx, "git", "-C", dir, "fetch", "-q", "--depth", "60", FddsSazRepo, "+refs/heads/"+FddsSazAnswerBranch+":refs/heads/answers")
	f.Env = append(os.Environ(), "GIT_SSH_COMMAND="+ssh, "GIT_TERMINAL_PROMPT=0")
	if out, err := f.CombinedOutput(); err != nil {
		return 0, fmt.Errorf("fetch: %v %s", err, strings.TrimSpace(string(out)))
	}
	out, err := exec.Command("git", "-C", dir, "log", "--format=%H %s", "-60", "refs/heads/answers").Output()
	if err != nil {
		return 0, fmt.Errorf("log: %v", err)
	}
	a := &fddsSazAnswers
	a.mu.Lock()
	if a.seen == nil {
		a.seen = map[string]bool{}
	}
	seeding := !a.seeded
	a.seeded = true
	var fresh [][2]string
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	for i := len(lines) - 1; i >= 0; i-- { // oldest first
		f := strings.Fields(lines[i])
		if len(f) < 3 || a.seen[f[0]] {
			continue
		}
		a.seen[f[0]] = true
		if a.byKernel[fddsSazFullSha(f[1])] { // fddsSaz.mu inside fddsSazAnswers.mu, never the other way
			continue // the kernel's own, put there by fddsSazAnswerPush
		}
		if !seeding && FddsSazCommitArg(f[1]) {
			fresh = append(fresh, [2]string{f[1], f[2]})
		}
	}
	a.mu.Unlock()
	taken := 0
	for _, x := range fresh {
		if err := fddsSazAnswerSha(x[0], x[1]); err != nil {
			log.Printf("[fdds_saz] an answer on %s not taken: %v", FddsSazAnswerBranch, err)
			continue
		}
		taken++
	}
	return taken, nil
}

// fddsSazAnswerPushFn puts an answer the kernel took (`einsteinos fdds answer`, from the live
// conversation's text) on the answers branch, in the background (a test's own).
var fddsSazAnswerPushFn = func(sha, choice string) { go fddsSazAnswerPush(sha, choice) }

// fddsSazAnswerPushMu: one push at a time, in the one checkout.
var fddsSazAnswerPushMu sync.Mutex

// fddsSazAnswerRunFn runs the decoder's -choice in a checkout of the commit, and says what it said.
var fddsSazAnswerRunFn = func(dir, choice string, env []string) (string, error) {
	dec := fddsLayerDecoderHere()
	if dec == "-" {
		return "", fmt.Errorf("no decoder on this machine")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	// the kernel judged the deadline from its own read of the commit; the decoder's own, from PC1's
	// commit time, is not judged again here
	cmd := exec.CommandContext(ctx, dec, fddsSazAnswerArgs(choice, dir)...)
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

// fddsSazAnswerPush puts an answer the kernel took on the answers branch, as the decoder's -choice
// does, so PC1 reads it as it reads the others: the commit (its sha, depth 1) checked out on this
// machine and the decoder built here run with -choice in it — the same subject, decision, advice and
// state lines, the same one answer a decision — pushed with this machine's key.  Taken and not put
// there, an answer reached no one: 12/18 01:11 a55753b4's written answer was taken and PC1, reading
// the answers branch, never saw it.
func fddsSazAnswerPush(sha, choice string) {
	full := fddsSazFullSha(sha)
	if full == "" {
		return
	}
	fddsSazAnswers.mu.Lock()
	if fddsSazAnswers.byKernel == nil {
		fddsSazAnswers.byKernel = map[string]bool{}
	}
	fddsSazAnswers.byKernel[full] = true // read back from the branch, it is not taken twice
	fddsSazAnswers.mu.Unlock()
	fddsSazAnswerPushMu.Lock()
	defer fddsSazAnswerPushMu.Unlock()
	t0 := time.Now()
	dir := fddsSazAnswersDir() + ".push"
	ssh := FddsSazSSHCommand()
	if FddsSazKey != "" {
		ssh += " -i " + FddsSazKey + " -o IdentitiesOnly=yes"
	}
	env := append(os.Environ(), "GIT_SSH_COMMAND="+ssh, "GIT_TERMINAL_PROMPT=0")
	git := func(timeout time.Duration, a ...string) error {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, a...)...)
		cmd.Env = env
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("git %s: %v %s", a[0], err, fddsTail(strings.TrimSpace(string(out)), 160))
		}
		return nil
	}
	if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
		os.RemoveAll(dir)
		if err := os.MkdirAll(dir, 0o755); err == nil {
			err = git(time.Minute, "init", "-q")
		}
		if err := git(time.Minute, "remote", "add", "origin", FddsSazRepo); err != nil {
			log.Printf("[fdds_saz] %s %s: not put on %s: %v", short7(full), choice, FddsSazAnswerBranch, err)
			return
		}
	}
	if err := git(time.Minute, "fetch", "-q", "--depth", "1", "origin", full); err != nil {
		log.Printf("[fdds_saz] %s %s: not put on %s: %v", short7(full), choice, FddsSazAnswerBranch, err)
		return
	}
	if err := git(time.Minute, "checkout", "-q", "-f", "--detach", full); err != nil {
		log.Printf("[fdds_saz] %s %s: not put on %s: %v", short7(full), choice, FddsSazAnswerBranch, err)
		return
	}
	out, err := fddsSazAnswerRunFn(dir, choice, env)
	if err != nil {
		log.Printf("[fdds_saz] %s %s: not put on %s: %v %s", short7(full), choice, FddsSazAnswerBranch, err, fddsTail(out, 160))
		return
	}
	// put there only when the decoder says so — answered=pushed or already — not when it ran: 12/29
	// 10:15-10:18 26 runs were logged as put on answers, the decoder answering none (a checkout was
	// only read), and the line it wrote ended with its state, no answered=
	_, said, _ := strings.Cut(out, " answered=")
	said = strings.TrimSpace(said)
	if !strings.HasPrefix(said, "pushed ") && !strings.HasPrefix(said, "already ") {
		if said == "" {
			said = "no answer: " + fddsTail(out, 120)
		}
		log.Printf("[fdds_saz] %s %s: not put on %s: the decoder said %s", short7(full), choice, FddsSazAnswerBranch, said)
		return
	}
	log.Printf("[fdds_saz] %s %s: on %s in %.1fs (%s)", short7(full), choice, FddsSazAnswerBranch, time.Since(t0).Seconds(), said)
}

// fddsSazFullSha: the commit read whose sha begins with sha, "" for none.
func fddsSazFullSha(sha string) string {
	s := &fddsSaz
	s.mu.Lock()
	defer s.mu.Unlock()
	full, _ := fddsSazReadLocked(sha)
	return full
}

// fddsSazReadLocked: the commit read — of the hand's ref, else of the capture's branch — whose sha
// begins with sha, and when it was read; "" for none.  An answer may name main's: the live
// conversation's decoder reads main, ahead of the hand's ref by the pushes that moved main alone —
// 12/29 09:46:19 5d679c17 answered 77aeb9f, main's newest, and was refused as a commit not read.
// fddsSaz.mu held.
func fddsSazReadLocked(sha string) (string, time.Time) {
	s := &fddsSaz
	for i := len(s.order) - 1; i >= 0; i-- {
		if strings.HasPrefix(s.order[i], sha) {
			return s.order[i], s.seenAt[s.order[i]]
		}
	}
	for i := len(s.mainOrder) - 1; i >= 0; i-- {
		if strings.HasPrefix(s.mainOrder[i], sha) {
			return s.mainOrder[i], s.mainSeenAt[s.mainOrder[i]]
		}
	}
	return "", time.Time{}
}

// fddsSazAnswerSha takes an answer for a commit (its sha or a prefix of 7 or more); one past its
// deadline from the commit's read, or for a commit this machine has not read, is refused.
func fddsSazAnswerSha(sha, choice string) error {
	s := &fddsSaz
	s.mu.Lock()
	known, _ := fddsSazReadLocked(sha)
	s.mu.Unlock()
	if known == "" {
		// a commit of the capture's this machine has not read yet — the conversation's fetch came to it
		// within the second between two reads here (12/30 02:27:06 7f93b0f refused): found by its sha
		// in the mirror, it is read now and timed from now
		if full, ok := fddsSazLearnFn(sha); ok {
			s.mu.Lock()
			if s.mainSeenAt == nil {
				s.mainSeenAt = map[string]time.Time{}
			}
			if _, seen := s.mainSeenAt[full]; !seen {
				s.mainSeenAt[full] = fddsSazNow()
				s.mainOrder = append(s.mainOrder, full)
			}
			s.mu.Unlock()
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	full, readAt := fddsSazReadLocked(sha)
	if full == "" {
		s.refused++
		return fmt.Errorf("commit %s: not one this machine has read", sha)
	}
	at := fddsSazNow().Sub(readAt)
	if at > FddsShadowDeadline {
		s.late++
		fddsSazSetLastIn("no")
		return fmt.Errorf("commit %s: past its deadline (%s from its read, %.1fs)", short7(full), FddsShadowDeadline, at.Seconds())
	}
	if s.answers[full] == nil {
		s.inTime++
	}
	s.answers[full] = &fddsSazAnswer{sha: full, choice: choice, at: at}
	if s.settled == nil {
		s.settled = map[string]bool{}
	}
	s.settled[full] = true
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
	fddsSazSweep()
	s := &fddsSaz
	s.mu.Lock()
	var lines []string
	for _, sha := range s.order {
		if a := s.answers[sha]; a != nil {
			lines = append(lines, fmt.Sprintf("%s: 决策 %s (%.1fs)", short7(a.sha), a.choice, a.at.Seconds()))
		}
	}
	s.answers = map[string]*fddsSazAnswer{}
	if len(s.missedSince) > 0 {
		lines = append(lines, fmt.Sprintf("%d 个提交到期无答案（超时）: %s", len(s.missedSince), strings.Join(s.missedSince, " ")))
		s.missedSince = nil
	}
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
	return fmt.Sprintf("fdds_saz: %s %s head %s; %d reads, %d failed (last %q); live conversation forked %d times, running: %v; %d answers in time, %d late, %d commits past their deadline with none",
		FddsSazRepo, FddsSazBranch, short7(s.head), s.reads, s.fails, s.lastErr, s.forks, s.live, s.inTime, s.late, s.missed)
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

// fddsSazSweep: each commit whose deadline has passed with no answer is the kernel's own record of
// it — no answer (timed out) — counted, mailed and said to the next answer as last_in_time=no, as
// DDS's reader is told requested_deadline_missed and the data goes on: the writer is not ended for it
func fddsSazSweep() {
	s := &fddsSaz
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.settled == nil {
		s.settled = map[string]bool{}
	}
	now := fddsSazNow()
	missed := false
	for _, sha := range s.order {
		if s.settled[sha] || now.Sub(s.seenAt[sha]) <= FddsShadowDeadline {
			continue
		}
		s.settled[sha] = true
		s.missed++
		s.missedSince = append(s.missedSince, short7(sha))
		missed = true
	}
	if missed {
		fddsSazSetLastIn("no")
	}
}

// fddsSazReap: the hand is over when no new commit has come for three deadlines (PC1 pushes only
// while the game socket moves), and the live conversation, a writer with no instance left, is killed
// — here and, by claudeweb's stopKilled, there: 12/18 03:3x-03:43 1d7b8f4e ran 44 tool calls and 8
// minutes of thinking after the hand, and while it ran no writer could be forked for the next
func fddsSazReap() {
	s := &fddsSaz
	s.mu.Lock()
	pid := s.livePid
	over := s.live && pid != 0 && !s.reaped && !s.newAt.IsZero() && fddsSazNow().Sub(s.newAt) >= 3*FddsShadowDeadline
	if over {
		s.reaped = true
	}
	since := fddsSazNow().Sub(s.newAt)
	s.mu.Unlock()
	if over {
		log.Printf("[fdds_saz] no new commit for %.0fs (3 deadlines): the hand is over, live conversation pid %d killed", since.Seconds(), pid)
		fddsKillFn(pid)
	}
}

// FddsSazSSHCommand: ssh for ls-remote, its connection to GitHub kept and shared (ControlMaster) so
// that a read every second makes no new handshake — 12/18 13:52-14:11 linux1's handshakes with
// github.com hung (signal: killed, "Connection timed out during banner exchange") and the hand's
// first commit was read 1 min 40 s after PC1 pushed it, the hand over before its conversation began
func FddsSazSSHCommand() string {
	return "ssh -o BatchMode=yes -o ConnectTimeout=8 -o StrictHostKeyChecking=accept-new" +
		" -o ControlMaster=auto -o ControlPersist=600 -o ControlPath=" + filepath.Join(os.TempDir(), "fdds-ssh-%r@%h:%p") +
		" -o ServerAliveInterval=15 -o ServerAliveCountMax=2"
}

// fddsSazRefuse counts an answer refused.
func fddsSazRefuse() {
	fddsSaz.mu.Lock()
	fddsSaz.refused++
	fddsSaz.mu.Unlock()
}

// dashIf: "-" for "", or s.
func dashIf(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// FddsHandQuiet: how long after the last commit of a hand was read the hand is taken as no longer
// being played — commits come every 2-15 s while it is (12/30 03:20-03:24).
var FddsHandQuiet = 30 * time.Second

// FddsHandInProgress: a hand is being played now — a commit of it read within FddsHandQuiet. A
// layer's conversation asks nothing then (claudeweb), the game's requests alone going out.
func FddsHandInProgress() bool {
	s := &fddsSaz
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.order) == 0 {
		return false
	}
	t, ok := s.seenAt[s.order[len(s.order)-1]]
	return ok && fddsSazNow().Sub(t) < FddsHandQuiet
}

// fddsSazAnswerArgs: the decoder's arguments for the kernel's push of an answer — said by the kernel
// (by: kernel), the answer PC1 shows (cmd/fddsgame answerBy): a conversation's own -choice says
// conversation, and is not shown.
func fddsSazAnswerArgs(choice, dir string) []string {
	return []string{"-deadline", "30s", "-by", "kernel", "-choice", choice, dir}
}
