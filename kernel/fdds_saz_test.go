package kernel

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"
)

// One conversation for the commits, not one a commit: the first new commit forks it with the
// commit and the one before in its prompt, the commits after it fork nothing while it runs, and
// one after it ended forks another no sooner than FddsSazRestart.  An answer names its commit and
// is timed from that commit's read; past the deadline, or for a commit not read, it is refused.
func TestFddsSazOneLiveConversationAnswersByCommit(t *testing.T) {
	oldF, oldW, oldD, oldR, oldNow, oldDigest := fddsSazForkFn, fddsWaitFn, FddsShadowDeadline, FddsSazRestart, fddsSazNow, FddsDigest
	oldRepo, oldURL := FddsSazRepo, FddsSazURL
	defer func() {
		fddsSazForkFn, fddsWaitFn, FddsShadowDeadline, FddsSazRestart, fddsSazNow, FddsDigest = oldF, oldW, oldD, oldR, oldNow, oldDigest
		FddsSazRepo, FddsSazURL = oldRepo, oldURL
		fddsSaz = fddsSazState{seenAt: map[string]time.Time{}, answers: map[string]*fddsSazAnswer{}}
	}()
	fddsSaz = fddsSazState{seenAt: map[string]time.Time{}, answers: map[string]*fddsSazAnswer{}}
	FddsSazRepo, FddsSazURL = "git@github.com:gong-sisi2131/dds_einsteinOS.git", "https://github.com/gong-sisi2131/dds_einsteinOS.git"
	FddsShadowDeadline, FddsSazRestart = 10*time.Second, 30*time.Second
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
		!strings.Contains(prompts[0], "repo=https://github.com/gong-sisi2131/dds_einsteinOS.git") {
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
	if !strings.Contains(mailed, "ccccccc: 决策 5m (3.0s)") || strings.Contains(mailed, "bbbbbbb") {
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
	now = now.Add(5 * time.Second) // 5 s after the last fork: not yet
	fddsSazSaw("iiiiiii8888")
	time.Sleep(20 * time.Millisecond)
	if forks() != 2 {
		t.Fatalf("forked again 5 s after the last fork")
	}
	now = now.Add(30 * time.Second)
	fddsSazSaw("jjjjjjj9999")
	waitFor(func() bool { return forks() == 3 })
	if forks() != 3 {
		t.Fatalf("no fork %s after the last", 35*time.Second)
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

// After a round the live conversation is sent nothing until a new commit is read; then the
// commit's facts; nothing at all when none comes within FddsSazIdle.
func TestFddsLiveNextWaitsForANewCommit(t *testing.T) {
	oldIdle, oldRepo, oldNow, oldGap := FddsSazIdle, FddsSazRepo, fddsSazNow, FddsLiveGap
	defer func() {
		FddsSazIdle, FddsSazRepo, fddsSazNow, FddsLiveGap = oldIdle, oldRepo, oldNow, oldGap
		fddsSaz = fddsSazState{seenAt: map[string]time.Time{}, answers: map[string]*fddsSazAnswer{}}
	}()
	FddsSazRepo, FddsSazIdle, FddsLiveGap = "git@github.com:o/n.git", 2*time.Second, 0
	fddsSaz = fddsSazState{head: "aaaaaaa1111", given: "aaaaaaa1111", live: true, forks: 1, forkedAt: time.Now(),
		seenAt: map[string]time.Time{}, answers: map[string]*fddsSazAnswer{}}
	got := make(chan string, 1)
	start := time.Now()
	go func() { got <- FddsLiveNext() }()
	time.Sleep(300 * time.Millisecond)
	select {
	case m := <-got:
		t.Fatalf("sent %q with no new commit", m)
	default:
	}
	fddsSazSaw("bbbbbbb2222")
	m := <-got
	if !strings.Contains(m, "saz_sha=bbbbbbb2222 saz_prev=aaaaaaa1111") || time.Since(start) > time.Second {
		t.Fatalf("next: %q after %s", m, time.Since(start))
	}
	if m := FddsLiveNext(); m != "" {
		t.Fatalf("no new commit in %s, yet %q", FddsSazIdle, m)
	}
}

// Two messages to the live conversation are FddsLiveGap apart however fast commits come: each is a
// request, and the proxy answers 10 in 10 minutes.
func TestFddsLiveNextKeepsTheGap(t *testing.T) {
	oldIdle, oldRepo, oldGap := FddsSazIdle, FddsSazRepo, FddsLiveGap
	defer func() {
		FddsSazIdle, FddsSazRepo, FddsLiveGap = oldIdle, oldRepo, oldGap
		fddsSaz = fddsSazState{seenAt: map[string]time.Time{}, answers: map[string]*fddsSazAnswer{}}
	}()
	FddsSazRepo, FddsSazIdle, FddsLiveGap = "git@github.com:o/n.git", 5*time.Second, 700*time.Millisecond
	fddsSaz = fddsSazState{head: "aaaaaaa1111", given: "aaaaaaa1111", live: true, forks: 1, sentAt: time.Now(),
		seenAt: map[string]time.Time{}, answers: map[string]*fddsSazAnswer{}}
	fddsSazSaw("bbbbbbb2222") // at once after the fork's message
	start := time.Now()
	if m := FddsLiveNext(); m == "" || time.Since(start) < 600*time.Millisecond {
		t.Fatalf("sent %q %s after the last message", m, time.Since(start))
	}
}
