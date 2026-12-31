package kernel

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/adk/v2/net/fiddler"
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
	gitT(t, bare, "config", "uploadpack.allowAnySHA1InWant", "true") // GitHub serves a commit by its sha
	return bare, hand
}

// fddsLayerTest sets the layers' globals for a test and puts them back after it.
func fddsLayerTest(t *testing.T, repo string) (dir string, prompts *[]string) {
	t.Helper()
	oldDir, oldRepo, oldF, oldW, oldNow, oldD := FddsLayersDir, FddsSazRepo, fddsLayerForkFn, fddsWaitFn, fddsSazNow, FddsShadowDeadline
	t.Cleanup(func() {
		FddsLayersDir, FddsSazRepo, fddsLayerForkFn, fddsWaitFn, fddsSazNow, FddsShadowDeadline = oldDir, oldRepo, oldF, oldW, oldNow, oldD
		fddsSaz = fddsSazState{seenAt: map[string]time.Time{}, answers: map[string]*fddsSazAnswer{}}
		fddsLayers.mu.Lock()
		fddsLayers.updating, fddsLayers.failedFor, fddsLayers.made, fddsLayers.failed, fddsLayers.skipped = false, "", 0, 0, 0
		fddsLayers.inferring, fddsLayers.pending, fddsLayers.inferred, fddsLayers.pushed, fddsLayers.passed = false, "", 0, 0, 0
		fddsLayers.lastFrom, fddsLayers.lastTo = "", ""
		fddsLayers.syncWait, fddsLayers.syncFailed = time.Time{}, 0
		fddsLayers.mu.Unlock()
	})
	fddsLayers.mu.Lock()
	fddsLayers.lastFrom, fddsLayers.lastTo = "", ""
	fddsLayers.mu.Unlock()
	oldDec, oldDecSum, oldEOS, oldConv := FddsSazDecoder, FddsSazDecoderSHA256, fddsLayerEOSDir, fddsLayerConvFn
	t.Cleanup(func() {
		FddsSazDecoder, FddsSazDecoderSHA256, fddsLayerEOSDir, fddsLayerConvFn = oldDec, oldDecSum, oldEOS, oldConv
	})
	fddsLayerConvFn = func(pid int64) string { return fmt.Sprintf("conv%d-0123456789abcdef", pid) }
	oldSettled := fddsLayerSettledFn
	t.Cleanup(func() {
		fddsLayerSettledFn = oldSettled
		fddsLayers.mu.Lock()
		fddsLayers.brokenOff = 0
		fddsLayers.mu.Unlock()
	})
	fddsLayerSettledFn = func(records, head string) (bool, string) { return true, "settled (the test's)" } // the test captures' segments are not the game's
	oldOut := fddsLayerOutcomesFn
	t.Cleanup(func() {
		fddsLayerOutcomesFn = oldOut
		fddsLayers.mu.Lock()
		fddsLayers.followed, fddsLayers.differed, fddsLayers.unplayed, fddsLayers.lastOutcomes = 0, 0, 0, nil
		fddsLayers.mu.Unlock()
	})
	fddsLayerOutcomesFn = func(records, head string) ([]fddsOutcome, error) { return nil, nil }
	oldLobby := fddsLayerLobbyFn
	t.Cleanup(func() {
		fddsLayerLobbyFn = oldLobby
		fddsLayers.mu.Lock()
		fddsLayers.lobby, fddsLayers.listHead, fddsLayers.list = false, "", ""
		fddsLayers.mu.Unlock()
	})
	fddsLayerLobbyFn = func() {}
	FddsSazDecoderSHA256 = "" // no decoder to fetch unless a test gives one
	fddsLayerDecoder.mu.Lock()
	fddsLayerDecoder.path, fddsLayerDecoder.failed = "", ""
	fddsLayerDecoder.mu.Unlock()
	dir = filepath.Join(t.TempDir(), "fdds_layers")
	FddsLayersDir, FddsSazRepo, FddsShadowDeadline = dir, repo, 10*time.Second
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
	for _, want := range []string{"saz layer=1 prev_layer=0", "in " + filepath.Join(dir, "1"),
		"records: every hand from the first to now", dir + ".records", "last: the last hand, hand -.." + hand,
		"lean: the last hand's actions as Lean, " + filepath.Join(dir, "1") + "/<Module>.lean — not proved, no Axle",
		"kept: when this conversation ends the kernel keeps the layer when " + filepath.Join(dir, "1") + " holds a .lean file"} {
		if !strings.Contains(p, want) {
			t.Fatalf("the message lacks %q:\n%s", want, p)
		}
	}
	if strings.Contains(p, "{") {
		t.Fatalf("a field left:\n%s", p)
	}
	// in the kernel's one shell, the fields its content (bagu.go)
	if !strings.HasPrefix(p, "这些问题的每一句话都要有代码对应的commit解决") || !strings.Contains(p, baguContentAt+"saz layer=1") ||
		!strings.Contains(p, "这台机器上的 "+dir+".records") || !strings.Contains(p, "上一局（hand -.."+hand+"）已经结束，第 1 层在这台机器上做") ||
		!strings.Contains(p, "推到这台机器") {
		t.Fatalf("not in the shell:\n%s", p)
	}
	for _, b := range []string{"main", "hand", "answers"} {
		gitT(t, dir+".records", "rev-parse", "origin/"+b)
	}
	if n, _ := fddsLayersNewest(dir); n != 0 { // the conversation wrote nothing: nothing kept
		t.Fatalf("a layer kept with nothing written: %d", n)
	}
}

