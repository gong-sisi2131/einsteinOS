package kernel

// fdds_layers.go — the layers: what the remote decisions of the hands played so far come to, made
// on this machine, the one with the GPUs, between hands, and read by the conversations as a hint.
//
// A layer is a directory of a git repository on this machine (FddsLayersDir, in
// /root/shared-storage): <n>/infer and what it reads, written by a conversation whose commands run
// here (RoleFddsLayer: not one of RoleRunsInSandbox's, so the shadow runs them on this machine and
// writes their real output back, as a dev unit's), and kept only when the kernel, running it here,
// gets exit 0 and a line from it — as dev_verify keeps a unit by its return code and nothing a
// conversation says.  Layer n is the one made after the n-th update; the newest committed is the one
// run: the kernel judges no layer, it takes the newest (最新最强), and what a layer is made of is in
// the template given to the conversation that makes it, by .format: every hand from the first, not
// the last alone, so that the newest layer is the fullest.
//
// When: the hand is over (no new commit of the hand's ref for three deadlines, as fddsSazReap takes
// it) and the hand's ref has moved since the newest layer was made (its upto).  No decision waits
// then.  In a hand, each commit of the hand's ref read is given to the newest layer's infer here —
// KEEP_LAST(1), a commit read while one is computed waits and an older waiting one is passed over —
// and its line pushed to FddsLayerBranch as "<sha> <n>:<line>", where the decoder reads it into the
// state line as layer=<n>:<line>, beside greedy=: a hint the conversation's decision may take or
// leave, never waited for (layer=- while it is not there).  The conversation's sandbox reaches this
// machine only through GitHub, so the line goes there.

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// FddsLayersDir is the layers' git repository on this machine; empty: no layers.
var FddsLayersDir string

// FddsLayerBranch is the capture repository's branch the layers' lines are pushed to.
var FddsLayerBranch = "layers"

// RoleFddsLayer: the conversation that makes the next layer — its commands run on this machine.
const RoleFddsLayer = "fdds_layer"

// FddsLayerTemplate is the message of the conversation that makes the next layer; each {field} is
// put in by .format.
var FddsLayerTemplate = "saz layer={layer} prev_layer={prev_layer} effort={effort}\n" +
	"machine: this one, its GPUs {gpus}, its toolchain {toolchain}; write the layer in {layer_dir}, the layers before it in {layers_dir} ({prev_dir} the newest)\n" +
	"records: every hand from the first to now, not the last alone — {records_dir}, a clone of {saz_url}: {saz_branch} the capture's segments, {hand_ref} the commits carrying the hand, {answer_branch} each decision's choice, {layer_branch} each commit's line of the layer of its time; decoder={decoder}\n" +
	"last: the last hand, {hand_ref} {last_from}..{last_to}; its actions are failed when it was lost (its settlement is in its segments)\n" +
	"infer: {layer_dir}/infer CHECKOUT SHA — one line, the layer's for the commit SHA of the checkout, exit 0, within {deadline}; run here on each commit of a hand, the line put in the state line as layer={layer}:<line>\n" +
	"kept: when this conversation ends the kernel runs {layer_dir}/infer {records_dir} {last_to}: exit 0 and a line keep the layer, anything else removes it\n"

// fddsLayers is the layers' state.
var fddsLayers struct {
	mu        sync.Mutex
	updating  bool
	failedFor string // the hand's ref a layer was not kept for: not tried again until it moves
	made      int
	failed    int
	lastFrom  string // the last hand given to a layer: the hand's ref from …
	lastTo    string // … to
	inferring bool
	pending   string // KEEP_LAST(1): the newest commit read while one was computed
	inferred  int
	pushed    int
	passed    int // commits passed over for a newer one
	lastTook  time.Duration
	lastErr   string
}

// fddsLayerGitEnv: ssh as ls-remote's (its connection kept), the deploy key, and an author.
func fddsLayerGitEnv() []string {
	ssh := FddsSazSSHCommand()
	if FddsSazKey != "" {
		ssh += " -i " + FddsSazKey + " -o IdentitiesOnly=yes"
	}
	return append(os.Environ(), "GIT_SSH_COMMAND="+ssh, "GIT_TERMINAL_PROMPT=0",
		"GIT_AUTHOR_NAME=einsteinos", "GIT_AUTHOR_EMAIL=einsteinos@fdds", "GIT_COMMITTER_NAME=einsteinos", "GIT_COMMITTER_EMAIL=einsteinos@fdds")
}

// fddsLayerGit runs git in dir, bounded by timeout.
func fddsLayerGit(dir string, timeout time.Duration, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	cmd.Env = fddsLayerGitEnv()
	out, err := cmd.CombinedOutput()
	if err != nil {
		return strings.TrimSpace(string(out)), fmt.Errorf("git %s: %v: %s", args[0], err, strings.TrimSpace(string(out)))
	}
	return strings.TrimSpace(string(out)), nil
}

// fddsLayersNewest is the newest committed layer and the hand's ref it was made up to; 0 and "" when
// there is none.  A layer is a directory named by its number at the repository's HEAD.
func fddsLayersNewest(dir string) (int, string) {
	out, err := fddsLayerGit(dir, 10*time.Second, "ls-tree", "--name-only", "HEAD")
	if err != nil {
		return 0, ""
	}
	var ns []int
	for _, l := range strings.Split(out, "\n") {
		if n, err := strconv.Atoi(strings.TrimSpace(l)); err == nil && n > 0 {
			ns = append(ns, n)
		}
	}
	if len(ns) == 0 {
		return 0, ""
	}
	sort.Ints(ns)
	n := ns[len(ns)-1]
	upto, _ := fddsLayerGit(dir, 10*time.Second, "show", fmt.Sprintf("HEAD:%d/upto", n))
	return n, strings.TrimSpace(upto)
}

