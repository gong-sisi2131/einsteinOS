package kernel

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"
)

// A commit PC1 pushes starts a decision whose prompt names it and the commit the last decision
// covered; the commits pushed while it is open are the next one's range; an answer reaches the
// kernel within the deadline, one after it is refused; nothing is fetched here but the commit's name.
func TestFddsSazDecidesOnEachPushedCommitFetchedInTheSandbox(t *testing.T) {
	oldF, oldW, oldK, oldD, oldDigest := fddsForkFn, fddsWaitFn, fddsKillFn, FddsShadowDeadline, FddsDigest
	oldRepo, oldURL := FddsSazRepo, FddsSazURL
	defer func() {
		fddsForkFn, fddsWaitFn, fddsKillFn, FddsShadowDeadline, FddsDigest = oldF, oldW, oldK, oldD, oldDigest
		FddsSazRepo, FddsSazURL = oldRepo, oldURL
		fddsSaz = fddsSazState{decisions: map[int]*fddsDecision{}}
	}()
	fddsSaz = fddsSazState{decisions: map[int]*fddsDecision{}}
	FddsSazRepo, FddsSazURL = "git@github.com:gong-sisi2131/dds_einsteinOS.git", "https://github.com/gong-sisi2131/dds_einsteinOS.git"
	FddsShadowDeadline = 300 * time.Millisecond
	var mu sync.Mutex
	var prompts []string
	stops := map[int64]chan struct{}{}
	fddsForkFn = func(prompt string) (int64, error) {
		mu.Lock()
		defer mu.Unlock()
		prompts = append(prompts, prompt)
		pid := int64(len(prompts))
		stops[pid] = make(chan struct{})
		return pid, nil
	}
	fddsWaitFn = func(pid int64) { mu.Lock(); c := stops[pid]; mu.Unlock(); <-c }
	fddsKillFn = func(pid int64) { mu.Lock(); close(stops[pid]); mu.Unlock() }

	fddsSazSaw("aaaaaaa1") // what was there before: no decision
	fddsSazSaw("bbbbbbb2")
	fddsSazSaw("ccccccc3") // pushed while the first is open
	forks := func(n int) { // the fork is the decision's own goroutine's
		for i := 0; i < 100; i++ {
			mu.Lock()
			k := len(prompts)
			mu.Unlock()
			if k >= n {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	forks(1)
	mu.Lock()
	if len(prompts) != 1 || !strings.Contains(prompts[0], "sha=bbbbbbb2 prev=aaaaaaa1") ||
		!strings.Contains(prompts[0], "repo=https://github.com/gong-sisi2131/dds_einsteinOS.git") {
		t.Fatalf("first decision: %q", prompts)
	}
	mu.Unlock()
	if err := FddsAnswer(fddsSazSeqBase+1, "5m"); err != nil {
		t.Fatalf("answer in time refused: %v", err)
	}
	time.Sleep(350 * time.Millisecond) // past the first deadline: killed, the next started
	forks(2)
	if err := FddsAnswer(fddsSazSeqBase+1, "6m"); err == nil {
		t.Fatalf("an answer past its decision was taken")
	}
	mu.Lock()
	if len(prompts) != 2 || !strings.Contains(prompts[1], "sha=ccccccc3 prev=bbbbbbb2") || !strings.Contains(prompts[1], "last_in_time=yes") {
		t.Fatalf("second decision: %q", prompts)
	}
	mu.Unlock()
	time.Sleep(350 * time.Millisecond) // the second over before the fakes go
	var mailed string
	FddsDigest = func(s, b string) error { mailed = s + "\n" + b; return nil }
	fddsSazFlush()
	if !strings.Contains(mailed, "#1 aaaaaaa..bbbbbbb: 决策 5m") {
		t.Fatalf("digest: %q", mailed)
	}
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
