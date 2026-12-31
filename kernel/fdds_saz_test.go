package kernel

import (
	"bytes"
	"context"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// One conversation for the commits, not one a commit: the first new commit forks it with the
// commit and the one before in its prompt, the commits after it fork nothing while it runs, and
// one after it ended forks the next at once — the writer gone, the next takes over.  An answer names its commit and
// is timed from that commit's read; past the deadline, or for a commit not read, it is refused.
func TestFddsSazOneLiveConversationAnswersByCommit(t *testing.T) {
	oldF, oldW, oldD, oldNow, oldDigest := fddsSazForkFn, fddsWaitFn, FddsShadowDeadline, fddsSazNow, FddsDigest
	oldRepo, oldURL := FddsSazRepo, FddsSazURL
	defer func() {
		fddsSazForkFn, fddsWaitFn, FddsShadowDeadline, fddsSazNow, FddsDigest = oldF, oldW, oldD, oldNow, oldDigest
		FddsSazRepo, FddsSazURL = oldRepo, oldURL
		fddsSaz = fddsSazState{seenAt: map[string]time.Time{}, answers: map[string]*fddsSazAnswer{}}
	}()
	fddsSaz = fddsSazState{seenAt: map[string]time.Time{}, answers: map[string]*fddsSazAnswer{}}
	FddsSazRepo, FddsSazURL = "git@github.com:gong-sisi2131/dds_einsteinOS.git", "https://github.com/gong-sisi2131/dds_einsteinOS.git"
	FddsShadowDeadline = 10 * time.Second
	now := time.Unix(1000, 0)
	fddsSazNow = func() time.Time { return now }
	var mu sync.Mutex
	var prompts []string
	end := map[int64]chan struct{}{}
	fddsSazForkFn = func(p string) (int64, error) {
		mu.Lock()
		defer mu.Unlock()
		prompts = append(prompts, p)
		pid := int64(len(prompts))
		end[pid] = make(chan struct{})
		return pid, nil
	}
	fddsWaitFn = func(pid int64) { mu.Lock(); c := end[pid]; mu.Unlock(); <-c }
	forks := func() int { mu.Lock(); defer mu.Unlock(); return len(prompts) }
	waitFor := func(f func() bool) {
		for i := 0; i < 200 && !f(); i++ {
			time.Sleep(5 * time.Millisecond)
		}
	}

	fddsSazSaw("aaaaaaa1111") // what was there before
	fddsSazSaw("bbbbbbb2222")
	waitFor(func() bool { return forks() == 1 })
	now = now.Add(2 * time.Second)
	fddsSazSaw("ccccccc3333")
	fddsSazSaw("ddddddd4444")
	time.Sleep(20 * time.Millisecond)
	if forks() != 1 || !strings.Contains(prompts[0], "sha=bbbbbbb2222 prev=aaaaaaa1111") ||
		!strings.Contains(prompts[0], "repo=https://github.com/gong-sisi2131/dds_einsteinOS.git") ||
		!strings.Contains(prompts[0], "usage: fddsgame [-watch <duration>] [-choice <a tile|pong|pass>] [-deadline 10s] REPOSITORY\nanswer: fddsgame -choice <a tile|pong|pass> REPOSITORY (its line's answered=; to branch answers)") ||
		!strings.Contains(prompts[0], "decoder=https://raw.githubusercontent.com/gong-sisi2131/einsteinOS/7583f60baf80bbc19b156f0b33a909ccf385a1bc/fddsgame sha256=14ccbdc1") {
		t.Fatalf("forks: %q", prompts)
	}
	now = now.Add(3 * time.Second) // ccccccc read 3 s ago, bbbbbbb 5 s ago
	if err := fddsSazAnswerSha("ccccccc", "5m"); err != nil {
		t.Fatalf("an answer in time refused: %v", err)
	}
	if err := fddsSazAnswerSha("eeeeeee", "5m"); err == nil {
		t.Fatalf("an answer for a commit not read was taken")
	}
	now = now.Add(8 * time.Second) // bbbbbbb 13 s ago
	if err := fddsSazAnswerSha("bbbbbbb", "pong"); err == nil {
		t.Fatalf("an answer past its deadline was taken")
	}
	var mailed string
	FddsDigest = func(s, b string) error { mailed = s + "\n" + b; return nil }
	fddsSazFlush()
	if !strings.Contains(mailed, "ccccccc: 决策 5m (3.0s)") || strings.Contains(mailed, "bbbbbbb: 决策") ||
		!strings.Contains(mailed, "到期无答案（超时）: bbbbbbb ddddddd") {
		t.Fatalf("digest: %q", mailed)
	}
	now = now.Add(40 * time.Second) // the conversation still runs, 53 s after its fork
	fddsSazSaw("hhhhhhh5555")
	time.Sleep(20 * time.Millisecond)
	if forks() != 1 {
		t.Fatalf("forked a second conversation while the first runs")
	}
	ended := func(pid int64) {
		mu.Lock()
		close(end[pid])
		mu.Unlock()
		waitFor(func() bool { fddsSaz.mu.Lock(); defer fddsSaz.mu.Unlock(); return !fddsSaz.live })
	}
	ended(1)
	fddsSazSaw("ggggggg7777") // 53 s after the last fork: forks at once
	waitFor(func() bool { return forks() == 2 })
	if forks() != 2 || !strings.Contains(prompts[1], "sha=ggggggg7777 prev=hhhhhhh5555") {
		t.Fatalf("second fork: %q", prompts)
	}
	ended(2)
	now = now.Add(1 * time.Second) // the writer gone, the next commit's writer is forked at once
	fddsSazSaw("iiiiiii8888")
	waitFor(func() bool { return forks() == 3 })
	if forks() != 3 || !strings.Contains(prompts[2], "sha=iiiiiii8888 prev=ggggggg7777") {
		t.Fatalf("third fork: %q", prompts)
	}
	ended(3)
}

// The capture's repository is read over SSH alone: an HTTPS address is not read at all.
func TestFddsSazReadsOverSSHAlone(t *testing.T) {
	old, oldLs := FddsSazRepo, fddsSazLsRemoteFn
	defer func() { FddsSazRepo, fddsSazLsRemoteFn = old, oldLs }()
	read := false
	fddsSazLsRemoteFn = func(context.Context) (string, error) { read = true; return "", nil }
	FddsSazRepo = "https://github.com/gong-sisi2131/dds_einsteinOS.git"
	FddsSazWatch(context.Background())
	if read {
		t.Fatalf("an HTTPS address was read")
	}
	for repo, ssh := range map[string]bool{"git@github.com:o/n.git": true, "ssh://git@github.com/o/n.git": true, "https://x-access-token:t@github.com/o/n.git": false} {
		if fddsSazSSH(repo) != ssh {
			t.Fatalf("%s: SSH = %v", repo, !ssh)
		}
	}
}

// The live conversation is not ended by two text rounds, as a judge is, and runs only in its sandbox.
func TestFddsLiveConversationOutlastsAJudgesTextRounds(t *testing.T) {
	c := TerminationForRole(RoleFddsLive).String()
	if !strings.Contains(c, "ConsecutiveTextRounds(3)") || !strings.Contains(c, "MaxRounds(60)") {
		t.Fatalf("termination of %s: %s", RoleFddsLive, c)
	}
	if !RoleRunsInSandbox(RoleFddsLive) {
		t.Fatalf("%s runs here", RoleFddsLive)
	}
}

// `einsteinos fdds answer <sha> <choice>`, run by the live conversation, reaches the kernel as an
// answer for that commit; a seq still goes to the shadow decisions.
func TestFddsAnswerBySha(t *testing.T) {
	oldNow := fddsSazNow
	defer func() {
		fddsSazNow = oldNow
		fddsSaz = fddsSazState{seenAt: map[string]time.Time{}, answers: map[string]*fddsSazAnswer{}}
	}()
	now := time.Unix(2000, 0)
	fddsSazNow = func() time.Time { return now }
	fddsSaz = fddsSazState{head: "0000000aaaa", live: true, forks: 1, forkedAt: now,
		seenAt: map[string]time.Time{"1234567bbbb": now}, order: []string{"1234567bbbb"}, answers: map[string]*fddsSazAnswer{}}
	out := HandleEinsteinCommand("c-live", "einsteinos fdds answer 1234567 7m")
	if !strings.Contains(out, `"answer":"7m"`) || fddsSaz.answers["1234567bbbb"] == nil {
		t.Fatalf("answer by sha: %s", out)
	}
	if out := HandleEinsteinCommand("c-live", "einsteinos fdds answer 999999 7m"); !strings.Contains(out, "no decision") {
		t.Fatalf("a seq not open: %s", out)
	}
}

// `einsteinos fdds state` gives the live conversation, at any time, the newest commit this machine
// has read and how long ago — the {fields} of its prompt as they are now.
func TestFddsStateCarriesTheNewestCommit(t *testing.T) {
	oldNow, oldRepo := fddsSazNow, FddsSazRepo
	defer func() {
		fddsSazNow, FddsSazRepo = oldNow, oldRepo
		fddsSaz = fddsSazState{seenAt: map[string]time.Time{}, answers: map[string]*fddsSazAnswer{}}
	}()
	now := time.Unix(3000, 0)
	fddsSazNow = func() time.Time { return now }
	FddsSazRepo = "git@github.com:o/n.git"
	fddsSaz = fddsSazState{head: "bbbbbbb2222", prev: "aaaaaaa1111", live: true, forks: 1,
		seenAt: map[string]time.Time{"bbbbbbb2222": now.Add(-1500 * time.Millisecond)}, order: []string{"bbbbbbb2222"}, answers: map[string]*fddsSazAnswer{}}
	out := HandleEinsteinCommand("c-live", "einsteinos fdds state")
	if !strings.Contains(out, "saz_sha=bbbbbbb2222 saz_prev=aaaaaaa1111 saz_read=1.5s_ago") {
		t.Fatalf("state: %s", out)
	}
}

// A commit whose deadline passes with no answer is the kernel's own record — no answer (timed out):
// counted, in the digest, said as last_in_time=no; the conversation is not ended for it.
func TestFddsSazDeadlineMissedIsRecordedNotEnded(t *testing.T) {
	oldNow, oldDigest, oldD := fddsSazNow, FddsDigest, FddsShadowDeadline
	defer func() {
		fddsSazNow, FddsDigest, FddsShadowDeadline = oldNow, oldDigest, oldD
		fddsSaz = fddsSazState{seenAt: map[string]time.Time{}, answers: map[string]*fddsSazAnswer{}, settled: map[string]bool{}}
	}()
	now := time.Unix(5000, 0)
	fddsSazNow = func() time.Time { return now }
	FddsShadowDeadline = 10 * time.Second
	fddsSaz = fddsSazState{head: "aaaaaaa1111", live: true, forks: 1,
		seenAt: map[string]time.Time{"aaaaaaa1111": now, "bbbbbbb2222": now}, order: []string{"aaaaaaa1111", "bbbbbbb2222"},
		answers: map[string]*fddsSazAnswer{}, settled: map[string]bool{}}
	if err := fddsSazAnswerSha("bbbbbbb", "5m"); err != nil {
		t.Fatal(err)
	}
	now = now.Add(11 * time.Second)
	var mailed string
	FddsDigest = func(s, b string) error { mailed = b; return nil }
	fddsSazFlush()
	if !strings.Contains(mailed, "bbbbbbb: 决策 5m") || !strings.Contains(mailed, "1 个提交到期无答案（超时）: aaaaaaa") {
		t.Fatalf("digest: %q", mailed)
	}
	if fddsSaz.missed != 1 || !fddsSaz.live || fddsSazLastIn() != "no" {
		t.Fatalf("missed=%d live=%v last_in_time=%s", fddsSaz.missed, fddsSaz.live, fddsSazLastIn())
	}
	fddsSazSweep()
	if fddsSaz.missed != 1 {
		t.Fatalf("a missed commit counted again: %d", fddsSaz.missed)
	}
}

// With no new commit for three deadlines the hand is over and the live conversation is killed, once;
// not before.
func TestFddsSazHandOverKillsTheLiveConversation(t *testing.T) {
	oldNow, oldKill, oldD := fddsSazNow, fddsKillFn, FddsShadowDeadline
	defer func() {
		fddsSazNow, fddsKillFn, FddsShadowDeadline = oldNow, oldKill, oldD
		fddsSaz = fddsSazState{seenAt: map[string]time.Time{}, answers: map[string]*fddsSazAnswer{}, settled: map[string]bool{}}
	}()
	now := time.Unix(7000, 0)
	fddsSazNow = func() time.Time { return now }
	FddsShadowDeadline = 10 * time.Second
	var killed []int64
	fddsKillFn = func(pid int64) { killed = append(killed, pid) }
	fddsSaz = fddsSazState{head: "aaaaaaa1111", seenAt: map[string]time.Time{}, answers: map[string]*fddsSazAnswer{}, settled: map[string]bool{},
		live: true, forks: 1, livePid: 7}
	fddsSazSaw("bbbbbbb2222")
	now = now.Add(29 * time.Second)
	fddsSazReap()
	if len(killed) != 0 {
		t.Fatalf("killed %v 29 s after the last commit", killed)
	}
	now = now.Add(2 * time.Second)
	fddsSazReap()
	fddsSazReap()
	if len(killed) != 1 || killed[0] != 7 {
		t.Fatalf("killed %v 31 s after the last commit", killed)
	}
}

// The watch mails nothing: the answers are mailed by the repository's Action, and this machine does
// not see them, so its missed commits are no failure to mail every 5 s.
func TestFddsSazWatchMailsNothing(t *testing.T) {
	oldRepo, oldLs, oldDigest, oldEvery := FddsSazRepo, fddsSazLsRemoteFn, FddsDigest, FddsSazEvery
	defer func() {
		FddsSazRepo, fddsSazLsRemoteFn, FddsDigest, FddsSazEvery = oldRepo, oldLs, oldDigest, oldEvery
		fddsSaz = fddsSazState{seenAt: map[string]time.Time{}, answers: map[string]*fddsSazAnswer{}, settled: map[string]bool{}}
	}()
	fddsSaz = fddsSazState{seenAt: map[string]time.Time{}, answers: map[string]*fddsSazAnswer{}, settled: map[string]bool{},
		missedSince: []string{"aaaaaaa"}, live: true, forks: 1}
	FddsSazRepo, FddsSazEvery = "git@github.com:o/n.git", 10*time.Millisecond
	fddsSazLsRemoteFn = func(context.Context) (string, error) { return "aaaaaaa1111", nil }
	mailed := 0
	FddsDigest = func(string, string) error { mailed++; return nil }
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(FddsMailTicks)*time.Second/FddsHz+500*time.Millisecond)
	defer cancel()
	FddsSazWatch(ctx)
	if mailed != 0 {
		t.Fatalf("the watch mailed %d times", mailed)
	}
}