// The layer's message names the repository with no credential in it — the kernel's own git on this
// machine reads and pushes — and the toolchain only where it is on this machine.
func TestTheLayersMessageHoldsNoCredentialAndNoToolchainNotHere(t *testing.T) {
	repo, hand := fddsLayerCapture(t)
	_, prompts := fddsLayerTest(t, repo)
	oldURL, oldTC := FddsSazURL, toolchainDirs
	t.Cleanup(func() { FddsSazURL, toolchainDirs = oldURL, oldTC })
	FddsSazURL = "https://x-access-token:ghp_NotARealTokenNotARealTokenNotARealTo@github.com/o/r.git"
	toolchainDirs = []string{filepath.Join(t.TempDir(), "no-such-toolchain")}
	now := time.Unix(5000, 0)
	fddsSazNow = func() time.Time { return now }
	fddsSaz = fddsSazState{head: hand, newAt: now, seenAt: map[string]time.Time{}, answers: map[string]*fddsSazAnswer{}}
	now = now.Add(30 * time.Second)
	fddsLayerTick()
	fddsLayerUpdated()
	if len(*prompts) != 1 {
		t.Fatalf("%d conversations, want 1", len(*prompts))
	}
	p := (*prompts)[0]
	if strings.Contains(p, "ghp_") || strings.Contains(p, "x-access-token") {
		t.Fatalf("a credential in the message:\n%s", p)
	}
	if !strings.Contains(p, "https://github.com/o/r.git") {
		t.Fatalf("the repository not named:\n%s", p)
	}
	if strings.Contains(p, "no-such-toolchain") || !strings.Contains(p, "its toolchain -;") {
		t.Fatalf("a toolchain not on this machine named:\n%s", p)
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

// fddsLayerWrites makes the fake conversation write files in the layer's directory, as the real one
// would on this machine, from the directory its message names.
func fddsLayerWrites(t *testing.T, prompts *[]string, files map[string]string) {
	t.Helper()
	var mu sync.Mutex
	fddsLayerForkFn = func(p string) (int64, error) {
		mu.Lock()
		defer mu.Unlock()
		*prompts = append(*prompts, p)
		d := fddsLayerDirOf(p)
		for name, body := range files {
			os.MkdirAll(filepath.Dir(filepath.Join(d, name)), 0o755)
			os.WriteFile(filepath.Join(d, name), []byte(body), 0o644)
		}
		return int64(len(*prompts)), nil
	}
}

// fddsLayerDirOf: the layer's directory its message names.
func fddsLayerDirOf(p string) string {
	i := strings.Index(p, "write the layer in ")
	return strings.TrimSuffix(strings.Fields(p[i+len("write the layer in "):])[0], ",")
}

// A layer is kept when its conversation wrote a .lean file in it — not proved, nothing run — and
// committed, the newest, made up to the hand's commit, its modules named; one with no .lean file is
// removed, the newest stays, and the same hand makes no other until its ref moves.
func TestALayerIsKeptWhenItHoldsALeanFile(t *testing.T) {
	repo, hand := fddsLayerCapture(t)
	dir, prompts := fddsLayerTest(t, repo)
	now := time.Unix(5000, 0)
	fddsSazNow = func() time.Time { return now }
	fddsSaz = fddsSazState{head: hand, seenAt: map[string]time.Time{}, answers: map[string]*fddsSazAnswer{}}

	fddsLayerWrites(t, prompts, map[string]string{"Hand.lean": "structure Action where\n  tile : Nat\n", "act/Pong.lean": "def pong : Nat := sorry\n"})
	fddsLayerTick()
	fddsLayerUpdated()
	if n, upto := fddsLayersNewest(dir); n != 1 || upto != hand {
		t.Fatalf("kept: layer %d up to %q, want 1 up to %s", n, upto, hand)
	}
	if msg := gitT(t, dir, "log", "-1", "--format=%s"); !strings.Contains(msg, "2 module(s): Hand.lean act/Pong.lean") {
		t.Fatalf("the layer's commit: %q", msg)
	}
	fddsLayerTick() // the same hand: nothing more
	fddsLayerUpdated()
	if len(*prompts) != 1 {
		t.Fatalf("%d conversations for one hand", len(*prompts))
	}

	// the next hand: a layer with no .lean file is not kept
	hand2 := fddsLayerMore(t, repo, 1)
	fddsLayerAnswer(t, repo, hand2) // a remote decision of it: a layer after the base is made from it
	fddsSaz.mu.Lock()
	fddsSaz.head = hand2
	fddsSaz.mu.Unlock()
	fddsLayerWrites(t, prompts, map[string]string{"notes.md": "a page of text"})
	fddsLayerTick()
	fddsLayerUpdated()
	if n, _ := fddsLayersNewest(dir); n != 1 {
		t.Fatalf("a layer with no .lean taken: newest %d", n)
	}
	if _, err := os.Stat(filepath.Join(dir, "2")); err == nil {
		t.Fatalf("the layer not kept left its directory")
	}
	fddsLayerTick() // the same ref: not tried again
	fddsLayerUpdated()
	if len(*prompts) != 2 {
		t.Fatalf("tried again for the same ref: %d", len(*prompts))
	}
}

// A layer kept is put on the layers' branch at the theory's place — the hand's head the reference,
// its range the plan (plan.json beside), the conversation that wrote it — on what the branch holds:
// the layers before it stay, and a line pushed after it keeps them; its path is kept beside it.
func TestAKeptLayerIsOnTheLayersBranchAtTheTheorysPlace(t *testing.T) {
	repo, hand := fddsLayerCapture(t)
	dir, prompts := fddsLayerTest(t, repo)
	now := time.Unix(5000, 0)
	fddsSazNow = func() time.Time { return now }
	fddsSaz = fddsSazState{head: hand, seenAt: map[string]time.Time{}, answers: map[string]*fddsSazAnswer{}}
	fddsLayerWrites(t, prompts, map[string]string{"Hand.lean": "structure Action where\n  tile : Nat\n"})
	fddsLayerTick()
	fddsLayerUpdated()
	p1 := newTheoryPlanRef(hand, [][]string{{"-.." + hand}})
	at1 := p1.ChunkDir(1, "conv1-0123456789abcdef")
	if !strings.HasPrefix(at1, ".einsteinOS/theory/"+hand[:12]+"/") || !strings.HasSuffix(at1, "/01-conv1-012345") {
		t.Fatalf("the place: %s", at1)
	}
	if got := gitT(t, repo, "show", "layers:"+at1+"/Hand.lean"); !strings.Contains(got, "structure Action") {
		t.Fatalf("layer 1 on the branch: %q", got)
	}
	gitT(t, repo, "show", "layers:"+p1.PlanFile())
	if b, _ := os.ReadFile(filepath.Join(dir, "1", "at")); strings.TrimSpace(string(b)) != at1 {
		t.Fatalf("its path beside it: %q", b)
	}
	h2 := fddsLayerMore(t, repo, 1)
	fddsLayerAnswer(t, repo, h2)
	fddsSaz.mu.Lock()
	fddsSaz.head = h2
	fddsSaz.mu.Unlock()
	fddsLayerWrites(t, prompts, map[string]string{"Pong.lean": "def pong := 1\n"})
	fddsLayerTick()
	fddsLayerUpdated()
	at2 := newTheoryPlanRef(h2, [][]string{{hand + ".." + h2}}).ChunkDir(1, "conv2-0123456789abcdef")
	gitT(t, repo, "show", "layers:"+at2+"/Pong.lean")
	gitT(t, repo, "show", "layers:"+at1+"/Hand.lean") // the one before stays
	live, _ := fddsLayerLive()
	if err := fddsLayerPush(live, h2+" 2:x"); err != nil {
		t.Fatal(err)
	}
	if got := gitT(t, repo, "log", "-1", "--format=%s", "layers"); got != h2+" 2:x" {
		t.Fatalf("the line: %q", got)
	}
	gitT(t, repo, "show", "layers:"+at1+"/Hand.lean") // a line keeps the layers
	gitT(t, repo, "show", "layers:"+at2+"/Pong.lean")
}

// fddsLayerOne commits layer 1, as a kept layer is: a module, upto, and its place on the layers'
// branch when at is not "" (one made before the layers were Lean has none).
func fddsLayerOne(t *testing.T, dir, at string) {
	t.Helper()
	if err := fddsLayersInit(dir); err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(filepath.Join(dir, "1"), 0o755)
	os.WriteFile(filepath.Join(dir, "1", "Hand.lean"), []byte("def a := 1\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "1", "upto"), []byte("x\n"), 0o644)
	if at != "" {
		os.WriteFile(filepath.Join(dir, "1", "at"), []byte(at+"\n"), 0o644)
	}
	gitT(t, dir, "add", "1")
	gitT(t, dir, "commit", "-qm", "layer 1")
}

// fddsLayerInferred waits until no commit is being computed.
func fddsLayerInferred() {
	for i := 0; i < 500; i++ {
		fddsLayers.mu.Lock()
		b := fddsLayers.inferring
		fddsLayers.mu.Unlock()
		if !b {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// In a hand each commit read gets the newest layer's place pushed to the layers' branch as
// "<sha> <n>:<place>", for the decoder in the conversation's sandbox — nothing run, nothing of the hand
// fetched; with no layer, or one not on the branch, nothing is pushed.  While one is pushed the newest
// read waits and an older waiting one is passed over (KEEP_LAST): three commits read at once, the
// first and the third are pushed.
func TestEachCommitOfAHandGetsTheNewestLayersPlaceOnItsBranch(t *testing.T) {
	repo, hand := fddsLayerCapture(t)
	dir, _ := fddsLayerTest(t, repo)
	fddsLayerSaw(hand)
	fddsLayerInferred()
	if out, _ := exec.Command("git", "-C", repo, "rev-parse", "--verify", "-q", "refs/heads/layers").Output(); len(out) > 0 {
		t.Fatalf("a line pushed with no layer")
	}
	fddsLayerOne(t, dir, "")
	fddsLayerSaw(hand + "x")
	fddsLayerInferred()
	if out, _ := exec.Command("git", "-C", repo, "rev-parse", "--verify", "-q", "refs/heads/layers").Output(); len(out) > 0 {
		t.Fatalf("a line pushed for a layer not on the branch")
	}
	os.WriteFile(filepath.Join(dir, "1", "at"), []byte(".einsteinOS/theory/aaaaaaaaaaaa/p/01-c\n"), 0o644)
	gitT(t, dir, "add", "1")
	gitT(t, dir, "commit", "-qm", "on the branch")
	var shas []string
	for i := 0; i < 3; i++ {
		shas = append(shas, fmt.Sprintf("%040d", i+1))
	}
	for _, h := range shas {
		fddsLayerSaw(h)
	}
	fddsLayerInferred()
	lines := gitT(t, repo, "log", "--format=%s", "layers")
	want := shas[2] + " 1:.einsteinOS/theory/aaaaaaaaaaaa/p/01-c\n" + shas[0] + " 1:.einsteinOS/theory/aaaaaaaaaaaa/p/01-c"
	if lines != want {
		t.Fatalf("the layers' branch:\n%s\nwant\n%s", lines, want)
	}
	fddsLayers.mu.Lock()
	passed, pushed := fddsLayers.passed, fddsLayers.pushed
	fddsLayers.mu.Unlock()
	if passed != 1 || pushed != 2 {
		t.Fatalf("passed over %d, pushed %d; want 1 and 2", passed, pushed)
	}
	if _, err := os.Stat(filepath.Join(dir+".live", ".git", "shallow")); err != nil {
		t.Fatalf("the live clone is not the branch's tip alone: %v", err)
	}
	if exec.Command("git", "-C", dir+".live", "cat-file", "-e", hand).Run() == nil {
		t.Fatalf("the hand's commit fetched in a hand")
	}
}

// The live conversations are told the hints of the state line and where the last hand is — by
// .format, every field filled: the newest layer and what it was made up to, the last hand's range
// (from the layers' repository when this kernel has made none yet), "0" and "-" with no layers.
func TestTheLiveConversationsAreToldTheLayerAndTheLastHand(t *testing.T) {
	dir, _ := fddsLayerTest(t, "git@github.com:o/r.git")
	oldSample, oldPool := FddsSazSamplePath, fddsSazPool
	t.Cleanup(func() { FddsSazSamplePath, fddsSazPool = oldSample, oldPool })
	FddsSazSamplePath = filepath.Join(t.TempDir(), "s.txt")
	os.WriteFile(FddsSazSamplePath, []byte("x"), 0o644)
	if err := FddsSazStartPool(); err != nil {
		t.Fatal(err)
	}
	prime := fddsSazPool.format(fddsSazPool.Prime, nil)
	if !strings.Contains(prime, "the newest layer 0 (from every hand up to hand -)") || !strings.Contains(prime, "last: the last hand, hand -..-") ||
		!strings.Contains(prime, "layers: github.com/o/r layers 上的 lean，在大厅的时候，进入游戏前，尽量从新的往旧的读：\n  -\n") {
		t.Fatalf("no layers:\n%s", prime)
	}
	fddsLayerOne(t, dir, "")
	os.MkdirAll(filepath.Join(dir, "2"), 0o755)
	os.WriteFile(filepath.Join(dir, "2", "upto"), []byte("bbbbbbbbbb\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "1", "upto"), []byte("aaaaaaaaaa\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "2", "at"), []byte(".einsteinOS/theory/bbbbbbbbbb/p/01-c\n"), 0o644)
	gitT(t, dir, "add", "1", "2")
	gitT(t, dir, "commit", "-qm", "layer 2")
	prime = fddsSazPool.format(fddsSazPool.Prime, nil)
	for _, want := range []string{"layer=<n>:<place> the newest layer 2 (from every hand up to hand bbbbbbb) and its place on github.com/o/r layers, - until pushed",
		"last: the last hand, hand aaaaaaa..bbbbbbb, its actions and the hints beside them on github.com/o/r answers and layers",
		// the newest first, each where it is on the branch; one made before the layers were Lean, "-"
		"从新的往旧的读：\n  layer 2: hand aaaaaaa..bbbbbbb, github.com/o/r layers:.einsteinOS/theory/bbbbbbbbbb/p/01-c\n  layer 1: hand -..aaaaaaa, -\n"} {
		if !strings.Contains(prime, want) {
			t.Fatalf("the priming message lacks %q:\n%s", want, prime)
		}
	}
	if strings.Contains(prime, "{") {
		t.Fatalf("a field left:\n%s", prime)
	}
	if !strings.Contains(prime, "lobby: this first message comes in the lobby") || !strings.Contains(prime, "hand: the message naming a commit begins the hand — in that one round each tool call is one read of the newest commit's state line") {
		t.Fatalf("the lobby and the hand not told:\n%s", prime)
	}
	if !strings.Contains(prime, "decision: each one yours — read its state line and choose") || strings.Contains(prime, "pushes a first -choice at once") {
		t.Fatalf("who decides not told, or a first answer pushed by a command:\n%s", prime)
	}
	if !strings.Contains(prime, "the capture's branch is live now: filter from it your dataflow") {
		t.Fatalf("the lobby's dataflow not the live capture:\n%s", prime)
	}
	if strings.Contains(prime, "each message answered") || !fddsSazPool.Stream {
		t.Fatalf("the hand a message per commit, not read in one round: stream %v\n%s", fddsSazPool.Stream, prime)
	}
	msg := fddsFormat(FddsSazTemplate, fddsLayerFields())
	if !strings.Contains(msg, "the newest layer 2") {
		t.Fatalf("the one conversation's prompt:\n%s", msg)
	}
}

// The status line written every ten reads says the layers' state: the newest and what it was made up
// to, the made and the not kept, the lines pushed and passed over, the last error.
func TestTheStatusLineSaysTheLayers(t *testing.T) {
	dir, _ := fddsLayerTest(t, "git@github.com:o/r.git")
	fddsLayerOne(t, dir, "")
	fddsLayers.mu.Lock()
	fddsLayers.pushed, fddsLayers.passed, fddsLayers.lastErr = 4, 1, "infer: exit status 2"
	fddsLayers.mu.Unlock()
	line := fddsSazStatusLine()
	if !strings.Contains(line, "layers: newest 1 (up to x)") || !strings.Contains(line, "lines pushed 4, passed over 1") || !strings.Contains(line, "last error infer: exit status 2") {
		t.Fatalf("status: %s", line)
	}
	FddsLayersDir = ""
	if strings.Contains(fddsSazStatusLine(), "layers:") {
		t.Fatalf("layers said when off")
	}
}

// fddsLayerMore puts n more commits on the capture's main and hand, as PC1's pushes do.
func fddsLayerMore(t *testing.T, repo string, n int) string {
	t.Helper()
	work := filepath.Join(t.TempDir(), "w")
	gitT(t, filepath.Dir(work), "clone", "-q", repo, work)
	for i := 0; i < n; i++ {
		os.WriteFile(filepath.Join(work, "fiddler-1", fmt.Sprintf("more%d-%03d.saz", time.Now().UnixNano(), i)), []byte("s"), 0o644)
		gitT(t, work, "add", ".")
		gitT(t, work, "commit", "-qm", "seg")
	}
	gitT(t, work, "push", "-q", "origin", "HEAD:main", "+HEAD:hand")
	return strings.TrimSpace(gitT(t, work, "rev-parse", "HEAD"))
}

// The records come by fetches of a few commits at a time, each kept when the next fails — not one
// clone a dropped connection throws away whole — and none while a hand is played: the fetch stops
// there, what it has kept, and goes on to the first commit when the hand is over.
func TestTheRecordsComeAFewCommitsAtATimeAndNotInAHand(t *testing.T) {
	repo, _ := fddsLayerCapture(t)
	fddsLayerMore(t, repo, 6)
	dir, _ := fddsLayerTest(t, repo)
	oldD := fddsLayerDeepen
	t.Cleanup(func() { fddsLayerDeepen = oldD })
	fddsLayerDeepen = 2
	now := time.Unix(5000, 0)
	fddsSazNow = func() time.Time { return now }
	fddsSaz = fddsSazState{head: "x", newAt: now, seenAt: map[string]time.Time{}, answers: map[string]*fddsSazAnswer{}}
	records := dir + ".records"
	if err := fddsLayerSync(records); err != errFddsHandOn {
		t.Fatalf("in a hand: %v, want it stopped", err)
	}
	if sh := strings.TrimSpace(gitT(t, records, "rev-parse", "--is-shallow-repository")); sh != "true" {
		t.Fatalf("what was fetched before the hand: shallow %s", sh)
	}
	if n := strings.TrimSpace(gitT(t, records, "rev-list", "--count", "origin/main")); n != "2" {
		t.Fatalf("kept before the hand: %s commits, want the newest 2", n)
	}
	now = now.Add(time.Minute) // the hand over
	if err := fddsLayerSync(records); err != nil {
		t.Fatal(err)
	}
	if sh := strings.TrimSpace(gitT(t, records, "rev-parse", "--is-shallow-repository")); sh != "false" {
		t.Fatalf("not to the first commit: shallow %s", sh)
	}
	if n := strings.TrimSpace(gitT(t, records, "rev-list", "--count", "origin/main")); n != "7" {
		t.Fatalf("every hand: %s commits, want 7", n)
	}
}

// Records that could not be fetched are not fetched again at the next read — every second — but
// after fddsLayerRetry.
func TestRecordsNotFetchedAreTriedAgainAfterAWhile(t *testing.T) {
	fddsLayerTest(t, filepath.Join(t.TempDir(), "no-such.git"))
	now := time.Unix(5000, 0)
	fddsSazNow = func() time.Time { return now }
	fddsSaz = fddsSazState{head: "abc", seenAt: map[string]time.Time{}, answers: map[string]*fddsSazAnswer{}}
	tries := func() int {
		fddsLayerUpdated()
		fddsLayers.mu.Lock()
		defer fddsLayers.mu.Unlock()
		return fddsLayers.syncFailed
	}
	fddsLayerTick()
	if n := tries(); n != 1 {
		t.Fatalf("first read: %d tries", n)
	}
	now = now.Add(time.Second)
	fddsLayerTick()
	if n := tries(); n != 1 {
		t.Fatalf("the next second: %d tries, want still 1", n)
	}
	now = now.Add(fddsLayerRetry)
	fddsLayerTick()
	if n := tries(); n != 2 {
		t.Fatalf("after the retry's wait: %d tries, want 2", n)
	}
}

// The records' fetches go on an ssh connection of their own: not the one the 1 s reads share
// (ControlMaster), whose keep-alive closed it under their load and the reads with it.
func TestTheRecordsGoOnAConnectionOfTheirOwn(t *testing.T) {
	r := fddsLayerRecordsSSH()
	if !strings.Contains(r, "ControlMaster=no") || !strings.Contains(r, "ControlPath=none") || strings.Contains(r, "ControlPersist") {
		t.Fatalf("records' ssh: %s", r)
	}
	if !strings.Contains(FddsSazSSHCommand(), "ControlMaster=auto") {
		t.Fatalf("the reads' ssh lost its kept connection: %s", FddsSazSSHCommand())
	}
	var env string
	for _, e := range fddsLayerGitEnvSSH(r) {
		if strings.HasPrefix(e, "GIT_SSH_COMMAND=") {
			env = e
		}
	}
	if !strings.Contains(env, "ControlPath=none") {
		t.Fatalf("git's ssh for the records: %s", env)
	}
}

// A lock a killed git left in the records (shallow.lock, a ref's) is removed at the next fetch,
// which goes on: not every fetch after it stopped at it.
func TestALockAKilledFetchLeftIsRemoved(t *testing.T) {
	repo, _ := fddsLayerCapture(t)
	dir, _ := fddsLayerTest(t, repo)
	records := dir + ".records"
	if err := fddsLayerSync(records); err != nil {
		t.Fatal(err)
	}
	h := fddsLayerMore(t, repo, 2)
	os.WriteFile(filepath.Join(records, ".git", "shallow.lock"), nil, 0o644)
	os.MkdirAll(filepath.Join(records, ".git", "refs", "remotes", "origin"), 0o755)
	os.WriteFile(filepath.Join(records, ".git", "refs", "remotes", "origin", "main.lock"), nil, 0o644)
	if err := fddsLayerSync(records); err != nil {
		t.Fatalf("the fetch after the locks: %v", err)
	}
	if got := strings.TrimSpace(gitT(t, records, "rev-parse", "origin/main")); got != h {
		t.Fatalf("origin/main %s, want %s", got, h)
	}
	for _, f := range []string{"shallow.lock", "refs/remotes/origin/main.lock"} {
		if _, err := os.Stat(filepath.Join(records, ".git", f)); err == nil {
			t.Fatalf("%s left", f)
		}
	}
}

// A conversation that commits its layer in the layers' repository itself: kept when it holds a .lean
// file (the kernel's commit on top of it), and taken back with it — HEAD where it was before — when
// not: the newest is read from HEAD, and a layer not kept is not one.
func TestALayerItsConversationCommittedIsKeptOrTakenBack(t *testing.T) {
	repo, _ := fddsLayerCapture(t)
	dir, prompts := fddsLayerTest(t, repo)
	now := time.Unix(5000, 0)
	fddsSazNow = func() time.Time { return now }
	commits := func(name string) {
		var mu sync.Mutex
		fddsLayerForkFn = func(p string) (int64, error) {
			mu.Lock()
			defer mu.Unlock()
			*prompts = append(*prompts, p)
			os.WriteFile(filepath.Join(fddsLayerDirOf(p), name), []byte("x"), 0o644)
			gitT(t, dir, "add", "-A")
			gitT(t, dir, "commit", "-qm", "the conversation's own")
			return int64(len(*prompts)), nil
		}
	}
	h1 := fddsLayerMore(t, repo, 1)
	fddsSaz = fddsSazState{head: h1, seenAt: map[string]time.Time{}, answers: map[string]*fddsSazAnswer{}}
	commits("Hand.lean")
	fddsLayerTick()
	fddsLayerUpdated()
	if n, upto := fddsLayersNewest(dir); n != 1 || upto != h1 {
		t.Fatalf("its own commit, then the kernel's: newest %d up to %q", n, upto)
	}
	before := strings.TrimSpace(gitT(t, dir, "rev-parse", "HEAD"))
	h2 := fddsLayerMore(t, repo, 1)
	fddsLayerAnswer(t, repo, h2)
	fddsSaz.mu.Lock()
	fddsSaz.head = h2
	fddsSaz.mu.Unlock()
	commits("notes.md")
	fddsLayerTick()
	fddsLayerUpdated()
	if n, _ := fddsLayersNewest(dir); n != 1 {
		t.Fatalf("a layer not kept it committed is taken: newest %d", n)
	}
	if got := strings.TrimSpace(gitT(t, dir, "rev-parse", "HEAD")); got != before {
		t.Fatalf("HEAD %s, want it back at %s", got, before)
	}
}

// fddsLayerAnswer puts "<sha> 5m" on the capture's answers branch, as a conversation's -choice does.
func fddsLayerAnswer(t *testing.T, repo, sha string) {
	t.Helper()
	parent := strings.TrimSpace(gitT(t, repo, "rev-parse", "answers"))
	tree := strings.TrimSpace(gitT(t, repo, "rev-parse", parent+"^{tree}"))
	c := strings.TrimSpace(gitT(t, repo, "commit-tree", tree, "-p", parent, "-m", sha+" 5m"))
	gitT(t, repo, "update-ref", "refs/heads/answers", c)
}

// Layer 1 is the base, made from the records as they are; a layer after it only from a hand some of
// whose commits the conversations answered — the remote decisions — and none, the newest stays, no
// conversation started, the same hand not looked at again; the count of the answered is told.
func TestALayerAfterTheBaseIsMadeOnlyFromRemoteDecisions(t *testing.T) {
	repo, _ := fddsLayerCapture(t)
	dir, prompts := fddsLayerTest(t, repo)
	now := time.Unix(5000, 0)
	fddsSazNow = func() time.Time { return now }
	fddsLayerOne(t, dir, "")
	gitT(t, dir, "rm", "-q", "1/upto")
	os.WriteFile(filepath.Join(dir, "1", "upto"), []byte(strings.TrimSpace(gitT(t, repo, "rev-parse", "hand"))+"\n"), 0o644)
	gitT(t, dir, "add", "1")
	gitT(t, dir, "commit", "-qm", "base up to the first hand")
	h := fddsLayerMore(t, repo, 3) // a hand played, nothing answered
	fddsSaz = fddsSazState{head: h, seenAt: map[string]time.Time{}, answers: map[string]*fddsSazAnswer{}}
	fddsLayerTick()
	fddsLayerUpdated()
	if len(*prompts) != 0 {
		t.Fatalf("a layer made from a hand with no remote decision: %d", len(*prompts))
	}
	fddsLayerTick()
	fddsLayerUpdated()
	fddsLayers.mu.Lock()
	sk := fddsLayers.skipped
	fddsLayers.mu.Unlock()
	if sk != 1 {
		t.Fatalf("skipped %d, want 1 (the same hand not looked at again)", sk)
	}
	h2 := fddsLayerMore(t, repo, 2) // the next hand, two of its commits answered
	fddsLayerAnswer(t, repo, h2)
	prev := strings.TrimSpace(gitT(t, repo, "rev-parse", h2+"~1"))
	fddsLayerAnswer(t, repo, prev)
	fddsSaz.mu.Lock()
	fddsSaz.head = h2
	fddsSaz.mu.Unlock()
	fddsLayerTick()
	fddsLayerUpdated()
	if len(*prompts) != 1 || !strings.Contains((*prompts)[0], "saz layer=2 prev_layer=1") {
		t.Fatalf("layer 2 from the answered hand: %d conversations", len(*prompts))
	}
	// the hand given is the one since the base: the first unanswered hand's 3 commits and this one's 2
	if !strings.Contains((*prompts)[0], "2 of its commits answered on answers") {
		t.Fatalf("the answered count:\n%s", (*prompts)[0])
	}
}

// The pinned decoder is put on this machine from the einsteinOS checkout's git at its commit, its
// sha256 checked, kept beside the layers for the layer's conversation; a sha256 not the pin's is not
// taken.
func TestThePinnedDecoderIsPutHere(t *testing.T) {
	repo, _ := fddsLayerCapture(t)
	dir, _ := fddsLayerTest(t, repo)
	eos := filepath.Join(t.TempDir(), "eos")
	gitT(t, filepath.Dir(eos), "init", "-q", eos)
	os.WriteFile(filepath.Join(eos, "fddsgame"), []byte("the decoder\n"), 0o755)
	gitT(t, eos, "add", ".")
	gitT(t, eos, "commit", "-qm", "fdds-bin")
	c := strings.TrimSpace(gitT(t, eos, "rev-parse", "HEAD"))
	fddsLayerEOSDir = eos
	fddsLayerArch = fddsLayerPinnedArch
	FddsSazDecoder = "https://127.0.0.1:1/o/einsteinOS/" + c + "/fddsgame"
	FddsSazDecoderSHA256 = "0000000000000000000000000000000000000000000000000000000000000000"
	if got := fddsLayerDecoderHere(); got != "-" {
		t.Fatalf("a decoder whose sha256 is not the pin's taken: %s", got)
	}
	t0 := time.Now()
	if got := fddsLayerDecoderHere(); got != "-" || time.Since(t0) > 100*time.Millisecond {
		t.Fatalf("not to be had, tried again at once: %s in %s", got, time.Since(t0))
	}
	b, _ := os.ReadFile(filepath.Join(eos, "fddsgame"))
	sum := sha256Hex(b)
	FddsSazDecoderSHA256 = sum
	got := fddsLayerDecoderHere()
	if got != filepath.Join(dir+".decoder", "fddsgame-"+sum[:12]) {
		t.Fatalf("the decoder here: %s", got)
	}
	if b2, _ := os.ReadFile(got); string(b2) != "the decoder\n" {
		t.Fatalf("its content: %q", b2)
	}
}

// On a machine the pin does not run on (12/28 tokyo-a1, aarch64, the pin an ELF x86-64), the decoder
// is built here from the source commit the pin's fdds-bin commit names — not the pin's bytes — kept
// beside the layers as fddsgame-<pin 12>-<os>-<arch>, and runs here.
func TestTheDecoderIsBuiltHereWhereThePinDoesNotRun(t *testing.T) {
	repo, _ := fddsLayerCapture(t)
	dir, _ := fddsLayerTest(t, repo)
	eos := filepath.Join(t.TempDir(), "eos")
	gitT(t, filepath.Dir(eos), "init", "-q", eos)
	os.MkdirAll(filepath.Join(eos, "cmd", "fddsgame"), 0o755)
	os.WriteFile(filepath.Join(eos, "go.mod"), []byte("module example.com/eos\n\ngo 1.21\n"), 0o644)
	os.WriteFile(filepath.Join(eos, "cmd", "fddsgame", "main.go"), []byte("package main\n\nfunc main() { println(\"built from the source\") }\n"), 0o644)
	gitT(t, eos, "add", ".")
	gitT(t, eos, "commit", "-qm", "the source")
	src := strings.TrimSpace(gitT(t, eos, "rev-parse", "HEAD"))
	gitT(t, eos, "checkout", "-q", "--orphan", "fdds-bin")
	gitT(t, eos, "rm", "-rqf", ".")
	os.WriteFile(filepath.Join(eos, "fddsgame"), []byte("an x86-64 binary\n"), 0o755)
	gitT(t, eos, "add", "fddsgame")
	gitT(t, eos, "commit", "-qm", "fddsgame built from pc1-live-continue "+src+": the pin")
	c := strings.TrimSpace(gitT(t, eos, "rev-parse", "HEAD"))
	gitT(t, eos, "checkout", "-q", src)
	fddsLayerEOSDir = eos
	fddsLayerArch = "linux/arm64"
	t.Cleanup(func() { fddsLayerArch = fddsLayerPinnedArch })
	FddsSazDecoder = "https://127.0.0.1:1/o/einsteinOS/" + c + "/fddsgame"
	FddsSazDecoderSHA256 = sha256Hex([]byte("an x86-64 binary\n"))
	got := fddsLayerDecoderHere()
	want := filepath.Join(dir+".decoder", "fddsgame-"+FddsSazDecoderSHA256[:12]+"-linux-arm64")
	if got != want {
		t.Fatalf("the decoder here: %q, want %q", got, want)
	}
	out, err := exec.Command(got).CombinedOutput()
	if err != nil || !strings.Contains(string(out), "built from the source") {
		t.Fatalf("it does not run as the source's build: %v %q", err, out)
	}
	if again := fddsLayerDecoderHere(); again != got {
		t.Fatalf("not kept: %q", again)
	}
}

func sha256Hex(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

// A layer kept: the pool's conversations waiting are told at the next read with no hand played — one
// kept while a hand began, when it is over — once; the message the lobby's line and the layers, the
// newest first.
func TestTheConversationsInTheLobbyAreToldOfALayerKept(t *testing.T) {
	repo, hand := fddsLayerCapture(t)
	_, prompts := fddsLayerTest(t, repo)
	told := 0
	fddsLayerLobbyFn = func() { told++ }
	now := time.Unix(5000, 0)
	fddsSazNow = func() time.Time { return now }
	fddsSaz = fddsSazState{head: hand, seenAt: map[string]time.Time{}, answers: map[string]*fddsSazAnswer{}}
	fddsLayerWrites(t, prompts, map[string]string{"Hand.lean": "def a := 1\n"})
	fddsLayerTick()
	fddsLayerUpdated()
	if told != 0 {
		t.Fatalf("told before the layer was kept")
	}
	fddsSaz.mu.Lock()
	fddsSaz.newAt = now // a hand began
	fddsSaz.mu.Unlock()
	fddsLayerTick()
	if told != 0 {
		t.Fatalf("told in a hand")
	}
	now = now.Add(time.Minute) // over
	fddsLayerTick()
	fddsLayerTick()
	fddsLayerUpdated()
	if told != 1 {
		t.Fatalf("told %d times, want once", told)
	}
	msg := fddsFormat(FddsSazLobbyMessage, fddsLayerFields())
	for _, want := range []string{"saz lobby layer=1", "lobby: this first message comes in the lobby", "从新的往旧的读：\n  layer 1: hand -.." + hand[:7] + ", " + fddsRepoName(repo) + " layers:.einsteinOS/theory/" + hand[:12] + "/"} {
		if !strings.Contains(msg, want) {
			t.Fatalf("the lobby's message lacks %q:\n%s", want, msg)
		}
	}
}

// A hand is over when its settlement is in its segments: the 1215 hand followed whole is settled,
// broken off before its end (12/29: its socket closed after the fourth decision, the hand went on
// on another, sealed nowhere) it is not.
func TestAHandIsSettledOnlyWhenItsSettlementIsInItsSegments(t *testing.T) {
	f, err := os.Open("../net/nnmj/testdata/1215_game.tap")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var recs []any
	rd := fiddler.NewReader(f)
	for {
		r, err := rd.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		recs = append(recs, r)
	}
	whole, n := fddsHandSettledIn(recs)
	if !whole || n == 0 {
		t.Fatalf("the whole hand: settled %v, %d events", whole, n)
	}
	var frames, cut []any
	for _, r := range recs {
		if _, ok := r.(*fiddler.Frame); ok {
			frames = append(frames, r)
		} else {
			cut = append(cut, r)
		}
	}
	cut = append(cut, frames[:len(frames)/2]...)
	if part, m := fddsHandSettledIn(cut); part || m == 0 || m >= n {
		t.Fatalf("broken off: settled %v, %d of %d events", part, m, n)
	}
}

// A hand whose segments hold no settlement makes no layer, its ref not tried again, the status
// saying it broke off; and the segments are read from the records' git as at the hand's commit.
func TestAHandBrokenOffMakesNoLayer(t *testing.T) {
	repo, hand := fddsLayerCapture(t)
	_, prompts := fddsLayerTest(t, repo)
	var asked []string
	fddsLayerSettledFn = func(records, head string) (bool, string) {
		asked = append(asked, head)
		ok, why := fddsLayerHandSettled(records, head) // the test capture's segment is no saz: read, not settled
		return ok, why
	}
	now := time.Unix(5000, 0)
	fddsSazNow = func() time.Time { return now }
	fddsSaz = fddsSazState{head: hand, newAt: now, seenAt: map[string]time.Time{}, answers: map[string]*fddsSazAnswer{}}
	now = now.Add(30 * time.Second)
	fddsLayerTick()
	fddsLayerUpdated()
	if len(*prompts) != 0 || len(asked) != 1 || asked[0] != hand {
		t.Fatalf("a layer from a hand not settled: %d conversations, asked %v", len(*prompts), asked)
	}
	fddsLayerTick()
	fddsLayerUpdated()
	if len(asked) != 1 {
		t.Fatalf("the same ref read again: %v", asked)
	}
	if st := fddsLayerStat(); !strings.Contains(st, "1 broken off (no settlement in their segments)") {
		t.Fatalf("stat: %s", st)
	}
}

// Each answered decision of the 1215 hand is set against the action this player made next, as the
// server took it: 5p answered and played, W answered where 1p was played, pong answered and played;
// one answered for a decision that never came has none played.
func TestEachAnswerIsSetAgainstWhatThePlayerPlayedNext(t *testing.T) {
	f, err := os.Open("../net/nnmj/testdata/1215_game.tap")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var recs []any
	rd := fiddler.NewReader(f)
	for {
		r, err := rd.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		recs = append(recs, r)
	}
	outs := fddsOutcomesIn(recs, map[string]string{"1.3 discard": "5p", "1.11 discard": "W", "1.38 claim": "pong", "1.99 discard": "E"}, nil)
	var got []string
	for _, o := range outs {
		got = append(got, o.Key+" "+o.Answered+" "+o.Played)
	}
	want := []string{"1.3 discard 5p 5p", "1.11 discard W 1p", "1.38 claim pong pong", "1.99 discard E -"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("outcomes:\n%v\nwant\n%v", got, want)
	}
	if outs[0].PlayedS < 0 || outs[0].PlayedS > 60 || outs[0].AnswerS != -1 || outs[0].Late {
		t.Fatalf("with no answer's time: %+v", outs[0])
	}
}

// A hand over has its answers set against what was played, each logged and counted in the status.
func TestAHandsAnswersAndWhatWasPlayedAreCounted(t *testing.T) {
	repo, hand := fddsLayerCapture(t)
	_, prompts := fddsLayerTest(t, repo)
	fddsLayerOutcomesFn = func(records, head string) ([]fddsOutcome, error) {
		return []fddsOutcome{{Key: "1.3 discard", Answered: "5p", Played: "5p", AnswerS: 3.2, PlayedS: 7.5}, {Key: "1.11 discard", Answered: "W", Played: "1p", AnswerS: 11.2, PlayedS: 6.5, Late: true}, {Key: "1.19 discard", Answered: "8s", Played: "-", AnswerS: 4, PlayedS: -1}}, nil
	}
	now := time.Unix(5000, 0)
	fddsSazNow = func() time.Time { return now }
	fddsSaz = fddsSazState{head: hand, newAt: now, seenAt: map[string]time.Time{}, answers: map[string]*fddsSazAnswer{}}
	now = now.Add(30 * time.Second)
	fddsLayerTick()
	fddsLayerUpdated()
	if len(*prompts) != 1 {
		t.Fatalf("%d conversations", len(*prompts))
	}
	if st := fddsLayerStat(); !strings.Contains(st, "answered and played: 1 the same, 1 otherwise, 0 at the game's timeout, 0 closed before their answer, 1 with none played, 1 played before the answer was there") {
		t.Fatalf("stat: %s", st)
	}
	enc := "played: " + FddsPlayedFields + ` [["1.3 discard","5p","5p",3.2,7.5,null,"","",""],["1.11 discard","W","1p",11.2,6.5,null,"","",""],["1.19 discard","8s","-",4.0,null,null,"","",""]]`
	if !strings.Contains((*prompts)[0], enc) {
		t.Fatalf("the layer's message lacks the hand's answered and played, encoded:\n%s", (*prompts)[0])
	}
	if hints := fddsFormat(FddsLayerHints, fddsLayerFields()); !strings.Contains(hints, enc) {
		t.Fatalf("the pool's lines lack them:\n%s", hints)
	}
}

// Each answered decision of the 1215 hand is set against when its answer came and when its action
// was played, from the decision: an answer committed after the play is "played before the answer was
// there" (12/30 1.73: answered F, played 4m — the last decision's answer still on the screen).
func TestAnAnswerAfterThePlayIsSaidToHaveComeTooLate(t *testing.T) {
	f, err := os.Open("../net/nnmj/testdata/1215_game.tap")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var recs []any
	rd := fiddler.NewReader(f)
	for {
		r, err := rd.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		recs = append(recs, r)
	}
	first := fddsOutcomesIn(recs, map[string]string{"1.3 discard": "5p"}, nil)
	if len(first) != 1 || first[0].PlayedS < 0 {
		t.Fatalf("the play's time: %+v", first)
	}
	// an answer committed long before the hand, and one a day after it
	outs := fddsOutcomesIn(recs, map[string]string{"1.3 discard": "5p"}, map[string]time.Time{"1.3 discard": time.Unix(0, 0)})
	if outs[0].Late || outs[0].AnswerS >= 0 && outs[0].AnswerS > outs[0].PlayedS {
		t.Fatalf("an answer long before: %+v", outs[0])
	}
	far := time.Now().Add(24 * time.Hour)
	outs = fddsOutcomesIn(recs, map[string]string{"1.3 discard": "5p"}, map[string]time.Time{"1.3 discard": far})
	if !outs[0].Late || outs[0].AnswerS <= outs[0].PlayedS {
		t.Fatalf("an answer after the play: %+v", outs[0])
	}
	// the game went past the decision when it was played: its window, and the answer after it closed
	if first[0].ClosedS < 0 || first[0].ClosedS > first[0].PlayedS+0.001 {
		t.Fatalf("the decision's window: closed %.2f, played %.2f", first[0].ClosedS, first[0].PlayedS)
	}
	if got := fddsPlayedHow(outs[0]); got != "closed" {
		t.Fatalf("an answer after the decision closed: %s", got)
	}
}

// An answer arrived at the earlier of its commit on the answers branch and its sending through the
// feed (12/30: the feed 2-4 s before the branch); a decision not answered has no arrival.
func TestAnAnswerArrivedAtTheEarlierOfTheBranchAndTheFeed(t *testing.T) {
	t0 := time.Unix(100, 0)
	answered := map[string]string{"2.7 discard": "F", "2.15 discard": "W", "2.23 discard": "W"}
	branch := map[string]time.Time{"2.7 discard": t0.Add(13 * time.Second), "2.15 discard": t0.Add(14 * time.Second)}
	feed := map[string]time.Time{"2.7 discard": t0.Add(9 * time.Second), "2.23 discard": t0.Add(8 * time.Second), "2.99 discard": t0}
	at := fddsArrival(answered, branch, feed)
	if !at["2.7 discard"].Equal(t0.Add(9*time.Second)) || !at["2.15 discard"].Equal(t0.Add(14*time.Second)) || !at["2.23 discard"].Equal(t0.Add(8*time.Second)) || len(at) != 3 {
		t.Fatalf("arrivals: %v", at)
	}
}

// A decision both the plan and the conversation answered has both in its outcome — each with its
// seconds from the decision, against what was played, and which came first.
func TestAnOutcomeHasThePlansAnswerAndTheConversations(t *testing.T) {
	defer func() { fddsPlans.planned, fddsPlans.conv, fddsPlans.plannedAt, fddsPlans.convAt = nil, nil, nil, nil }()
	t0 := time.Unix(1000, 0)
	fddsPlans.planned, fddsPlans.plannedAt = map[string]string{"5.17 discard": "4p"}, map[string]time.Time{"5.17 discard": t0.Add(400 * time.Millisecond)}
	fddsPlans.conv, fddsPlans.convAt = map[string]string{"5.17 discard": "S"}, map[string]time.Time{"5.17 discard": t0.Add(6 * time.Second)}
	outs := fddsWithBoth([]fddsOutcome{{Key: "5.17 discard", Answered: "S", Played: "4p", DecidedAt: t0}, {Key: "5.9 discard", Answered: "1s", Played: "1s"}})
	o := outs[0]
	if o.Plan != "4p" || o.Conv != "S" || !o.PlanFirst || o.PlanS < 0.39 || o.PlanS > 0.41 || o.ConvS != 6 || outs[1].Plan != "" {
		t.Fatalf("outcomes: %+v", outs)
	}
	secs := func(v float64) string { return fmt.Sprintf("%.1fs", v) }
	if s := fddsBothText(o, secs); s != " — the plan's 4p (0.4s after it, the same), the conversation's S (6.0s after it, differed), the plan's first" {
		t.Fatalf("%q", s)
	}
}

// A hand's result goes to the status, and to the plan's or the conversation's by whose answers were
// shown most in it — the one that came first when both answered.
func TestAHandsResultIsCountedByWhoseAnswersWereShown(t *testing.T) {
	oldDir := FddsLayersDir
	FddsLayersDir = t.TempDir()
	defer func() {
		FddsLayersDir = oldDir
		fddsPlans.planned = nil
		l := &fddsLayers
		l.mu.Lock()
		l.results, l.planResults, l.convResults, l.resulted, l.planHands, l.convHands = 0, 0, 0, 0, 0, 0
		l.handResults = nil
		l.mu.Unlock()
	}()
	fddsPlans.planned = map[string]string{"6.74 discard": "4p"}
	outs := []fddsOutcome{
		{Key: "6.17 discard", Plan: "6p", Conv: "F", PlanFirst: true},
		{Key: "6.74 discard"},
		{Key: "6.3 discard"},
	}
	plan, conv := fddsShownBy(outs)
	if plan != 2 || conv != 1 {
		t.Fatalf("shown: plan %d, conversation %d", plan, conv)
	}
	fddsLayerCountResult(-7380000, plan, conv)
	fddsLayerCountResult(1200000, 0, 4)
	if st := fddsLayerStat(); !strings.Contains(st, "results: 2 hand(s) -6180000 (each, the newest last: -7380000 +1200000), the plan's shown most in 1 (-7380000), the conversation's in 1 (+1200000)") {
		t.Fatalf("status: %s", st)
	}
}

// A play at the game's timeout is the game's — not counted the same or otherwise; one before it is.
func TestAPlayAtTheGamesTimeoutIsTheGames(t *testing.T) {
	cases := map[string]fddsOutcome{
		"none":     {Answered: "2m", Played: "-"},
		"timeout":  {Answered: "6m", Played: "3m", PlayedS: 13.5},
		"same":     {Answered: "9m", Played: "9m", PlayedS: 7.0},
		"differed": {Answered: "9p", Played: "C", PlayedS: 9.0},
	}
	for want, o := range cases {
		if got := fddsPlayedHow(o); got != want {
			t.Fatalf("%+v: %s, want %s", o, got, want)
		}
	}
	if got := fddsPlayedHow(fddsOutcome{Answered: "6m", Played: "6m", PlayedS: 13.1}); got != "timeout" {
		t.Fatalf("the same tile at the timeout: %s", got)
	}
}

// The answered decisions as data: each with its window, and the plan's and the conversation's own
// answers when both answered; "" and null where not known.
func TestTheAnsweredDecisionsAsDataHaveTheirWindowAndBothAnswers(t *testing.T) {
	got := fddsOutcomesText([]fddsOutcome{
		{Key: "4.35 claim", Answered: "pong", Played: "-", AnswerS: 10.0, PlayedS: -1, ClosedS: 6.2},
		{Key: "4.22 discard", Answered: "N", Played: "N", AnswerS: 0.2, PlayedS: 2.0, Plan: "N", Conv: "W"},
	})
	want := `[["4.35 claim","pong","-",10.0,null,6.2,"","",""],["4.22 discard","N","N",0.2,2.0,null,"N","W",""]]`
	if got != want {
		t.Fatalf("\n got %s\nwant %s", got, want)
	}
	if !strings.Contains(FddsLayerTemplate, "played: "+FddsPlayedFields+" {played}") || !strings.Contains(FddsLayerHints, "played: "+FddsPlayedFields+" {played}") {
		t.Fatalf("the messages' played line without its fields")
	}
}

// The layer's conversation is given the last hand's result, by .format: its score change, "-" not known.
func TestTheLayersMessageHasTheLastHandsResult(t *testing.T) {
	defer func() { fddsLayers.lastResult = "" }()
	if r := fddsLayerLastResult(); r != "-" {
		t.Fatalf("none yet: %q", r)
	}
	fddsLayers.lastResult = "-18000000"
	if m := fddsFormat(FddsLayerTemplate, map[string]string{"result": fddsLayerLastResult()}); !strings.Contains(m, "result: -18000000 — this player's score change at the last hand's settlement") {
		t.Fatalf("%s", m)
	}
	if m := fddsFormat(FddsLayerHints, fddsLayerFields()); !strings.Contains(m, "result: -18000000 — this player's score change at the last hand's settlement") {
		t.Fatalf("the live conversations' lobby lines: %s", m)
	}
}

// Of the decisions both the plan and the conversation answered, how many were the same.
func TestThePlansAndTheConversationsAnswersAreCountedTheSameOrDiffered(t *testing.T) {
	same, differ := fddsPlanAgreed([]fddsOutcome{
		{Key: "4.9 discard", Plan: "3p", Conv: "W"}, {Key: "4.14 discard", Plan: "E"}, {Key: "4.66 discard", Plan: "2p", Conv: "1p"}, {Key: "4.38 discard", Plan: "W", Conv: "W"},
	})
	if same != 1 || differ != 2 {
		t.Fatalf("same %d, differed %d", same, differ)
	}
}