// fddsLayersInit makes the layers' repository when it is not there.
func fddsLayersInit(dir string) error {
	if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
		return nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	_, err := fddsLayerGit(dir, 10*time.Second, "init", "-q")
	return err
}

// fddsLayerForkFn starts the conversation that makes the next layer, in the layers' directory.
var fddsLayerForkFn = func(prompt string) (int64, error) { return ForkWithRole(prompt, FddsLayersDir, RoleFddsLayer) }

// fddsLayerGPUsFn: the GPUs of this machine, as the kernel measures them (hw_probe).
var fddsLayerGPUsFn = func() string {
	if g, ok := detectLocalGPUs(); ok && g != "" {
		return g
	}
	return "none"
}

// fddsLayerSyncTimeout bounds a clone or fetch of the capture's repository.
var fddsLayerSyncTimeout = 5 * time.Minute

// fddsLayerSync makes dir a clone of the capture's repository with every branch of it as
// origin/<branch>, checked out at the capture's branch: the records of every hand.
func fddsLayerSync(dir string) error {
	if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
		os.RemoveAll(dir)
		if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
			return err
		}
		if _, err := fddsLayerGit(filepath.Dir(dir), fddsLayerSyncTimeout, "clone", "-q", FddsSazRepo, dir); err != nil {
			return err
		}
	}
	if _, err := fddsLayerGit(dir, fddsLayerSyncTimeout, "fetch", "-q", "--prune", "origin", "+refs/heads/*:refs/remotes/origin/*"); err != nil {
		return err
	}
	_, err := fddsLayerGit(dir, time.Minute, "checkout", "-q", "-f", "--detach", "origin/"+FddsSazBranch)
	return err
}

// fddsLayerTick, at each read: a hand over whose ref moved since the newest layer was made starts the
// next layer's making, in the background — one at a time, and not again for the same ref when the
// layer it made was not kept.
func fddsLayerTick() {
	if FddsLayersDir == "" {
		return
	}
	s := &fddsSaz
	s.mu.Lock()
	head, newAt := s.head, s.newAt
	s.mu.Unlock()
	over := head != "" && (newAt.IsZero() || fddsSazNow().Sub(newAt) >= 3*FddsShadowDeadline)
	if !over {
		return
	}
	l := &fddsLayers
	l.mu.Lock()
	if l.updating || l.failedFor == head {
		l.mu.Unlock()
		return
	}
	n, upto := fddsLayersNewest(FddsLayersDir)
	if upto == head {
		l.mu.Unlock()
		return
	}
	l.updating = true
	l.mu.Unlock()
	go fddsLayerUpdate(n, upto, head)
}

// fddsLayerUpdate makes layer n+1 from the records up to the hand's ref at head: the conversation
// that writes it is started with the template's fields and waited for.
func fddsLayerUpdate(n int, upto, head string) {
	l := &fddsLayers
	defer func() {
		l.mu.Lock()
		l.updating = false
		l.mu.Unlock()
	}()
	if err := fddsLayersInit(FddsLayersDir); err != nil {
		log.Printf("[fdds_layers] %s: %v", FddsLayersDir, err)
		return
	}
	records := FddsLayersDir + ".records"
	if err := fddsLayerSync(records); err != nil {
		log.Printf("[fdds_layers] the records (%s): %v; the layer is made at the next read", records, err)
		return
	}
	next := n + 1
	layerDir := filepath.Join(FddsLayersDir, strconv.Itoa(next))
	os.RemoveAll(layerDir)
	if err := os.MkdirAll(layerDir, 0o755); err != nil {
		log.Printf("[fdds_layers] %v", err)
		return
	}
	from := upto
	if from == "" {
		from = "-"
	}
	l.mu.Lock()
	l.lastFrom, l.lastTo = from, head
	l.mu.Unlock()
	url := FddsSazURL
	if url == "" {
		url = FddsSazRepo
	}
	prompt := fddsFormat(FddsLayerTemplate, map[string]string{
		"layer": strconv.Itoa(next), "prev_layer": strconv.Itoa(n), "effort": os.Getenv("EINSTEINOS_FDDS_EFFORT"),
		"gpus": fddsLayerGPUsFn(), "toolchain": toolchainPATH(),
		"layer_dir": layerDir, "layers_dir": FddsLayersDir, "prev_dir": fddsLayerPrevDir(n),
		"records_dir": records, "saz_url": url, "saz_branch": FddsSazBranch, "hand_ref": FddsSazHandRef,
		"answer_branch": FddsSazAnswerBranch, "layer_branch": FddsLayerBranch, "decoder": FddsSazDecoder,
		"last_from": from, "last_to": head, "deadline": FddsShadowDeadline.String(),
	})
	t0 := time.Now()
	pid, err := fddsLayerForkFn(prompt)
	if err != nil {
		log.Printf("[fdds_layers] layer %d: fork: %v", next, err)
		return
	}
	log.Printf("[fdds_layers] layer %d: the hand's ref %s..%s, made by pid %d on this machine", next, short7(from), short7(head), pid)
	fddsWaitFn(pid)
	log.Printf("[fdds_layers] layer %d: pid %d ended after %.0fs", next, pid, time.Since(t0).Seconds())
}

// fddsLayerPrevDir: the newest layer's directory, "-" when there is none.
func fddsLayerPrevDir(n int) string {
	if n == 0 {
		return "-"
	}
	return filepath.Join(FddsLayersDir, strconv.Itoa(n))
}