// The newest commit read is the hand ref's — it moves only with the hand, not with the lobby's
// heartbeats — and nothing while the repository has none: main is no stand-in.
func TestFddsSazReadsTheHandRef(t *testing.T) {
	oldRepo, oldKey := FddsSazRepo, FddsSazKey
	defer func() { FddsSazRepo, FddsSazKey = oldRepo, oldKey }()
	tmp := t.TempDir()
	git := func(dir string, a ...string) string {
		out, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t"}, a...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", a, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	exec.Command("git", "init", "-q", "--bare", tmp+"/o.git").Run()
	exec.Command("git", "clone", "-q", tmp+"/o.git", tmp+"/w").Run()
	git(tmp+"/w", "commit", "-q", "--allow-empty", "-m", "hand")
	handSha := git(tmp+"/w", "rev-parse", "HEAD")
	git(tmp+"/w", "push", "-q", "origin", "HEAD:refs/heads/main")
	git(tmp+"/w", "commit", "-q", "--allow-empty", "-m", "lobby")
	mainSha := git(tmp+"/w", "rev-parse", "HEAD")
	git(tmp+"/w", "push", "-q", "origin", "HEAD:refs/heads/main")
	FddsSazRepo, FddsSazKey = tmp+"/o.git", ""
	if h, err := fddsSazLsRemote(context.Background()); err != nil || h != "" {
		t.Fatalf("no hand ref: %v %q, want nothing read (main %s no stand-in)", err, h, mainSha)
	}
	git(tmp+"/w", "push", "-q", "origin", handSha+":refs/heads/hand")
	if h, err := fddsSazLsRemote(context.Background()); err != nil || h != handSha {
		t.Fatalf("hand ref: %v %s, want %s", err, h, handSha)
	}
}

// The reads share one SSH connection to GitHub: no handshake a second.
func TestFddsSazSharesItsSSHConnection(t *testing.T) {
	c := FddsSazSSHCommand()
	for _, o := range []string{"ControlMaster=auto", "ControlPersist=600", "ControlPath=", "ServerAliveInterval=15", "BatchMode=yes"} {
		if !strings.Contains(c, o) {
			t.Fatalf("%q lacks %s", c, o)
		}
	}
}

// The live conversation's round over with the hand not over is sent the next commit, not ended:
// FddsSazContinue waits until a commit newer than the one it was last told of is read, and says it
// by FddsSazContinueTemplate; with no new commit for three deadlines the hand is over and it
// returns false, the conversation ending as before (12/21 16:37-16:40 three conversations each ended
// after one round, "round 1 of fdds_live over", and a decision came to no one between).
func TestFddsSazContinueTellsTheLiveConversationTheNextCommit(t *testing.T) {
	oldF, oldW, oldD, oldNow, oldPoll := fddsSazForkFn, fddsWaitFn, FddsShadowDeadline, fddsSazNow, fddsSazContinuePoll
	oldRepo, oldURL := FddsSazRepo, FddsSazURL
	defer func() {
		fddsSazForkFn, fddsWaitFn, FddsShadowDeadline, fddsSazNow, fddsSazContinuePoll = oldF, oldW, oldD, oldNow, oldPoll
		FddsSazRepo, FddsSazURL = oldRepo, oldURL
		fddsSaz = fddsSazState{seenAt: map[string]time.Time{}, answers: map[string]*fddsSazAnswer{}}
	}()
	fddsSaz = fddsSazState{seenAt: map[string]time.Time{}, answers: map[string]*fddsSazAnswer{}}
	FddsSazRepo, FddsSazURL = "git@github.com:gong-sisi2131/dds_einsteinOS.git", "https://github.com/gong-sisi2131/dds_einsteinOS.git"
	FddsShadowDeadline, fddsSazContinuePoll = 10*time.Second, 2*time.Millisecond
	var mu sync.Mutex
	nowv := time.Unix(1000, 0)
	fddsSazNow = func() time.Time { mu.Lock(); defer mu.Unlock(); return nowv }
	advance := func(d time.Duration) { mu.Lock(); nowv = nowv.Add(d); mu.Unlock() }
	end := make(chan struct{})
	fddsSazForkFn = func(string) (int64, error) { return 1, nil }
	fddsWaitFn = func(int64) { <-end }
	defer func() { // the conversation's run() ends before the state it writes is put back
		close(end)
		for i := 0; i < 400; i++ {
			fddsSaz.mu.Lock()
			live := fddsSaz.live
			fddsSaz.mu.Unlock()
			if !live {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
	}()

	fddsSazSaw("aaaaaaa1111") // what was there before
	fddsSazSaw("bbbbbbb2222") // forks: the prompt tells of bbbbbbb
	type told struct {
		m  string
		ok bool
	}
	ask := func() chan told { // one asker at a time: a round of the conversation
		c := make(chan told, 1)
		go func() { m, ok := FddsSazContinue(); c <- told{m, ok} }()
		return c
	}
	got := func(c chan told) told {
		select {
		case x := <-c:
			return x
		case <-time.After(2 * time.Second):
			t.Fatalf("FddsSazContinue did not return")
			return told{}
		}
	}
	c := ask()
	select { // no commit newer than the prompt's: it waits
	case x := <-c:
		t.Fatalf("told with no new commit: %q", x.m)
	case <-time.After(100 * time.Millisecond):
	}
	advance(2 * time.Second)
	fddsSazSaw("ccccccc3333")
	x := got(c)
	if !x.ok || !strings.Contains(x.m, "sha=ccccccc3333 prev=bbbbbbb2222") || !strings.Contains(x.m, "round=2 deadline=10s") ||
		!strings.Contains(x.m, "repo=https://github.com/gong-sisi2131/dds_einsteinOS.git branch=main") {
		t.Fatalf("the next commit: %v %q", x.ok, x.m)
	}
	// two commits come while it works: it is told of the newest alone, the one between is not its decision
	fddsSazSaw("ddddddd4444")
	fddsSazSaw("eeeeeee5555")
	if x := got(ask()); !x.ok || !strings.Contains(x.m, "sha=eeeeeee5555 prev=ddddddd4444") || !strings.Contains(x.m, "round=3") {
		t.Fatalf("the newest of two: %v %q", x.ok, x.m)
	}
	// nothing new for three deadlines: the hand is over
	c = ask()
	advance(31 * time.Second)
	if x := got(c); x.ok || x.m != "" {
		t.Fatalf("the hand over: %v %q", x.ok, x.m)
	}
}

// With a sample set, fdds_saz's conversations are a LiveStream of its config: the sample is what
// each is given, N is 3, the priming message has its fields by .format, and the stream is the one of
// RoleFddsLive; with none set there is no pool.
func TestFddsSazStartPoolMakesTheStreamOfTheConfig(t *testing.T) {
	oldP, oldN, oldRepo, oldURL := FddsSazSamplePath, FddsSazPoolN, FddsSazRepo, FddsSazURL
	defer func() {
		FddsSazSamplePath, FddsSazPoolN, FddsSazRepo, FddsSazURL = oldP, oldN, oldRepo, oldURL
		fddsSazPool = nil
		liveStreams.mu.Lock()
		delete(liveStreams.m, RoleFddsLive)
		liveStreams.mu.Unlock()
	}()
	FddsSazRepo, FddsSazURL = "git@github.com:gong-sisi2131/dds_einsteinOS.git", "https://github.com/gong-sisi2131/dds_einsteinOS.git"
	FddsSazSamplePath = ""
	if err := FddsSazStartPool(); err != nil || fddsSazPool != nil {
		t.Fatalf("no sample: %v %v", err, fddsSazPool)
	}
	FddsSazSamplePath = filepath.Join(t.TempDir(), "1215_majiang.saz")
	if err := FddsSazStartPool(); err == nil {
		t.Fatalf("a sample that is not there was taken")
	}
	os.WriteFile(FddsSazSamplePath, []byte("saz-bytes"), 0o644)
	if err := FddsSazStartPool(); err != nil {
		t.Fatal(err)
	}
	p, ok := LiveStreamOf(RoleFddsLive)
	if !ok || p != fddsSazPool || p.N != 3 || len(p.Sample) != 1 || p.Sample[0].Name != "1215_majiang.saz" || string(p.Sample[0].Data) != "saz-bytes" {
		t.Fatalf("the stream: %+v", p)
	}
	prime := p.format(p.Prime, nil)
	for _, want := range []string{"sample=/mnt/user-data/uploads/1215_majiang.saz n=3 deadline=10s",
		"repo=https://github.com/gong-sisi2131/dds_einsteinOS.git branch=main answer_branch=answers", "decoder=https://raw.githubusercontent.com/",
		"the newest commit's state line, by the decoder", "the answer is a line of your text, einsteinos fdds answer <sha> <choice> next:<discard>,… pong:<tile>,…, taken by the kernel as you write it and put on answers"} {
		if !strings.Contains(prime, want) {
			t.Fatalf("the priming message lacks %q:\n%s", want, prime)
		}
	}
	if !strings.Contains(prime, "branches: you push nothing — your answers are lines of your text; main and the other branches are the capture's") {
		t.Fatalf("where it writes not told:\n%s", prime)
	}
	if strings.Contains(prime, "{") {
		t.Fatalf("a field left in the priming message:\n%s", prime)
	}
}

// The pool is made ready by the stream's activity: the first read of the capture's branch is what was
// there before and starts nothing; a commit that moves it after that — the game's socket up, no hand
// yet — starts the three conversations, and the same commit read again starts no more.
func TestFddsSazMainMovingStartsThePool(t *testing.T) {
	oldPool := fddsSazPool
	defer func() {
		fddsSazPool = oldPool
		fddsSaz = fddsSazState{seenAt: map[string]time.Time{}, answers: map[string]*fddsSazAnswer{}}
	}()
	fddsSaz = fddsSazState{seenAt: map[string]time.Time{}, answers: map[string]*fddsSazAnswer{}}
	var mu sync.Mutex
	var prompts []string
	end := make(chan struct{})
	defer close(end)
	fddsSazPool = &LiveStream{Name: "t", Role: "live_test4", N: 3, Prime: "prime {name}",
		ForkFn: func(p string, f []ForkFile) (int64, error) {
			mu.Lock()
			defer mu.Unlock()
			prompts = append(prompts, p)
			return int64(len(prompts)), nil
		},
		WaitFn: func(int64) { <-end }}
	forks := func() int { mu.Lock(); defer mu.Unlock(); return len(prompts) }
	waitFor := func(f func() bool) {
		for i := 0; i < 200 && !f(); i++ {
			time.Sleep(5 * time.Millisecond)
		}
	}
	fddsSazMain("m1") // what was there before
	time.Sleep(30 * time.Millisecond)
	if forks() != 0 {
		t.Fatalf("started %d on the first read", forks())
	}
	fddsSazMain("m2") // the lobby's commit
	waitFor(func() bool { return forks() == 3 })
	fddsSazMain("m2")
	fddsSazMain("m3")
	time.Sleep(30 * time.Millisecond)
	if forks() != 3 || prompts[0] != "prime t" {
		t.Fatalf("started %d: %q", forks(), prompts)
	}
}

// With a pool, a commit of a hand is the pointer one waiting conversation is sent — its commit and the
// one before it by .format — and no conversation is forked for it; its answer is timed from the
// commit's read as before.
func TestFddsSazACommitIsDispatchedToThePoolNotForked(t *testing.T) {
	oldPool, oldF, oldNow, oldD := fddsSazPool, fddsSazForkFn, fddsSazNow, FddsShadowDeadline
	defer func() {
		fddsSazPool, fddsSazForkFn, fddsSazNow, FddsShadowDeadline = oldPool, oldF, oldNow, oldD
		fddsSaz = fddsSazState{seenAt: map[string]time.Time{}, answers: map[string]*fddsSazAnswer{}}
	}()
	fddsSaz = fddsSazState{seenAt: map[string]time.Time{}, answers: map[string]*fddsSazAnswer{}}
	FddsShadowDeadline = 10 * time.Second
	now := time.Unix(1000, 0)
	fddsSazNow = func() time.Time { return now }
	fddsSazForkFn = func(string) (int64, error) { t.Errorf("forked a conversation for a commit with a pool"); return 0, nil }
	forkedPool := 0
	fddsSazPool = &LiveStream{Name: "t", Role: "live_test5", N: 0, Message: "sha={pointer} prev={prev}", Deadline: 10 * time.Second,
		ForkFn: func(string, []ForkFile) (int64, error) { forkedPool++; return 1, nil }}
	got := make(chan string, 1)
	go func() { m, _ := fddsSazPool.Next(); got <- m }()
	time.Sleep(30 * time.Millisecond)
	fddsSazSaw("aaaaaaa1111") // what was there before
	fddsSazSaw("bbbbbbb2222")
	select {
	case m := <-got:
		if m != "sha=bbbbbbb2222 prev=aaaaaaa1111" {
			t.Fatalf("message: %q", m)
		}
	case <-time.After(time.Second):
		t.Fatalf("the commit was not sent to the conversation waiting")
	}
	now = now.Add(3 * time.Second)
	if err := fddsSazAnswerSha("bbbbbbb", "5m"); err != nil {
		t.Fatalf("an answer in time refused: %v", err)
	}
	fddsSaz.mu.Lock()
	live := fddsSaz.live
	fddsSaz.mu.Unlock()
	if live {
		t.Fatalf("the one conversation of old was marked running")
	}
}

// A run's log says every commit read, with its spacing, and a status line with the last and the
// longest ls-remote and the pool's state.
func TestFddsSazLogsTheCommitsReadAndItsStatus(t *testing.T) {
	var buf bytes.Buffer
	log.SetOutput(&buf)
	defer log.SetOutput(os.Stderr)
	oldNow, oldPool := fddsSazNow, fddsSazPool
	defer func() {
		fddsSazNow, fddsSazPool = oldNow, oldPool
		fddsSaz = fddsSazState{seenAt: map[string]time.Time{}, answers: map[string]*fddsSazAnswer{}}
	}()
	fddsSaz = fddsSazState{seenAt: map[string]time.Time{}, answers: map[string]*fddsSazAnswer{}}
	fddsSazPool = &LiveStream{Name: "t", Role: "live_test7", N: 0} // none to start: Ensure forks nothing here
	now := time.Unix(1000, 0)
	fddsSazNow = func() time.Time { return now }
	fddsSazSaw("aaaaaaa1111")
	fddsSazSaw("bbbbbbb2222")
	now = now.Add(2500 * time.Millisecond)
	fddsSazSaw("ccccccc3333")
	fddsSaz.mu.Lock()
	fddsSaz.readLast, fddsSaz.readMax, fddsSaz.reads = 400*time.Millisecond, 1800*time.Millisecond, 12
	fddsSaz.mu.Unlock()
	line := fddsSazStatusLine()
	out := buf.String()
	for _, want := range []string{"commit bbbbbbb read (prev aaaaaaa, 0.0s after it)", "commit ccccccc read (prev bbbbbbb, 2.5s after it)"} {
		if !strings.Contains(out, want) {
			t.Fatalf("the log lacks %q:\n%s", want, out)
		}
	}
	for _, want := range []string{"hand-ref ccccccc", "12 reads", "last 0.40s, longest 1.80s", "live t: 0 of 0 conversations"} {
		if !strings.Contains(line, want) {
			t.Fatalf("the status lacks %q: %s", want, line)
		}
	}
	if fddsSaz.readMax != 0 {
		t.Fatalf("the longest read not reset by the status line")
	}
}

// The answers the live conversation pushes from its sandbox are taken from the answers branch: the
// ones there at the start seen and not counted, each new "<sha> <choice>" for a commit this machine
// read taken in time or late against its read — 12/29 06:46-06:48 8 answers were pushed for the
// hand and the status said 0 in time, 30 with none.
func TestFddsSazTakesTheAnswersPushedToItsBranch(t *testing.T) {
	oldRepo, oldNow, oldDir := FddsSazRepo, fddsSazNow, FddsLayersDir
	defer func() {
		FddsSazRepo, fddsSazNow, FddsLayersDir = oldRepo, oldNow, oldDir
		fddsSaz = fddsSazState{seenAt: map[string]time.Time{}, answers: map[string]*fddsSazAnswer{}}
		fddsSazAnswers.tip, fddsSazAnswers.seeded, fddsSazAnswers.fetching, fddsSazAnswers.seen = "", false, false, nil
	}()
	tmp := t.TempDir()
	git := func(dir string, a ...string) string {
		out, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t"}, a...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", a, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	exec.Command("git", "init", "-q", "--bare", tmp+"/o.git").Run()
	exec.Command("git", "clone", "-q", tmp+"/o.git", tmp+"/w").Run()
	answer := func(msg string) string {
		git(tmp+"/w", "commit", "-q", "--allow-empty", "-m", msg)
		git(tmp+"/w", "push", "-q", "origin", "HEAD:refs/heads/answers")
		return git(tmp+"/w", "rev-parse", "HEAD")
	}
	FddsSazRepo, FddsLayersDir = tmp+"/o.git", tmp+"/layers"
	old := answer("1111111111111111111111111111111111111111 W") // there before the start
	if n, err := fddsSazAnswersFetch(old, ""); err != nil || n != 0 {
		t.Fatalf("seeding: %d taken, %v", n, err)
	}
	now := time.Unix(3000, 0)
	fddsSazNow = func() time.Time { return now }
	h1, h2 := "aaaaaaa000000000000000000000000000000001", "bbbbbbb000000000000000000000000000000002"
	fddsSaz = fddsSazState{seenAt: map[string]time.Time{h1: now.Add(-3 * time.Second), h2: now.Add(-25 * time.Second)},
		order: []string{h2, h1}, answers: map[string]*fddsSazAnswer{}}
	answer(h1 + " 7m")
	tip := answer(h2 + " pass")
	n, err := fddsSazAnswersFetch(tip, "")
	if err != nil || n != 1 {
		t.Fatalf("%d taken, %v", n, err)
	}
	if fddsSaz.inTime != 1 || fddsSaz.late != 1 || fddsSaz.answers[h1] == nil || fddsSaz.answers[h1].choice != "7m" {
		t.Fatalf("in time %d, late %d, answers %v", fddsSaz.inTime, fddsSaz.late, fddsSaz.answers)
	}
	if n, _ := fddsSazAnswersFetch(tip, ""); n != 0 || fddsSaz.inTime != 1 {
		t.Fatalf("taken again: %d, in time %d", n, fddsSaz.inTime)
	}
}

// An answer the kernel takes (`einsteinos fdds answer`, from the live conversation's text) is put on
// the answers branch by the decoder's -choice run in a checkout of the very commit answered, on this
// machine; read back from the branch it is not taken a second time.
func TestFddsSazPutsTheAnswerItTookOnTheAnswersBranch(t *testing.T) {
	oldRepo, oldNow, oldDir, oldRun, oldPush := FddsSazRepo, fddsSazNow, FddsLayersDir, fddsSazAnswerRunFn, fddsSazAnswerPushFn
	defer func() {
		FddsSazRepo, fddsSazNow, FddsLayersDir, fddsSazAnswerRunFn, fddsSazAnswerPushFn = oldRepo, oldNow, oldDir, oldRun, oldPush
		fddsSaz = fddsSazState{seenAt: map[string]time.Time{}, answers: map[string]*fddsSazAnswer{}}
		fddsSazAnswers.tip, fddsSazAnswers.seeded, fddsSazAnswers.fetching, fddsSazAnswers.seen, fddsSazAnswers.byKernel = "", false, false, nil, nil
	}()
	tmp := t.TempDir()
	git := func(dir string, a ...string) string {
		out, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t"}, a...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", a, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	exec.Command("git", "init", "-q", "--bare", tmp+"/o.git").Run()
	git(tmp+"/o.git", "config", "uploadpack.allowAnySHA1InWant", "true")
	exec.Command("git", "clone", "-q", tmp+"/o.git", tmp+"/w").Run()
	os.WriteFile(tmp+"/w/seg000001.saz", []byte("seg"), 0o644)
	git(tmp+"/w", "add", ".")
	git(tmp+"/w", "commit", "-q", "-m", "hand")
	hand := git(tmp+"/w", "rev-parse", "HEAD")
	git(tmp+"/w", "push", "-q", "origin", "HEAD:refs/heads/main")
	FddsSazRepo, FddsLayersDir = tmp+"/o.git", tmp+"/layers"
	now := time.Unix(4000, 0)
	fddsSazNow = func() time.Time { return now }
	fddsSaz = fddsSazState{seenAt: map[string]time.Time{hand: now.Add(-2 * time.Second)}, order: []string{hand}, answers: map[string]*fddsSazAnswer{}}
	var ran string
	fddsSazAnswerRunFn = func(dir, choice string, env []string) (string, error) {
		head := git(dir, "rev-parse", "HEAD")
		ran = head + " " + choice
		w := tmp + "/w"
		git(w, "commit", "-q", "--allow-empty", "-m", head+" "+choice) // as -choice puts it
		git(w, "push", "-q", "origin", "HEAD:refs/heads/answers")
		return "sha=" + head + " pending=discard settled=false answered=pushed " + choice, nil
	}
	var asked []string
	fddsSazAnswerPushFn = func(sha, choice string) { asked = append(asked, sha+" "+choice) }
	if out := HandleEinsteinCommand("c-live", "einsteinos fdds answer "+hand[:7]+" 7m"); !strings.Contains(out, `"answer":"7m"`) || len(asked) != 1 {
		t.Fatalf("taken: %s, put asked %v", out, asked)
	}
	fddsSazAnswerPush(hand[:7], "7m") // what fddsSazAnswerPushFn runs in the background, here in the test's own time
	if ran != hand+" 7m" {
		t.Fatalf("the decoder ran in a checkout of %q, want %s 7m", ran, hand)
	}
	tip := git(tmp+"/o.git", "rev-parse", "refs/heads/answers")
	fddsSazAnswers.seeded = true
	if n, err := fddsSazAnswersFetch(tip, ""); err != nil || n != 0 || fddsSaz.inTime != 1 {
		t.Fatalf("read back: %d taken (%v), in time %d", n, err, fddsSaz.inTime)
	}
}

// An answer may name a commit of the capture's branch this machine read — the live conversation's
// decoder reads main, ahead of the hand's ref — timed from when main was read there: 12/29 09:46:19
// 5d679c17 answered 77aeb9f, main's newest, and was refused as a commit not read. main's commits are
// no decisions missed for it.
func TestFddsSazTakesAnAnswerForAMainCommitRead(t *testing.T) {
	oldNow, oldPush := fddsSazNow, fddsSazAnswerPushFn
	defer func() {
		fddsSazNow, fddsSazAnswerPushFn = oldNow, oldPush
		fddsSaz = fddsSazState{seenAt: map[string]time.Time{}, answers: map[string]*fddsSazAnswer{}}
	}()
	fddsSazAnswerPushFn = func(sha, choice string) {}
	now := time.Unix(6000, 0)
	fddsSazNow = func() time.Time { return now }
	fddsSaz = fddsSazState{seenAt: map[string]time.Time{}, answers: map[string]*fddsSazAnswer{}}
	m := "77aeb9f351fb6d45576eab8d7ab0e848cc1c3313"
	fddsSazMain("e4708c7000000000000000000000000000000000")
	fddsSazMain(m)
	now = now.Add(4 * time.Second)
	if err := fddsSazAnswerSha(m, "W"); err != nil || fddsSaz.inTime != 1 || fddsSaz.answers[m] == nil {
		t.Fatalf("a main commit read: %v, in time %d", err, fddsSaz.inTime)
	}
	if err := fddsSazAnswerSha("b71761b", "W"); err == nil {
		t.Fatalf("a commit never read taken")
	}
	if len(fddsSaz.order) != 0 {
		t.Fatalf("main's commits counted as decisions: %v", fddsSaz.order)
	}
}

// The answer is on the branch only when the decoder says it put it there (answered=pushed or
// already), not when it ran: 12/29 26 runs logged as put on answers, none answered by the decoder.
func TestFddsSazAnAnswerTheDecoderDidNotPushIsNotTakenAsPut(t *testing.T) {
	oldRepo, oldNow, oldDir, oldRun := FddsSazRepo, fddsSazNow, FddsLayersDir, fddsSazAnswerRunFn
	defer func() {
		FddsSazRepo, fddsSazNow, FddsLayersDir, fddsSazAnswerRunFn = oldRepo, oldNow, oldDir, oldRun
		fddsSaz = fddsSazState{seenAt: map[string]time.Time{}, answers: map[string]*fddsSazAnswer{}}
		fddsSazAnswers.byKernel = nil
	}()
	tmp := t.TempDir()
	exec.Command("git", "init", "-q", "--bare", tmp+"/o.git").Run()
	exec.Command("git", "-C", tmp+"/o.git", "config", "uploadpack.allowAnySHA1InWant", "true").Run()
	exec.Command("git", "clone", "-q", tmp+"/o.git", tmp+"/w").Run()
	c := exec.Command("git", "-C", tmp+"/w", "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "--allow-empty", "-m", "hand")
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	out, _ := exec.Command("git", "-C", tmp+"/w", "rev-parse", "HEAD").Output()
	hand := strings.TrimSpace(string(out))
	exec.Command("git", "-C", tmp+"/w", "push", "-q", "origin", "HEAD:refs/heads/main").Run()
	FddsSazRepo, FddsLayersDir = tmp+"/o.git", tmp+"/layers"
	fddsSaz = fddsSazState{seenAt: map[string]time.Time{hand: time.Now()}, order: []string{hand}, answers: map[string]*fddsSazAnswer{}}
	var logs strings.Builder
	log.SetOutput(&logs)
	defer log.SetOutput(os.Stderr)
	fddsSazAnswerRunFn = func(dir, choice string, env []string) (string, error) {
		return "sha=" + hand + " pending=discard hand=[1m 2m] settled=false", nil // a checkout read, no answered=
	}
	fddsSazAnswerPush(hand[:7], "1m")
	if !strings.Contains(logs.String(), "not put on answers: the decoder said no answer") || strings.Contains(logs.String(), ": on answers in") {
		t.Fatalf("logged: %s", logs.String())
	}
}

// The pool's lines name no greedy=: the decoder's line has none (12/29: each of 26 answers was it).
func TestThePoolsLinesNameNoTileOfTheDecoders(t *testing.T) {
	prime := fddsFormat(FddsSazPrime, fddsSazPoolFields("x")())
	if strings.Contains(prime, "greedy") || !strings.Contains(prime, "layer= is the hint beside it") {
		t.Fatalf("the priming message:\n%s", prime)
	}
}

// The priming message gives the answer's form with its next choices — next: and pong: on the line.
func TestThePoolsLinesGiveAPlansForm(t *testing.T) {
	prime := fddsFormat(FddsSazPrime, fddsSazPoolFields("x")())
	if !strings.Contains(prime, "einsteinos fdds answer <sha> <choice> next:<discard>,… pong:<tile>,…") || strings.Contains(prime, "if:") || !strings.Contains(prime, "next: the discards after this answer's, first choice first") {
		t.Fatalf("the priming message:\n%s", prime)
	}
}

// An answer for a commit of the capture's this machine has not read yet — the conversation's fetch came
// to it between two reads here — is taken when the mirror finds it, timed from then; one the mirror
// does not find is refused (12/30 02:27:06 7f93b0f refused as not read).
func TestFddsSazTakesAnAnswerForACommitTheMirrorFinds(t *testing.T) {
	oldNow, oldPush, oldLearn := fddsSazNow, fddsSazAnswerPushFn, fddsSazLearnFn
	defer func() {
		fddsSazNow, fddsSazAnswerPushFn, fddsSazLearnFn = oldNow, oldPush, oldLearn
		fddsSaz = fddsSazState{seenAt: map[string]time.Time{}, answers: map[string]*fddsSazAnswer{}}
	}()
	fddsSazAnswerPushFn = func(string, string) {}
	now := time.Unix(7000, 0)
	fddsSazNow = func() time.Time { return now }
	fddsSaz = fddsSazState{seenAt: map[string]time.Time{}, answers: map[string]*fddsSazAnswer{}}
	full := "7f93b0f408a052e236b1c231d97fa8c27ab95bd1"
	fddsSazLearnFn = func(sha string) (string, bool) {
		if strings.HasPrefix(full, sha) {
			return full, true
		}
		return "", false
	}
	if err := fddsSazAnswerSha(full[:7], "W"); err != nil || fddsSaz.inTime != 1 || fddsSaz.answers[full] == nil {
		t.Fatalf("a commit the mirror finds: %v, in time %d", err, fddsSaz.inTime)
	}
	if err := fddsSazAnswerSha("1234567", "W"); err == nil || fddsSaz.refused != 1 {
		t.Fatalf("a commit nowhere: %v, refused %d", err, fddsSaz.refused)
	}
}

// A hand is in progress while a commit of it was read within FddsHandQuiet, not after.
func TestFddsSazAHandIsInProgressWhileItsCommitsCome(t *testing.T) {
	oldNow := fddsSazNow
	defer func() {
		fddsSazNow = oldNow
		fddsSaz = fddsSazState{seenAt: map[string]time.Time{}, answers: map[string]*fddsSazAnswer{}}
	}()
	now := time.Unix(9000, 0)
	fddsSazNow = func() time.Time { return now }
	fddsSaz = fddsSazState{seenAt: map[string]time.Time{}, answers: map[string]*fddsSazAnswer{}}
	if FddsHandInProgress() {
		t.Fatalf("no hand read")
	}
	fddsSaz.seenAt["c1"], fddsSaz.order = now.Add(-10*time.Second), []string{"c1"}
	if !FddsHandInProgress() {
		t.Fatalf("a commit 10 s ago")
	}
	now = now.Add(25 * time.Second)
	if FddsHandInProgress() {
		t.Fatalf("the last commit 35 s ago")
	}
}

// The kernel's push of an answer says it is the kernel's: by: kernel, the answer PC1 shows.
func TestFddsSazTheKernelsPushSaysItIsTheKernels(t *testing.T) {
	if a := strings.Join(fddsSazAnswerArgs("1m", "/c"), " "); a != "-deadline 30s -by kernel -choice 1m /c" {
		t.Fatalf("%s", a)
	}
}
