package kernel

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// The newest layer is the highest number committed — not one written and not kept (3, not in the
// commit), not the one a test would call better — with the hand's ref it was made up to.
func TestTheNewestCommittedLayerIsTheOneTaken(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "fdds_layers")
	if n, upto := fddsLayersNewest(dir); n != 0 || upto != "" {
		t.Fatalf("no repository: %d %q", n, upto)
	}
	if err := fddsLayersInit(dir); err != nil {
		t.Fatal(err)
	}
	if err := fddsLayersInit(dir); err != nil { // again: nothing changes
		t.Fatal(err)
	}
	if n, _ := fddsLayersNewest(dir); n != 0 {
		t.Fatalf("an empty repository has layer %d", n)
	}
	for _, l := range []struct{ n, upto string }{{"1", "aaa"}, {"2", "bbb"}, {"10", "ccc"}} {
		os.MkdirAll(filepath.Join(dir, l.n), 0o755)
		os.WriteFile(filepath.Join(dir, l.n, "upto"), []byte(l.upto+"\n"), 0o644)
		os.WriteFile(filepath.Join(dir, l.n, "infer"), []byte("#!/bin/sh\necho x\n"), 0o755)
	}
	gitT(t, dir, "add", "1", "2", "10")
	gitT(t, dir, "commit", "-qm", "layers")
	os.MkdirAll(filepath.Join(dir, "11"), 0o755) // written, not kept
	os.WriteFile(filepath.Join(dir, "11", "upto"), []byte("ddd\n"), 0o644)
	if n, upto := fddsLayersNewest(dir); n != 10 || upto != "ccc" {
		t.Fatalf("newest: %d %q, want 10 ccc", n, upto)
	}
}

// fddsLayerCapture is a capture's repository as PC1 and the conversations leave it — main (the
// segments), hand (the commits carrying the hand) and answers — bare, at a path; and hand's commit.
func fddsLayerCapture(t *testing.T) (string, string) {
	t.Helper()
	root := t.TempDir()
	work, bare := filepath.Join(root, "work"), filepath.Join(root, "capture.git")
	gitT(t, root, "init", "-q", "-b", "main", work)
	os.MkdirAll(filepath.Join(work, "fiddler-1"), 0o755)
	os.WriteFile(filepath.Join(work, "fiddler-1", "seg000001.saz"), []byte("seg"), 0o644)
	gitT(t, work, "add", ".")
	gitT(t, work, "commit", "-qm", "seg 1")
	hand := gitT(t, work, "rev-parse", "HEAD")
	gitT(t, work, "branch", "hand")
	gitT(t, work, "checkout", "-q", "--orphan", "answers")
	gitT(t, work, "rm", "-rqf", ".")
	gitT(t, work, "commit", "-q", "--allow-empty", "-m", hand+" 5m")
	gitT(t, work, "checkout", "-q", "main")
	gitT(t, root, "clone", "-q", "--bare", work, bare)
	return bare, hand
}

// fddsLayerTest sets the layers' globals for a test and puts them back after it.
func fddsLayerTest(t *testing.T, repo string) (dir string, prompts *[]string) {
	t.Helper()
	oldDir, oldRepo, oldF, oldW, oldG, oldNow, oldD := FddsLayersDir, FddsSazRepo, fddsLayerForkFn, fddsWaitFn, fddsLayerGPUsFn, fddsSazNow, FddsShadowDeadline
	t.Cleanup(func() {
		FddsLayersDir, FddsSazRepo, fddsLayerForkFn, fddsWaitFn, fddsLayerGPUsFn, fddsSazNow, FddsShadowDeadline = oldDir, oldRepo, oldF, oldW, oldG, oldNow, oldD
		fddsSaz = fddsSazState{seenAt: map[string]time.Time{}, answers: map[string]*fddsSazAnswer{}}
		fddsLayers.mu.Lock()
		fddsLayers.updating, fddsLayers.failedFor, fddsLayers.made, fddsLayers.failed = false, "", 0, 0
		fddsLayers.inferring, fddsLayers.pending, fddsLayers.inferred, fddsLayers.pushed, fddsLayers.passed = false, "", 0, 0, 0
		fddsLayers.mu.Unlock()
	})
	dir = filepath.Join(t.TempDir(), "fdds_layers")
	FddsLayersDir, FddsSazRepo, FddsShadowDeadline = dir, repo, 10*time.Second
	fddsLayerGPUsFn = func() string { return "0,1" }
	var mu sync.Mutex
	prompts = &[]string{}
	fddsLayerForkFn = func(p string) (int64, error) {
		mu.Lock()
		defer mu.Unlock()
		*prompts = append(*prompts, p)
		return int64(len(*prompts)), nil
	}
	fddsWaitFn = func(int64) {}
	return dir, prompts
}

// fddsLayerUpdated waits until no layer is being made.
func fddsLayerUpdated() {
	for i := 0; i < 400; i++ {
		fddsLayers.mu.Lock()
		u := fddsLayers.updating
		fddsLayers.mu.Unlock()
		if !u {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// In a hand nothing is made; when the hand is over (three deadlines with no new commit of its ref)
// the next layer's conversation is started on this machine, with every hand's records — a clone of
// the capture's repository with every branch — the last hand's range, the GPUs as measured, and no
// field left unfilled.
func TestALayerIsMadeWhenTheHandIsOverFromEveryHand(t *testing.T) {
	repo, hand := fddsLayerCapture(t)
	dir, prompts := fddsLayerTest(t, repo)
	now := time.Unix(5000, 0)
	fddsSazNow = func() time.Time { return now }
	fddsSaz = fddsSazState{head: hand, newAt: now, seenAt: map[string]time.Time{}, answers: map[string]*fddsSazAnswer{}}
	fddsLayerTick()
	fddsLayerUpdated()
	if len(*prompts) != 0 {
		t.Fatalf("a layer started in a hand: %q", *prompts)
	}
	now = now.Add(30 * time.Second)
	fddsLayerTick()
	fddsLayerUpdated()
	if len(*prompts) != 1 {
		t.Fatalf("the hand over: %d conversations, want 1", len(*prompts))
	}
	p := (*prompts)[0]
	for _, want := range []string{"saz layer=1 prev_layer=0", "its GPUs 0,1", "in " + filepath.Join(dir, "1"),
		"records: every hand from the first to now", dir + ".records", "last: the last hand, hand -.." + hand,
		"infer: " + filepath.Join(dir, "1") + "/infer CHECKOUT SHA", "within 10s"} {
		if !strings.Contains(p, want) {
			t.Fatalf("the message lacks %q:\n%s", want, p)
		}
	}
	if strings.Contains(p, "{") {
		t.Fatalf("a field left:\n%s", p)
	}
	for _, b := range []string{"main", "hand", "answers"} {
		gitT(t, dir+".records", "rev-parse", "origin/"+b)
	}
	if st, err := os.Stat(filepath.Join(dir, "1")); err != nil || !st.IsDir() {
		t.Fatalf("the layer's directory: %v", err)
	}
}

// The layer's conversation pushes nothing — the kernel keeps its layer — so a `git push` is not its
// end, as the default role's is; text rounds are.
func TestTheLayersConversationEndsByItsTextRounds(t *testing.T) {
	c := TerminationForRole(RoleFddsLayer).String()
	if strings.Contains(c, "git push") || !strings.Contains(c, "ConsecutiveTextRounds") {
		t.Fatalf("termination of %s: %s", RoleFddsLayer, c)
	}
	if RoleRunsInSandbox(RoleFddsLayer) {
		t.Fatalf("%s's commands are to run on this machine", RoleFddsLayer)
	}
}
