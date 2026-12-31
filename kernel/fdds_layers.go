package kernel

// fdds_layers.go — the layers: the actions of the hands played so far, abstracted as Lean, made on
// this machine between hands and read by the live conversations in the lobby, the newest first.
//
// A layer is a directory of a git repository on this machine (FddsLayersDir, in
// /root/shared-storage): <n>/<Module>.lean, written by a conversation whose commands run here
// (RoleFddsLayer: not one of RoleRunsInSandbox's, so the shadow runs them on this machine and writes
// their real output back, as a dev unit's) — the theorize of the last hand, its records the
// reference — and kept when it holds a .lean file: not proved, not sent to Axle.  No model is
// trained: the decision is the live conversation's, the layers its input.  Layer n is the one made
// after the n-th update; the newest committed is the newest (最新最强), and what a layer is made of
// is in the template given to the conversation that makes it, by .format: every hand from the
// first, not the last alone.
//
// When: the hand is over (no new commit of the hand's ref for three deadlines, as fddsSazReap takes
// it) and the hand's ref has moved since the newest layer was made (its upto).  No decision waits
// then.  A layer kept is put on FddsLayerBranch of the capture's repository at the theory's place,
// the conversations waiting in the lobby are told of every layer, the newest first, and in a hand
// each commit read gets "<sha> <n>:<place>" there, which the decoder puts in the state line beside
// greedy= as layer=<n>:<place>.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"google.golang.org/adk/v2/net/fiddler"
	"google.golang.org/adk/v2/net/nnmj"
)

// FddsLayersDir is the layers' git repository on this machine; empty: no layers.
var FddsLayersDir string

// FddsLayerBranch is the capture repository's branch the layers' lines are pushed to.
var FddsLayerBranch = "layers"

// RoleFddsLayer: the conversation that makes the next layer — its commands run on this machine.
const RoleFddsLayer = "fdds_layer"

// FddsPlayedFields names the fields of each entry of {played} (fddsOutcomesText), the data's shape.
const FddsPlayedFields = "[decision, answer shown, played, answer s, played s, window s, the plan's, the conversation's, the conversation's script]"

// FddsLayerTemplate is the message of the conversation that makes the next layer; each {field} is
// put in by .format.
var FddsLayerTemplate = "saz layer={layer} prev_layer={prev_layer} effort={effort}\n" +
	"machine: this one, its toolchain {toolchain}; write the layer in {layer_dir}, the layers before it in {layers_dir} ({prev_dir} the newest)\n" +
	"records: every hand from the first to now, not the last alone — {records_dir}, a clone of {saz_url}: {saz_branch} the capture's segments, {hand_ref} the commits carrying the hand, {answer_branch} each decision's choice, {layer_branch} the layers; decoder={decoder}\n" +
	"last: the last hand, {hand_ref} {last_from}..{last_to}, {answered} of its commits answered on {answer_branch} (the remote decisions); its actions are failed when it was lost (its settlement is in its segments)\n" +
	"played: " + FddsPlayedFields + " {played}\n" +
	"result: {result} — this player's score change at the last hand's settlement\n" +
	"lean: the last hand's actions as Lean, {layer_dir}/<Module>.lean — not proved, no Axle\n" +
	"decoder here: {decoder_here} — the decoder above, on this machine, its sha256 checked\n" +
	"kept: when this conversation ends the kernel keeps the layer when {layer_dir} holds a .lean file\n"

// fddsLayers is the layers' state.
var fddsLayers struct {
	mu           sync.Mutex
	updating     bool
	failedFor    string // the hand's ref a layer was not kept, or not made, for: not tried again until it moves
	skipped      int    // hands with no decision answered: no layer after the base made from them
	brokenOff    int    // hands whose segments hold no settlement: the capture broke off, no hand over
	followed     int    // answered decisions played as answered
	differed     int    // answered decisions played otherwise (the marker clicked elsewhere, or not followed)
	unplayed     int    // answered decisions after which this player made no action
	beforeAnswer int    // answered decisions played before their answer was on the answers branch
	autoPlayed   int    // answered decisions played at the game's timeout (FddsAutoPlayAfter): by the game
	closedFirst  int    // answered decisions the game went past before their answer came
	// the hands' results (this player's score change at each settlement), all and by whose answers
	// were mostly the ones shown — the plan's or the conversation's
	results, planResults, convResults int64
	resulted, planHands, convHands    int
	lastResult                        string        // the last hand's result as given to the layer's conversation, "-" not known
	planSame, planDiffer              int           // decisions both the plan and the conversation answered: the same, differed
	scripted                          int           // decisions whose conversation's answer came out of its own script (fdds_script.go)
	handResults                       []int64       // each hand's result, the newest last (at most fddsHandResultsKept)
	lastOutcomes                      []fddsOutcome // the last hand's
	syncWait                          time.Time     // the records not fetched: not tried again before this
	syncFailed                        int
	made                              int
	failed                            int
	prevHead                          string // the layers' repository's HEAD before the layer being made: back to it when it is not kept
	lastFrom                          string // the last hand given to a layer: the hand's ref from …
	lastTo                            string // … to
	inferring                         bool   // a commit's line being pushed
	pending                           string // KEEP_LAST(1): the newest commit read while one was pushed
	inferred                          int
	pushed                            int
	passed                            int // commits passed over for a newer one
	lastTook                          time.Duration
	lastErr                           string
	lobby                             bool   // a layer kept the pool's conversations waiting are not yet told of
	listHead                          string // the layers' repository's HEAD {layers} was read at
	list                              string // {layers}
}

// fddsLayerGitEnv: ssh as ls-remote's (its connection kept), the deploy key, and an author.
func fddsLayerGitEnv() []string { return fddsLayerGitEnvSSH(FddsSazSSHCommand()) }

// fddsLayerRecordsSSH is the records' ssh: a connection of its own, not the one the 1 s reads share
// (ControlMaster), and patient.  12/22 15:13–16:26 on linux1 the records' fetches went through the
// reads' connection: the reads waited behind them (longest 317 s), its keep-alive (15 s, twice)
// unanswered under the load closed it ("read from master failed: Broken pipe"), the fetch with it.
func fddsLayerRecordsSSH() string {
	return "ssh -o BatchMode=yes -o ConnectTimeout=20 -o StrictHostKeyChecking=accept-new" +
		" -o ControlMaster=no -o ControlPath=none -o ServerAliveInterval=30 -o ServerAliveCountMax=10"
}

// fddsLayerGitEnvSSH: git's environment with the given ssh, the deploy key, and an author.
func fddsLayerGitEnvSSH(ssh string) []string {
	if FddsSazKey != "" {
		ssh += " -i " + FddsSazKey + " -o IdentitiesOnly=yes"
	}
	return append(os.Environ(), "GIT_SSH_COMMAND="+ssh, "GIT_TERMINAL_PROMPT=0",
		"GIT_AUTHOR_NAME=einsteinos", "GIT_AUTHOR_EMAIL=einsteinos@fdds", "GIT_COMMITTER_NAME=einsteinos", "GIT_COMMITTER_EMAIL=einsteinos@fdds")
}

// fddsLayerGit runs git in dir, bounded by timeout.
func fddsLayerGit(dir string, timeout time.Duration, args ...string) (string, error) {
	return fddsLayerGitWith(fddsLayerGitEnv(), dir, timeout, args...)
}

// fddsLayerRecordsGit runs git in the records' repository, on their own ssh connection.
func fddsLayerRecordsGit(dir string, timeout time.Duration, args ...string) (string, error) {
	return fddsLayerGitWith(fddsLayerGitEnvSSH(fddsLayerRecordsSSH()), dir, timeout, args...)
}

// fddsLayerGitWith runs git in dir with env, bounded by timeout.
func fddsLayerGitWith(env []string, dir string, timeout time.Duration, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	cmd.Env = env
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

// fddsLayerSyncTimeout bounds one fetch of the records (a killed fetch keeps nothing of its own).
var fddsLayerSyncTimeout = 30 * time.Minute

// fddsLayerDeepen is how many commits a fetch of the records goes back at a time.
var fddsLayerDeepen = 200

// fddsLayerRetry: after the records could not be fetched, the time before they are tried again.
var fddsLayerRetry = time.Minute

// errFddsHandOn: the records' fetch stopped because a hand began.
var errFddsHandOn = fmt.Errorf("a hand began: the records' fetch is taken up again when it is over")

// fddsLayerHandOn: a hand is being played — a commit of its ref read within three deadlines.
func fddsLayerHandOn() bool {
	s := &fddsSaz
	s.mu.Lock()
	newAt := s.newAt
	s.mu.Unlock()
	return !newAt.IsZero() && fddsSazNow().Sub(newAt) < 3*FddsShadowDeadline
}

// fddsLayerSync makes dir a clone of the capture's repository with every branch as origin/<branch>,
// checked out at the capture's branch: the records of every hand.  Not one clone, which a dropped
// connection throws away whole and which takes the line from the 1 s reads while it runs (12/22
// 14:52: the first one hung up after 2m22s, an ls-remote killed with it): a fetch of the newest
// fddsLayerDeepen commits, then deeper by as many at a time, each fetch kept when the next fails;
// and none while a hand is played — the fetch stops there and goes on after it.
func fddsLayerSync(dir string) error {
	refs := "+refs/heads/*:refs/remotes/origin/*"
	if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
		os.RemoveAll(dir)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		if _, err := fddsLayerGit(dir, time.Minute, "init", "-q"); err != nil {
			return err
		}
		if _, err := fddsLayerGit(dir, time.Minute, "remote", "add", "origin", FddsSazRepo); err != nil {
			return err
		}
	}
	fddsLayerUnlock(dir)
	if _, err := fddsLayerGit(dir, 10*time.Second, "rev-parse", "--verify", "-q", "refs/remotes/origin/"+FddsSazBranch); err != nil {
		if _, err := fddsLayerRecordsGit(dir, fddsLayerSyncTimeout, "fetch", "-q", "--depth", strconv.Itoa(fddsLayerDeepen), "origin", refs); err != nil {
			return err
		}
	}
	for {
		sh, err := fddsLayerGit(dir, 10*time.Second, "rev-parse", "--is-shallow-repository")
		if err != nil {
			return err
		}
		if sh != "true" {
			break
		}
		if fddsLayerHandOn() {
			return errFddsHandOn
		}
		if _, err := fddsLayerRecordsGit(dir, fddsLayerSyncTimeout, "fetch", "-q", "--deepen", strconv.Itoa(fddsLayerDeepen), "origin", refs); err != nil {
			return err
		}
	}
	if _, err := fddsLayerRecordsGit(dir, fddsLayerSyncTimeout, "fetch", "-q", "--prune", "origin", refs); err != nil {
		return err
	}
	_, err := fddsLayerGit(dir, time.Minute, "checkout", "-q", "-f", "--detach", "origin/"+FddsSazBranch)
	return err
}

// fddsLayerUnlock removes the locks a git of the records' left when it was killed (its deadline):
// only one of the kernel's runs there at a time, so a lock at the start of a fetch is a dead one's.
// 12/22 15:30 a fetch killed left shallow.lock, and every fetch after it, every 3 min for an hour,
// stopped at it ("Another git process seems to be running … opened by 'git commit'").
func fddsLayerUnlock(dir string) {
	g := filepath.Join(dir, ".git")
	for _, f := range []string{"shallow.lock", "index.lock", "HEAD.lock", "config.lock", "packed-refs.lock", "FETCH_HEAD.lock"} {
		if os.Remove(filepath.Join(g, f)) == nil {
			log.Printf("[fdds_layers] the records: %s, left by a git killed, removed", f)
		}
	}
	filepath.Walk(filepath.Join(g, "refs"), func(p string, fi os.FileInfo, err error) error {
		if err == nil && !fi.IsDir() && strings.HasSuffix(p, ".lock") && os.Remove(p) == nil {
			log.Printf("[fdds_layers] the records: %s, left by a git killed, removed", strings.TrimPrefix(p, g+"/"))
		}
		return nil
	})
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
	// a layer kept: the conversations waiting in the lobby are told, here where no hand is played —
	// one kept while a hand began waits for it to be over
	if l.lobby {
		l.lobby = false
		l.mu.Unlock()
		fddsLayerLobbyFn()
		l.mu.Lock()
	}
	if l.updating || l.failedFor == head || fddsSazNow().Before(l.syncWait) {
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
		l.mu.Lock()
		l.syncFailed++
		l.syncWait = fddsSazNow().Add(fddsLayerRetry)
		l.mu.Unlock()
		log.Printf("[fdds_layers] the records (%s): %v; fetched on from where they are in %s", records, fddsTail(err.Error(), 200), fddsLayerRetry)
		return
	}
	// a hand is over when its settlement is in its segments, not when its ref stopped: 12/29 12:09:47
	// PC1's network came back, the game socket closed after 38 segments and the hand went on on
	// another (1105), sealed nowhere; 30 s after the last commit the kernel took the hand for over
	// and made a layer from a hand broken off at its fourth decision
	if ok, why := fddsLayerSettledFn(records, head); !ok {
		l.mu.Lock()
		l.brokenOff++
		l.failedFor = head
		l.mu.Unlock()
		log.Printf("[fdds_layers] the hand %s..%s is not settled in its segments (%s): its capture broke off — not a hand over, no layer; layer %d stays the newest", dash7(upto), short7(head), why, n)
		return
	}
	// what was answered and what was played at each decision, the server's taking of it whatever was
	// clicked: logged, counted — the person, 12/29: 点错了就应该反馈给kernel
	var handOuts []fddsOutcome
	if outs, err := fddsLayerOutcomesFn(records, head); err != nil {
		log.Printf("[fdds_layers] the hand %s..%s: answered against played not read: %v", dash7(upto), short7(head), err)
	} else {
		followed, differed, none, late, auto, closed, scripted := 0, 0, 0, 0, 0, 0, 0
		secs := func(v float64) string {
			if v < 0 {
				return "?"
			}
			return fmt.Sprintf("%.1fs", v)
		}
		for _, o := range outs {
			mark := ""
			switch fddsPlayedHow(o) {
			case "closed":
				closed++
				mark = fmt.Sprintf(" (closed %.1fs after it, before its answer)", o.ClosedS)
			case "none":
				none++
				mark = " (none played after it)"
			case "timeout":
				auto++
				mark = " (at the game's timeout: played by the game, not counted the same or otherwise)"
			case "same":
				followed++
			default:
				differed++
				mark = " (differed)"
			}
			if o.Late {
				late++
				mark += " — played before the answer was there"
			}
			if o.Script != "" {
				scripted++
				mark += " — the conversation's out of its own " + o.Script
			}
			log.Printf("[fdds_layers] %s: answered %s (%s after it), played %s (%s after it)%s%s", o.Key, o.Answered, secs(o.AnswerS), o.Played, secs(o.PlayedS), mark, fddsBothText(o, secs))
		}
		l.mu.Lock()
		l.scripted += scripted
		l.followed += followed
		l.differed += differed
		l.unplayed += none
		l.beforeAnswer += late
		l.autoPlayed += auto
		l.closedFirst += closed
		l.lastOutcomes = outs
		l.mu.Unlock()
		handOuts = outs
	}
	// the hand's result — this player's score change at its settlement — beside whose answers were the
	// ones shown: what the plan's and the conversation's are compared by, not whether the disc was
	// followed (12/30 07:41:45: 11 of 11 the plan's "the same", the disc the player followed); the
	// person, 12/30: 对照加上这一局的结果（结算里的输赢分数）
	fddsLayers.mu.Lock()
	fddsLayers.lastResult = "-" // not known until read
	fddsLayers.mu.Unlock()
	if res, ok, err := fddsLayerResultFn(records, head); err != nil {
		log.Printf("[fdds_layers] the hand %s..%s: its result not read: %v", dash7(upto), short7(head), err)
	} else if ok {
		fddsLayers.mu.Lock()
		fddsLayers.lastResult = fmt.Sprintf("%+d", res)
		fddsLayers.mu.Unlock()
		plan, conv := fddsShownBy(handOuts)
		same, differ := fddsPlanAgreed(handOuts)
		log.Printf("[fdds_layers] the hand %s..%s: result %+d — %d decision(s) shown from the plan, %d from the conversation; where both answered, %d the same, %d differed", dash7(upto), short7(head), res, plan, conv, same, differ)
		fddsLayers.mu.Lock()
		fddsLayers.planSame += same
		fddsLayers.planDiffer += differ
		fddsLayers.mu.Unlock()
		fddsLayerCountResult(res, plan, conv)
	}
	// layer 1 is the base, from the records as they are; a layer after it is made from what the remote
	// decisions of the last hand were — none on the answers branch for its commits, nothing new to
	// make it from, and the newest stays
	answered := fddsLayerAnswered(records, upto, head)
	if n >= 1 && answered == 0 {
		l.mu.Lock()
		l.skipped++
		l.failedFor = head
		l.mu.Unlock()
		log.Printf("[fdds_layers] no layer %d: the hand %s..%s has no decision answered on %s; layer %d stays the newest", n+1, dash7(upto), short7(head), FddsSazAnswerBranch, n)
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
	url := fddsURLWithoutCredentials(FddsSazURL)
	if url == "" {
		url = FddsSazRepo
	}
	content := fddsFormat(FddsLayerTemplate, map[string]string{
		"layer": strconv.Itoa(next), "prev_layer": strconv.Itoa(n), "effort": os.Getenv("EINSTEINOS_FDDS_EFFORT"),
		"toolchain": fddsLayerToolchainHere(),
		"layer_dir": layerDir, "layers_dir": FddsLayersDir, "prev_dir": fddsLayerPrevDir(n),
		"records_dir": records, "saz_url": url, "saz_branch": FddsSazBranch, "hand_ref": FddsSazHandRef,
		"answer_branch": FddsSazAnswerBranch, "layer_branch": FddsLayerBranch, "decoder": FddsSazDecoder,
		"last_from": from, "last_to": head, "deadline": FddsShadowDeadline.String(), "answered": strconv.Itoa(answered), "played": fddsOutcomesText(handOuts),
		"result":       fddsLayerLastResult(),
		"decoder_here": fddsLayerDecoderHere(),
	})
	// in the shell every prompt of the kernel's is put in (bagu.go: the person's own words, the
	// content inserted, .format): 12/22 17:04 and 17:47 the fields alone were answered with a
	// page of text and no command, twice, and nothing was written
	prompt := Bagu(fmt.Sprintf(fddsLayerWhereFmt, records, url), fmt.Sprintf(fddsLayerWhatFmt, from, head, next), content, "1", spawnTo())
	prevHead, _ := fddsLayerGit(FddsLayersDir, 10*time.Second, "rev-parse", "-q", "--verify", "HEAD")
	l.mu.Lock()
	l.prevHead = prevHead
	l.mu.Unlock()
	t0 := time.Now()
	pid, err := fddsLayerForkFn(prompt)
	if err != nil {
		log.Printf("[fdds_layers] layer %d: fork: %v", next, err)
		return
	}
	log.Printf("[fdds_layers] layer %d: the hand's ref %s..%s, made by pid %d on this machine", next, short7(from), short7(head), pid)
	fddsWaitFn(pid)
	log.Printf("[fdds_layers] layer %d: pid %d ended after %.0fs", next, pid, time.Since(t0).Seconds())
	fddsLayerKeep(next, layerDir, from, head, fddsLayerConvFn(pid))
}

// fddsLayerKeep keeps the layer when its conversation wrote a .lean file in it — committed to the
// layers' repository with the hand's ref it was made up to; with none it is removed, and the same ref
// makes no other until it moves.  Not proved, not sent to Axle (lean_gate): the person, 12/23, the
// action abstracted needs no proof.  What the conversation said of its layer is not an input.
func fddsLayerKeep(n int, layerDir, from, head, conv string) {
	l := &fddsLayers
	fail := func(why string) {
		// what the conversation committed of it in the layers' repository goes too: the newest is
		// read from HEAD
		l.mu.Lock()
		prev := l.prevHead
		l.mu.Unlock()
		if prev != "" {
			fddsLayerGit(FddsLayersDir, time.Minute, "reset", "-q", "--hard", prev)
		} else {
			fddsLayerGit(FddsLayersDir, time.Minute, "update-ref", "-d", "HEAD")
		}
		os.RemoveAll(layerDir)
		l.mu.Lock()
		l.failed++
		l.failedFor = head
		l.mu.Unlock()
		log.Printf("[fdds_layers] layer %d not kept: %s; layer %d stays the newest", n, why, n-1)
	}
	mods := fddsLayerModules(layerDir)
	if len(mods) == 0 {
		fail("no .lean file in " + layerDir)
		return
	}
	if err := os.WriteFile(filepath.Join(layerDir, "upto"), []byte(head+"\n"), 0o644); err != nil {
		fail(err.Error())
		return
	}
	// on the layers' branch, where the live conversations' sandboxes read it (they reach this machine
	// only through GitHub), at the theory's place (theory_store): the hand's head the reference, the
	// hand's range the plan, the conversation that wrote it; its path kept beside it, for the fields
	plan := newTheoryPlanRef(head, [][]string{{from + ".." + head}})
	at := plan.ChunkDir(1, conv)
	if err := fddsLayerPutOnBranch(layerDir, mods, plan, at, fmt.Sprintf("layer %d: the hand %s..%s, %d module(s)", n, dash7(from), short7(head), len(mods))); err != nil {
		fail("on " + FddsLayerBranch + ": " + err.Error())
		return
	}
	if err := os.WriteFile(filepath.Join(layerDir, "at"), []byte(at+"\n"), 0o644); err != nil {
		fail(err.Error())
		return
	}
	if _, err := fddsLayerGit(FddsLayersDir, 10*time.Minute, "add", "-A", strconv.Itoa(n)); err != nil {
		fail(err.Error())
		return
	}
	if _, err := fddsLayerGit(FddsLayersDir, time.Minute, "commit", "-q", "--allow-empty", "-m", fmt.Sprintf("layer %d: the hand's ref up to %s; %d module(s): %s", n, head, len(mods), strings.Join(mods, " "))); err != nil {
		fail(err.Error())
		return
	}
	l.mu.Lock()
	l.made++
	l.lobby = true
	l.mu.Unlock()
	log.Printf("[fdds_layers] layer %d kept: %d module(s) up to %s; it is the newest", n, len(mods), short7(head))
}

// fddsLayerLobbyFn tells the pool's conversations waiting of the layers (fddsSazLobby).
var fddsLayerLobbyFn = func() { fddsSazLobby() }

// fddsLayerConvFn: the conversation a pid was, once it ended ("" when not known).
var fddsLayerConvFn = func(pid int64) string {
	if m := getMeta(pid); m != nil {
		return m.ConvID
	}
	return ""
}

// fddsLayerLive is the clone of the capture's repository the kernel pushes the layers' branch from
// (FddsLayersDir.live), made when it is not there.
func fddsLayerLive() (string, error) {
	live := FddsLayersDir + ".live"
	if _, err := os.Stat(filepath.Join(live, ".git")); err == nil {
		return live, nil
	}
	os.RemoveAll(live)
	os.MkdirAll(live, 0o755)
	if _, err := fddsLayerGit(live, time.Minute, "init", "-q"); err != nil {
		return "", err
	}
	if _, err := fddsLayerGit(live, time.Minute, "remote", "add", "origin", FddsSazRepo); err != nil {
		return "", err
	}
	return live, nil
}

// fddsLayerBranchTip fetches the layers' branch as it is at the origin (its tip alone): its commit,
// "" when there is none yet.
func fddsLayerBranchTip(dir string) string {
	if _, e := fddsLayerGit(dir, FddsShadowDeadline, "fetch", "-q", "--depth", "1", "origin", "+refs/heads/"+FddsLayerBranch+":refs/remotes/origin/"+FddsLayerBranch); e != nil {
		return ""
	}
	p, _ := fddsLayerGit(dir, 10*time.Second, "rev-parse", "refs/remotes/origin/"+FddsLayerBranch)
	return p
}

// fddsLayerPutOnBranch puts a layer's modules on the layers' branch at path at, with its plan's
// plan.json, on what the branch holds (every layer before it stays), and pushes it; refused because
// the branch moved meanwhile, it is made again on what is there, once.
func fddsLayerPutOnBranch(layerDir string, mods []string, plan theoryPlanRef, at, msg string) error {
	live, err := fddsLayerLive()
	if err != nil {
		return err
	}
	for try := 0; try < 2; try++ {
		parent := fddsLayerBranchTip(live)
		idx := filepath.Join(live, ".git", "layer-index")
		os.Remove(idx)
		env := append(fddsLayerGitEnv(), "GIT_INDEX_FILE="+idx)
		g := func(args ...string) (string, error) { return fddsLayerGitWith(env, live, time.Minute, args...) }
		if parent != "" {
			if _, err = g("read-tree", parent); err != nil {
				return err
			}
		}
		put := func(file, path string) error {
			blob, e := g("hash-object", "-w", file)
			if e != nil {
				return e
			}
			_, e = g("update-index", "--add", "--cacheinfo", "100644,"+blob+","+path)
			return e
		}
		pf := filepath.Join(live, ".git", "layer-plan.json")
		os.WriteFile(pf, plan.Manifest(), 0o644)
		if err = put(pf, plan.PlanFile()); err != nil {
			return err
		}
		for _, m := range mods {
			if err = put(filepath.Join(layerDir, filepath.FromSlash(m)), at+"/"+m); err != nil {
				return err
			}
		}
		tree, e := g("write-tree")
		if e != nil {
			return e
		}
		args := []string{"commit-tree", tree, "-m", msg}
		if parent != "" {
			args = append(args, "-p", parent)
		}
		c, e := g(args...)
		if e != nil {
			return e
		}
		if _, err = fddsLayerGit(live, FddsShadowDeadline, "push", "-q", "origin", c+":refs/heads/"+FddsLayerBranch); err == nil {
			return nil
		}
	}
	return err
}

// fddsLayerModules: the .lean files under a layer's directory, by their paths in it, sorted.
func fddsLayerModules(layerDir string) []string {
	var mods []string
	filepath.WalkDir(layerDir, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(p, ".lean") {
			if r, e := filepath.Rel(layerDir, p); e == nil {
				mods = append(mods, filepath.ToSlash(r))
			}
		}
		return nil
	})
	sort.Strings(mods)
	return mods
}

// fddsTail: the last n bytes of s, one line.
func fddsTail(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > n {
		return "…" + s[len(s)-n:]
	}
	return s
}

// %[1]s the records' clone on this machine, %[2]s the capture's repository
const fddsLayerWhereFmt = "这台机器上的 %[1]s（%[2]s 从第一局到现在的全部记录）"

// %[1]s %[2]s the last hand's range of the hand's ref, %[3]d the layer
const fddsLayerWhatFmt = "上一局（hand %[1]s..%[2]s）已经结束，第 %[3]d 层在这台机器上做"

// fddsURLWithoutCredentials is the repository's URL as a message may name it: no user, no token.  The
// layer's conversation's commands run on this machine, whose git the kernel's own (its deploy key,
// the records' clone) — 12/28 10:05 tokyo-a1 the layer's conversation, its message naming
// FddsSazURL with its token inside beside the shell's [THIS MACHINE] (the kernel holds that machine's
// credentials; they are not yours), took the message for an injection and ran nothing, twice.
func fddsURLWithoutCredentials(u string) string {
	p, err := url.Parse(u)
	if err != nil || p.User == nil {
		return u
	}
	p.User = nil
	return p.String()
}

// fddsLayerToolchainHere: the toolchain's directories that are on this machine, "-" when none is —
// not the configured ones as if they were (12/28 tokyo-a1, no accelerator: the message said
// /usr/local/corex/bin, which is not there).
func fddsLayerToolchainHere() string {
	var here []string
	for _, d := range toolchainDirs {
		if st, err := os.Stat(d); err == nil && st.IsDir() {
			here = append(here, d)
		}
	}
	if len(here) == 0 {
		return "-"
	}
	return strings.Join(here, ":")
}

// fddsLayerPrevDir: the newest layer's directory, "-" when there is none.
func fddsLayerPrevDir(n int) string {
	if n == 0 {
		return "-"
	}
	return filepath.Join(FddsLayersDir, strconv.Itoa(n))
}

// fddsLayerSaw takes a new commit of the hand's ref read: the newest layer's place is pushed for it, in
// the background — KEEP_LAST(1): while one is pushed the newest read waits and an older waiting one is
// passed over.
func fddsLayerSaw(h string) {
	if FddsLayersDir == "" {
		return
	}
	l := &fddsLayers
	l.mu.Lock()
	if l.inferring {
		if l.pending != "" {
			l.passed++
		}
		l.pending = h
		l.mu.Unlock()
		return
	}
	l.inferring = true
	l.mu.Unlock()
	go func() {
		for {
			fddsLayerLine(h)
			l.mu.Lock()
			if l.pending == "" {
				l.inferring = false
				l.mu.Unlock()
				return
			}
			h, l.pending = l.pending, ""
			l.mu.Unlock()
		}
	}()
}

// fddsLayerLine pushes "<sha> <n>:<place>" to FddsLayerBranch for commit h of the hand: the newest
// layer and where it is on the branch, which the decoder in the conversation's sandbox reads into the
// state line as layer=<n>:<place>.  Nothing is run and nothing of the hand fetched: no model, the
// decision the conversation's (12/23).  No layer, or one not on the branch (made before the layers
// were Lean): nothing is pushed, and the state line says layer=-.
func fddsLayerLine(h string) {
	n, _ := fddsLayersNewest(FddsLayersDir)
	if n == 0 {
		return
	}
	at, err := fddsLayerGit(FddsLayersDir, 10*time.Second, "show", fmt.Sprintf("HEAD:%d/at", n))
	if err != nil || strings.TrimSpace(at) == "" {
		return
	}
	l := &fddsLayers
	t0 := time.Now()
	live, err := fddsLayerLive()
	if err == nil {
		err = fddsLayerPush(live, fmt.Sprintf("%s %d:%s", h, n, strings.TrimSpace(at)))
	}
	if err != nil {
		l.mu.Lock()
		l.lastErr = err.Error()
		l.mu.Unlock()
		log.Printf("[fdds_layers] %s: layer %d: %v", short7(h), n, err)
		return
	}
	l.mu.Lock()
	l.inferred++
	l.pushed++
	l.lastTook = time.Since(t0)
	l.lastErr = ""
	l.mu.Unlock()
	log.Printf("[fdds_layers] %s: layer=%d:%s (%.2fs)", short7(h), n, strings.TrimSpace(at), time.Since(t0).Seconds())
}

// fddsLayerPush puts msg, a commit with the tip's tree, on FddsLayerBranch as it is at the origin and
// pushes it; refused because the branch moved meanwhile, it is made again on what is there, once.
func fddsLayerPush(dir, msg string) error {
	var err error
	for try := 0; try < 2; try++ {
		parent := fddsLayerBranchTip(dir)
		// the tip's tree, the layers' modules on it, stays: a line is a commit of nothing more
		tree, e := fddsLayerGit(dir, 10*time.Second, "hash-object", "-t", "tree", "-w", "/dev/null")
		if parent != "" {
			tree, e = fddsLayerGit(dir, 10*time.Second, "rev-parse", parent+"^{tree}")
		}
		if e != nil {
			return e
		}
		args := []string{"commit-tree", tree, "-m", msg}
		if parent != "" {
			args = append(args, "-p", parent)
		}
		c, e := fddsLayerGit(dir, 10*time.Second, args...)
		if e != nil {
			return e
		}
		if _, err = fddsLayerGit(dir, FddsShadowDeadline, "push", "-q", "origin", c+":refs/heads/"+FddsLayerBranch); err == nil {
			return nil
		}
	}
	return err
}

// FddsLayerHints is the line of the live conversations' first message that says what the state line's
// hints are and where the last hand is, its {fields} those of fddsLayerFields, put in by .format.
var FddsLayerHints = "hints: layer=<n>:<place> the newest layer {layer} (from every hand up to {hand_ref} {layer_upto}) and its place on {layers_repo} {layer_branch}, - until pushed; not waited for\n" +
	"last: the last hand, {hand_ref} {last_from}..{last_to}, its actions and the hints beside them on {layers_repo} {answer_branch} and {layer_branch}; failed when it was lost\n" +
	"played: " + FddsPlayedFields + " {played}\n" +
	"result: {result} — this player's score change at the last hand's settlement\n" +
	"layers: {layers_repo} {layer_branch} 上的 lean，在大厅的时候，进入游戏前，尽量从新的往旧的读：\n{layers}"

// fddsRepoName: a repository's name without its credentials or scheme — github.com/<owner>/<repo> of
// git@github.com:<owner>/<repo>.git or https://<token>@github.com/<owner>/<repo>.git; "-" for none.
// 12/31 03:43 632203f7 looked for the layers in gong-sisi2131/einsteinOS, the decoder's repository,
// and found none: the layers' branch was named, its repository not.
func fddsRepoName(repo string) string {
	r := strings.TrimSuffix(strings.TrimSpace(repo), ".git")
	if r == "" {
		return "-"
	}
	if i := strings.Index(r, "://"); i >= 0 {
		r = r[i+3:]
	}
	if i := strings.LastIndex(r, "@"); i >= 0 {
		r = r[i+1:]
	}
	return strings.Replace(r, ":", "/", 1)
}

// a line of {layers}: %[1]d the layer, %[2]s %[3]s the hand it was made from, %[4]s where it is
const fddsLayersLineFmt = "  layer %[1]d: hand %[2]s..%[3]s, %[4]s\n"

// fddsLayersList is {layers}: every layer committed, the newest first, each with the hand it was made
// from and its place — the repository, the layers' branch and the path, one line each (12/31 03:43
// 66684a67 took .einsteinOS/theory/… for a path of the answers branch, found layer 9 there and
// fetched branch after branch to find layer 14) ("-" for one not there: made before the layers were Lean);
// "  -" with none.  Read again only when the layers' repository's HEAD moved: the fields are put in
// each message of a hand too.
func fddsLayersList() string {
	head, err := fddsLayerGit(FddsLayersDir, 10*time.Second, "rev-parse", "-q", "--verify", "HEAD")
	if err != nil || head == "" {
		return "  -\n"
	}
	l := &fddsLayers
	l.mu.Lock()
	if l.listHead == head {
		t := l.list
		l.mu.Unlock()
		return t
	}
	l.mu.Unlock()
	n, _ := fddsLayersNewest(FddsLayersDir)
	show := func(i int, f string) string {
		if i < 1 {
			return ""
		}
		v, err := fddsLayerGit(FddsLayersDir, 10*time.Second, "show", fmt.Sprintf("HEAD:%d/%s", i, f))
		if err != nil {
			return ""
		}
		return strings.TrimSpace(v)
	}
	var b strings.Builder
	for i := n; i >= 1; i-- {
		where := "-"
		if at := show(i, "at"); at != "" { // its whole place: repository, branch, path
			where = fddsRepoName(FddsSazRepo) + " " + FddsLayerBranch + ":" + at
		}
		b.WriteString(fmt.Sprintf(fddsLayersLineFmt, i, dash7(show(i-1, "upto")), dash7(show(i, "upto")), where))
	}
	if n == 0 {
		b.WriteString("  -\n")
	}
	l.mu.Lock()
	l.listHead, l.list = head, b.String()
	l.mu.Unlock()
	return b.String()
}

// fddsLayerFields are FddsLayerHints's fields: the newest layer and what it was made up to, and the
// last hand given to a layer ("0" and "-" with no layers).
func fddsLayerFields() map[string]string {
	n, upto := 0, ""
	if FddsLayersDir != "" {
		n, upto = fddsLayersNewest(FddsLayersDir)
	}
	l := &fddsLayers
	l.mu.Lock()
	from, to := l.lastFrom, l.lastTo
	l.mu.Unlock()
	if to == "" && n > 0 { // since this kernel started none was given: the newest layer's hand, from its repository
		to = upto
		if n > 1 {
			p, _ := fddsLayerGit(FddsLayersDir, 10*time.Second, "show", fmt.Sprintf("HEAD:%d/upto", n-1))
			from = strings.TrimSpace(p)
		}
	}
	layers := "  -\n"
	if FddsLayersDir != "" {
		layers = fddsLayersList()
	}
	return map[string]string{"layer": strconv.Itoa(n), "layer_upto": dash7(upto), "layer_branch": FddsLayerBranch, "layers": layers, "layers_repo": fddsRepoName(FddsSazRepo),
		"hand_ref": FddsSazHandRef, "answer_branch": FddsSazAnswerBranch, "last_from": dash7(from), "last_to": dash7(to),
		"played": fddsOutcomesText(fddsLayerLastOutcomes()), "result": fddsLayerLastResult()}
}

// fddsLayerLastOutcomes: the last hand over's answered decisions and what was played at each.
func fddsLayerLastOutcomes() []fddsOutcome {
	l := &fddsLayers
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]fddsOutcome(nil), l.lastOutcomes...)
}

// fddsOutcomesText is the outcomes as a game's trajectory writes its steps — [["<deal>.<seq>
// <kind>","answered","played",answer_s,played_s],…], the seconds from the decision to its answer on
// the answers branch and to its play (null unknown): an answer after the play came too late — the data
// put in by .format, not words about it: the person, 12/29,
// .format 的绝不是文字prompt, 而是我刚刚给你那种编码格式 (the uno trajectories' [state, action, …]).
// fddsOutcomesText: the answered decisions as data — each [decision, the answer shown, what was
// played, the answer's seconds, the play's, the decision's window (FddsPlayedFields), the plan's answer
// and the conversation's own when both answered ("" otherwise)]: 12/31 02:12 4.35 and 4.59 the
// conversation's pong came after the offers had gone, 4.9, 4.22, 4.30 its own W after the plan's
// shown, neither in what the conversations were given.
func fddsOutcomesText(outs []fddsOutcome) string {
	var b strings.Builder
	b.WriteByte('[')
	for i, o := range outs {
		if i > 0 {
			b.WriteByte(',')
		}
		closed := o.ClosedS
		if closed == 0 {
			closed = -1 // not known
		}
		fmt.Fprintf(&b, "[%q,%q,%q,%s,%s,%s,%q,%q,%q]", o.Key, o.Answered, o.Played, fddsSecsText(o.AnswerS), fddsSecsText(o.PlayedS), fddsSecsText(closed), o.Plan, o.Conv, o.Script)
	}
	b.WriteByte(']')
	return b.String()
}

// fddsSecsText: seconds as a trajectory's number, one decimal; null for unknown (below 0).
func fddsSecsText(v float64) string {
	if v < 0 {
		return "null"
	}
	return strconv.FormatFloat(v, 'f', 1, 64)
}

// dash7: a commit's 7 characters, "-" for none.
func dash7(sha string) string {
	if sha == "" || sha == "-" {
		return "-"
	}
	return short7(sha)
}

// fddsLayerStat is the layers' state in a few words, for fdds_saz's status line; empty when off.
func fddsLayerStat() string {
	if FddsLayersDir == "" {
		return ""
	}
	n, upto := fddsLayersNewest(FddsLayersDir)
	l := &fddsLayers
	l.mu.Lock()
	defer l.mu.Unlock()
	line := fmt.Sprintf("layers: newest %d (up to %s), %d made, %d not kept, %d hands with no remote decision and %d broken off (no settlement in their segments) since start, making: %v; answered and played: %d the same, %d otherwise, %d at the game's timeout, %d closed before their answer, %d with none played, %d played before the answer was there; results: %d hand(s) %+d (each, the newest last: %s), the plan's shown most in %d (%+d), the conversation's in %d (%+d); the plan's and the conversation's own answers: %d the same, %d differed; the conversation's out of its own scripts: %d; conversations without their sample: %d; lines pushed %d, passed over %d, last %.2fs",
		n, dash7(upto), l.made, l.failed, l.skipped, l.brokenOff, l.updating, l.followed, l.differed, l.autoPlayed, l.closedFirst, l.unplayed, l.beforeAnswer, l.resulted, l.results, fddsHandResultsText(l.handResults), l.planHands, l.planResults, l.convHands, l.convResults, l.planSame, l.planDiffer, l.scripted, FddsLiveNoSample(), l.pushed, l.passed, l.lastTook.Seconds())
	if l.lastErr != "" {
		line += ", last error " + fddsTail(l.lastErr, 120)
	}
	return line
}

// fddsLayerSettledFn: whether the hand up to head is settled in its segments, and what was read (a
// test's own).
var fddsLayerSettledFn = fddsLayerHandSettled

// fddsLayerHandSettled reads the hand's capture as it was at head — the directory head's commit
// wrote its segments in, from the records' git, every segment of it in its order — and follows it
// as the decoder does (net/nnmj): settled when a settlement is among its events.
func fddsLayerHandSettled(records, head string) (bool, string) {
	files, err := fddsLayerGit(records, time.Minute, "diff-tree", "--no-commit-id", "--name-only", "-r", head)
	if err != nil {
		return false, "diff-tree " + short7(head) + ": " + fddsTail(err.Error(), 120)
	}
	// the newest capture among the commit's segments — their names are their start times
	// (fiddler-YYYYMMDD-HHMMSS): with --root in the shallow mirror every file of the tree is listed, and
	// the first is the oldest capture's (12/30 13:33-13:37 the feed's answers came with an empty hand,
	// "0.0", the plan's deal 0: the hand of fiddler-20261218-… read for commits of fiddler-20261230-090013)
	capture := ""
	for _, f := range strings.Split(files, "\n") {
		if i := strings.Index(f, "/"); i > 0 && strings.HasSuffix(f, ".saz") && f[:i] > capture {
			capture = f[:i]
		}
	}
	if capture == "" {
		return false, "no segment in " + short7(head)
	}
	tmp, err := os.MkdirTemp("", "fdds-hand-")
	if err != nil {
		return false, err.Error()
	}
	defer os.RemoveAll(tmp)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	arch := exec.CommandContext(ctx, "git", "-C", records, "archive", "--format=tar", head, "--", capture)
	tar, err := arch.Output()
	if err != nil {
		return false, "git archive " + short7(head) + " " + capture + ": " + err.Error()
	}
	x := exec.CommandContext(ctx, "tar", "-x", "-C", tmp)
	x.Stdin = bytes.NewReader(tar)
	if out, err := x.CombinedOutput(); err != nil {
		return false, "tar: " + fddsTail(string(out), 120)
	}
	recs, segs, err := fiddler.ReadSegments(filepath.Join(tmp, capture), capture)
	if err != nil {
		return false, fmt.Sprintf("%s: %s", capture, fddsTail(err.Error(), 120))
	}
	settled, events := fddsHandSettledIn(recs)
	return settled, fmt.Sprintf("%s, %d segments, %d events", capture, segs, events)
}

// fddsOutcome is an answered decision of a hand and what was played at it: the decision's key as the
// decoder writes it on the answers branch ("<deal>.<seq> <kind>"), the answer, and the action the
// server took next from this player ("-": none came).
type fddsOutcome struct {
	Key, Answered, Played string
	// AnswerS and PlayedS: the seconds from the decision (the event that put it before the player, the
	// server's time as PC1 read it) to its first answer on the answers branch (that commit's time) and to
	// the action played (its event's time); -1 unknown. Late: played before the answer was there.
	AnswerS, PlayedS float64
	Late             bool
	DecidedAt        time.Time // when the decision came before the player, zero unknown
	ClosedS          float64   // seconds from it to the game going past it (its window), -1 unknown
	// Plan, Conv: the plan's answer and the conversation's own when both answered (fddsPlanFirst),
	// each with its seconds from the decision; PlanFirst: the plan's came first
	Plan, Conv   string
	PlanS, ConvS float64
	PlanFirst    bool
	// Script: the script of its own the conversation's answer came out of ("" its own choice or
	// none), fddsNoteScriptAnswer
	Script string
}

// fddsLayerOutcomesFn: the answered decisions of the hand up to head and what was played at each.
var fddsLayerOutcomesFn = fddsLayerOutcomes

// fddsLayerOutcomes reads the answers on the answers branch for the hand's capture — "decision
// <capture> <deal>.<seq> <kind> <choice>" under each — and follows the capture as at head: at each
// answered decision, the action this player made next, as the server took it, is what was played —
// whatever was clicked.  The last deal's only: the hand over.
func fddsLayerOutcomes(records, head string) ([]fddsOutcome, error) {
	capture, recs, err := fddsLayerHandRecords(records, head)
	if err != nil {
		return nil, err
	}
	out, err := fddsLayerGit(records, time.Minute, "log", "--format=%ct%x1f%b%x1e", "-500", "refs/remotes/origin/"+FddsSazAnswerBranch, "--")
	if err != nil {
		return nil, fmt.Errorf("the answers branch: %v", err)
	}
	answered := map[string]string{}      // "<deal>.<seq> <kind>" -> choice, the newest answer of each
	answeredAt := map[string]time.Time{} // and when its first answer was committed
	for _, rec := range strings.Split(out, "\x1e") {
		ct, body, ok := strings.Cut(strings.TrimLeft(rec, "\n"), "\x1f")
		if !ok {
			continue
		}
		at := time.Time{}
		if n, err := strconv.ParseInt(strings.TrimSpace(ct), 10, 64); err == nil {
			at = time.Unix(n, 0)
		}
		for _, l := range strings.Split(body, "\n") {
			f := strings.Fields(l)
			if len(f) == 5 && f[0] == "decision" && f[1] == capture {
				k := f[2] + " " + f[3]
				if _, ok := answered[k]; !ok {
					answered[k] = f[4]
				}
				if !at.IsZero() { // newest first: the last one seen is the first committed
					answeredAt[k] = at
				}
			}
		}
	}
	// the answer's arrival is the earlier of its commit on the branch and its sending to PC1 through
	// the feed — what the disc was shown by: 12/30 02:30:51 11 of 16 said played before the answer was
	// there, by the branch's time, the feed's 2-4 s before it; the person, 12/30: 用"推送时间"和"分支时间"
	// 里更早的那个作为"答案到达"
	return fddsWithBoth(fddsOutcomesIn(recs, answered, fddsArrival(answered, answeredAt, fddsFeedSentAt()))), nil
}

// fddsLayerLastResult: the last hand's result as given to the layer's conversation — this player's
// score change at its settlement, "-" not known: what its layer is written from beside the decisions
// (12/31 02:13 -18000000 a hand, the layer's conversation given the answers and plays alone, not
// whether they won or lost).
func fddsLayerLastResult() string {
	fddsLayers.mu.Lock()
	defer fddsLayers.mu.Unlock()
	if fddsLayers.lastResult == "" {
		return "-"
	}
	return fddsLayers.lastResult
}

// FddsAutoPlayAfter: a play this long or longer after its decision came is the game's own at its
// timeout, not the player's — 12/30 the person: 实际出牌落在 11～13 秒的情况就是时间到了自动出牌了; and
// 12/30 13:02: 9.81 and 9.97 played 3m at 13.9 s and 13.5 s, a tile neither answer named.
var FddsAutoPlayAfter = 11 * time.Second

// fddsPlayedHow: what a decision's play says of its answer — "closed" (the game went past it before
// its answer came: 12/31 02:12 4.35 and 4.59 claims answered pong 10.0 s and 9.7 s after them, the
// offers gone, "none played"), "none" played, "timeout" (played by the
// game at its timeout, FddsAutoPlayAfter, not counted the same or otherwise: the player did not
// choose it), "same", or "differed".
func fddsPlayedHow(o fddsOutcome) string {
	switch {
	case o.AnswerS >= 0 && o.ClosedS > 0 && o.AnswerS > o.ClosedS: // 0: not known (an outcome built without it)
		return "closed"
	case o.Played == "-":
		return "none"
	case o.PlayedS >= FddsAutoPlayAfter.Seconds():
		return "timeout"
	case o.Played == o.Answered:
		return "same"
	}
	return "differed"
}

// fddsWithBoth: each outcome with the plan's answer and the conversation's own when both answered its
// decision, the seconds of each from the decision and which came first — the one shown is the first,
// the other kept beside it: 12/30 07:00:42 5.17 said "answered S, played 4p (differed)", S the
// conversation's that came after the plan's 4p the player followed; the person, 12/30:
// 对照里把两个答案都记下来.
func fddsWithBoth(outs []fddsOutcome) []fddsOutcome {
	fddsScriptAnswers.mu.Lock()
	for i := range outs { // the conversation's answer out of its own script (fdds_script.go)
		outs[i].Script = fddsScriptAnswers.by[outs[i].Key]
	}
	fddsScriptAnswers.mu.Unlock()
	fddsPlans.mu.Lock()
	defer fddsPlans.mu.Unlock()
	for i := range outs {
		o := &outs[i]
		p, okp := fddsPlans.planned[o.Key]
		c, okc := fddsPlans.conv[o.Key]
		if !okp || !okc {
			continue
		}
		o.Plan, o.Conv = p, c
		o.PlanS, o.ConvS = -1, -1
		if !o.DecidedAt.IsZero() {
			o.PlanS = fddsPlans.plannedAt[o.Key].Sub(o.DecidedAt).Seconds()
			o.ConvS = fddsPlans.convAt[o.Key].Sub(o.DecidedAt).Seconds()
		}
		o.PlanFirst = fddsPlans.plannedAt[o.Key].Before(fddsPlans.convAt[o.Key])
	}
	return outs
}

// fddsBothText: an outcome's two answers against what was played, "" when one answered.
func fddsBothText(o fddsOutcome, secs func(float64) string) string {
	if o.Plan == "" || o.Conv == "" {
		return ""
	}
	same := func(c string) string {
		if c == o.Played {
			return "the same"
		}
		return "differed"
	}
	first := "the conversation's"
	if o.PlanFirst {
		first = "the plan's"
	}
	return fmt.Sprintf(" — the plan's %s (%s after it, %s), the conversation's %s (%s after it, %s), %s first",
		o.Plan, secs(o.PlanS), same(o.Plan), o.Conv, secs(o.ConvS), same(o.Conv), first)
}

// fddsLayerResultFn: the hand's result at head — this player's score change at its settlement — and
// whether there is one (a test's own).
var fddsLayerResultFn = fddsLayerResult

func fddsLayerResult(records, head string) (int64, bool, error) {
	_, recs, err := fddsLayerHandRecords(records, head)
	if err != nil {
		return 0, false, err
	}
	tb := nnmj.NewTable()
	h := nnmj.NewHand()
	for _, r := range recs {
		for _, e := range tb.Feed(r) {
			h.Follow(e)
		}
	}
	return h.Result, h.Settled && h.MySeat >= 0, nil
}

// fddsShownBy: how many of a hand's answered decisions showed the plan's answer and how many the
// conversation's — the one that came first when both answered, the plan's when it alone did.
func fddsShownBy(outs []fddsOutcome) (plan, conv int) {
	fddsPlans.mu.Lock()
	defer fddsPlans.mu.Unlock()
	for _, o := range outs {
		switch {
		case o.Plan != "" && o.Conv != "":
			if o.PlanFirst {
				plan++
			} else {
				conv++
			}
		case fddsPlans.planned[o.Key] != "":
			plan++
		default:
			conv++
		}
	}
	return plan, conv
}

// fddsPlanAgreed: of a hand's decisions both the plan and the conversation answered, how many the
// same and how many differed — the plan written before the tile was drawn, the conversation's own
// after: 12/31 02:10-02:12 4.9, 4.22, 4.30 its own W against the plan's 3p, N, 4p.
func fddsPlanAgreed(outs []fddsOutcome) (same, differ int) {
	for _, o := range outs {
		if o.Plan == "" || o.Conv == "" {
			continue
		}
		if o.Plan == o.Conv {
			same++
		} else {
			differ++
		}
	}
	return same, differ
}

// fddsHandResultsKept: how many hands' results the status lists one by one.
const fddsHandResultsKept = 12

// fddsHandResultsText: the hands' results one by one, the newest last, "-" for none — a few hands'
// total says little of how they are played, the luck of each in it: 12/30-31 -8000000, -10000000,
// +3370800, -15370800, -18000000, the first four held back by the network, the catching up and the
// disc gone in 3 s.
func fddsHandResultsText(rs []int64) string {
	if len(rs) == 0 {
		return "-"
	}
	parts := make([]string, len(rs))
	for i, r := range rs {
		parts[i] = fmt.Sprintf("%+d", r)
	}
	return strings.Join(parts, " ")
}

// fddsLayerCountResult adds a hand's result to the status's, and to the plan's or the conversation's
// by whose answers were shown most in it.
func fddsLayerCountResult(res int64, plan, conv int) {
	l := &fddsLayers
	l.mu.Lock()
	defer l.mu.Unlock()
	l.resulted++
	l.results += res
	l.handResults = append(l.handResults, res)
	if len(l.handResults) > fddsHandResultsKept {
		l.handResults = l.handResults[len(l.handResults)-fddsHandResultsKept:]
	}
	if plan > conv {
		l.planHands++
		l.planResults += res
	} else if conv > 0 {
		l.convHands++
		l.convResults += res
	}
}

// fddsArrival: when each answered decision's answer arrived — the earlier of its first commit on the
// answers branch and its first sending to PC1 through the feed; a decision not answered has none.
func fddsArrival(answered map[string]string, branch, feed map[string]time.Time) map[string]time.Time {
	at := map[string]time.Time{}
	for k := range answered {
		b, okb := branch[k]
		f, okf := feed[k]
		switch {
		case okb && okf && f.Before(b), okf && !okb:
			at[k] = f
		case okb:
			at[k] = b
		}
	}
	return at
}

// fddsOutcomesIn follows the records' hands: at each answered decision (answered, by "<deal>.<seq>
// <kind>"), the action this player made next as the server took it; the last deal's, in order, and
// those answered after which no action of this player came, with "-".
func fddsOutcomesIn(recs []any, answered map[string]string, answeredAt map[string]time.Time) []fddsOutcome {
	tb := nnmj.NewTable()
	h := nnmj.NewHand()
	played := map[string]string{}
	decidedAt := map[string]time.Time{} // when each decision came before the player
	playedAt := map[string]time.Time{}  // when its action was played
	closedAt := map[string]time.Time{}  // when the game went past it: the first event it was no longer pending after
	var order []string
	key := "" // the decision last pending: the client's own my_discard clears it before the server's discard comes
	for _, r := range recs {
		for _, e := range tb.Feed(r) {
			if h.Pending != "" {
				key = fmt.Sprintf("%d.%d %s", h.Deals, h.Seq, h.Pending)
			}
			before := h.Acts
			was := ""
			if h.Pending != "" {
				was = fmt.Sprintf("%d.%d %s", h.Deals, h.Seq, h.Pending)
			}
			h.Follow(e)
			at := fddsEventAt(e)
			if now := fmt.Sprintf("%d.%d %s", h.Deals, h.Seq, h.Pending); was != "" && (h.Pending == "" || now != was) && !at.IsZero() {
				if _, ok := closedAt[was]; !ok {
					closedAt[was] = at
				}
			}
			if h.Pending != "" {
				k := fmt.Sprintf("%d.%d %s", h.Deals, h.Seq, h.Pending)
				if _, ok := decidedAt[k]; !ok && !at.IsZero() {
					decidedAt[k] = at
				}
			}
			if key != "" && h.Acts > before {
				if _, ok := played[key]; !ok {
					played[key] = h.Played
					playedAt[key] = at
					order = append(order, key)
				}
				key = ""
			}
		}
	}
	since := func(k string, t time.Time) float64 {
		d, ok := decidedAt[k]
		if !ok || t.IsZero() {
			return -1
		}
		return t.Sub(d).Seconds()
	}
	outcome := func(k, a, p string) fddsOutcome {
		o := fddsOutcome{Key: k, Answered: a, Played: p, AnswerS: since(k, answeredAt[k]), PlayedS: since(k, playedAt[k]), ClosedS: since(k, closedAt[k]), DecidedAt: decidedAt[k]}
		o.Late = p != "-" && !answeredAt[k].IsZero() && !playedAt[k].IsZero() && answeredAt[k].After(playedAt[k])
		return o
	}
	last := fmt.Sprintf("%d.", h.Deals)
	var res []fddsOutcome
	seen := map[string]bool{}
	for _, k := range order {
		if a, ok := answered[k]; ok && strings.HasPrefix(k, last) {
			res = append(res, outcome(k, a, played[k]))
			seen[k] = true
		}
	}
	for k, a := range answered { // answered, and no action of this player came after it
		if strings.HasPrefix(k, last) && !seen[k] {
			res = append(res, outcome(k, a, "-"))
		}
	}
	return res
}

// fddsEventAt: an event's time — the frame's DoneRead as PC1's Fiddler wrote it; zero for none.
func fddsEventAt(e nnmj.Event) time.Time {
	s, _ := e["at"].(string)
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}
	}
	return t
}

// fddsLayerHandRecords reads the hand's capture as it was at head — the directory head's commit wrote
// its segments in, from the records' git, every segment in its order — as records.
func fddsLayerHandRecords(records, head string) (string, []any, error) {
	// --root: in a shallow clone (the live mirror, depth 1) the commit has no parent here
	files, err := fddsLayerGit(records, time.Minute, "diff-tree", "--root", "--no-commit-id", "--name-only", "-r", head)
	if err != nil {
		return "", nil, fmt.Errorf("diff-tree %s: %s", short7(head), fddsTail(err.Error(), 120))
	}
	capture := "" // the newest capture among the commit's segments, as fddsLayerHandSettled
	for _, f := range strings.Split(files, "\n") {
		if i := strings.Index(f, "/"); i > 0 && strings.HasSuffix(f, ".saz") && f[:i] > capture {
			capture = f[:i]
		}
	}
	if capture == "" {
		return "", nil, fmt.Errorf("no segment in %s", short7(head))
	}
	tmp, err := os.MkdirTemp("", "fdds-hand-")
	if err != nil {
		return capture, nil, err
	}
	defer os.RemoveAll(tmp)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	tar, err := exec.CommandContext(ctx, "git", "-C", records, "archive", "--format=tar", head, "--", capture).Output()
	if err != nil {
		return capture, nil, fmt.Errorf("git archive %s %s: %v", short7(head), capture, err)
	}
	x := exec.CommandContext(ctx, "tar", "-x", "-C", tmp)
	x.Stdin = bytes.NewReader(tar)
	if out, err := x.CombinedOutput(); err != nil {
		return capture, nil, fmt.Errorf("tar: %s", fddsTail(string(out), 120))
	}
	recs, _, err := fiddler.ReadSegments(filepath.Join(tmp, capture), capture)
	if err != nil {
		return capture, nil, fmt.Errorf("%s: %s", capture, fddsTail(err.Error(), 120))
	}
	return capture, recs, nil
}

// fddsHandSettledIn follows the records' hand: whether a settlement came, and how many events.
func fddsHandSettledIn(recs []any) (bool, int) {
	tb := nnmj.NewTable()
	h := nnmj.NewHand()
	n := 0
	for _, r := range recs {
		for _, e := range tb.Feed(r) {
			h.Follow(e)
			n++
		}
	}
	return h.Settled, n
}

// fddsLayerAnswered: how many of the hand's commits — the capture's from upto (excluded; none: from
// the first) to head — the answers branch names, as the decoder's -choice writes them ("<sha> <choice>").
func fddsLayerAnswered(records, upto, head string) int {
	rng := head
	if upto != "" {
		rng = upto + ".." + head
	}
	revs, err := fddsLayerGit(records, time.Minute, "rev-list", rng)
	if err != nil {
		return 0
	}
	in := map[string]bool{}
	for _, r := range strings.Fields(revs) {
		in[r] = true
	}
	subj, err := fddsLayerGit(records, time.Minute, "log", "--format=%s", "refs/remotes/origin/"+FddsSazAnswerBranch, "--")
	if err != nil {
		return 0
	}
	k := 0
	seen := map[string]bool{}
	for _, l := range strings.Split(subj, "\n") {
		if f := strings.Fields(l); len(f) >= 2 && in[f[0]] && !seen[f[0]] {
			seen[f[0]] = true
			k++
		}
	}
	return k
}

// fddsLayerEOSDir is the einsteinOS checkout the kernel runs from, where the decoder's pinned commit
// may already be (fdds-bin fetched).
var fddsLayerEOSDir = "."

// fddsLayerDecoderURLRe: the pinned decoder's commit in its URL.
var fddsLayerDecoderURLRe = regexp.MustCompile(`/([0-9a-f]{40})/fddsgame$`)

// fddsLayerDecoderHere is the pinned decoder (FddsSazDecoder, FddsSazDecoderSHA256) on this machine,
// for the layer's conversation to read the records with —
// from the einsteinOS checkout's git at its commit, else from its URL — kept beside the layers once
// its sha256 is the pin's; "-" when it cannot be had.  12/22 18:24-19:20 the layer's conversation,
// with the decoder in its sandbox alone, carried it here in a script as base64, five times over.
func fddsLayerDecoderHere() string {
	want := FddsSazDecoderSHA256
	if FddsLayersDir == "" || len(want) < 12 {
		return "-"
	}
	if fddsLayerArch != fddsLayerPinnedArch {
		return fddsLayerDecoderBuilt(want)
	}
	path := filepath.Join(FddsLayersDir+".decoder", "fddsgame-"+want[:12])
	fddsLayerDecoder.mu.Lock()
	defer fddsLayerDecoder.mu.Unlock()
	if fddsLayerDecoder.path == path { // checked once, not read again
		if _, err := os.Stat(path); err == nil {
			return path
		}
	}
	// not to be had: not tried again for a while
	if fddsLayerDecoder.failed == path && time.Since(fddsLayerDecoder.at) < fddsLayerDecoderRetry {
		return "-"
	}
	sum := func(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }
	if b, err := os.ReadFile(path); err == nil && sum(b) == want {
		fddsLayerDecoder.path = path
		return path
	}
	fddsLayerDecoder.failed, fddsLayerDecoder.at = path, time.Now()
	var got []byte
	if m := fddsLayerDecoderURLRe.FindStringSubmatch(FddsSazDecoder); m != nil {
		if b, err := exec.Command("git", "-C", fddsLayerEOSDir, "show", m[1]+":fddsgame").Output(); err == nil && sum(b) == want {
			got = b
		}
	}
	if got == nil {
		c := &http.Client{Timeout: 2 * time.Minute}
		if r, err := c.Get(FddsSazDecoder); err == nil {
			b, _ := io.ReadAll(r.Body)
			r.Body.Close()
			if r.StatusCode == 200 && sum(b) == want {
				got = b
			}
		}
	}
	if got == nil {
		log.Printf("[fdds_layers] the decoder %s (sha256 %s…) could not be had here", FddsSazDecoder, want[:8])
		return "-"
	}
	os.MkdirAll(filepath.Dir(path), 0o755)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, got, 0o755); err != nil || os.Rename(tmp, path) != nil {
		return "-"
	}
	log.Printf("[fdds_layers] the decoder is here: %s", path)
	fddsLayerDecoder.path, fddsLayerDecoder.failed = path, ""
	return path
}

// fddsLayerPinnedArch is what the pinned decoder runs on (fdds-bin is built for the conversation's
// sandbox), fddsLayerArch this machine.  12/28 tokyo-a1 (aarch64): fddsgame-f650c560a0bd, the pin
// put here, is an ELF x86-64 this machine cannot run.
var (
	fddsLayerPinnedArch = "linux/amd64"
	fddsLayerArch       = runtime.GOOS + "/" + runtime.GOARCH
)

// fddsLayerBuiltFromRe: the source commit fdds-bin's commit message says the pin was built from
// ("fddsgame built from <branch> <sha>").
var fddsLayerBuiltFromRe = regexp.MustCompile(`built from \S+ ([0-9a-f]{40})`)

// fddsLayerDecoderBuilt is the decoder on a machine the pin does not run on: built here, by go build
// of cmd/fddsgame in the source commit the pin's fdds-bin commit names — the same code, for this
// machine — kept beside the layers as fddsgame-<pin's sha256 12>-<os>-<arch>; "-" when it cannot be
// had, not tried again for a while.
func fddsLayerDecoderBuilt(want string) string {
	path := filepath.Join(FddsLayersDir+".decoder", "fddsgame-"+want[:12]+"-"+strings.ReplaceAll(fddsLayerArch, "/", "-"))
	fddsLayerDecoder.mu.Lock()
	defer fddsLayerDecoder.mu.Unlock()
	if _, err := os.Stat(path); err == nil {
		fddsLayerDecoder.path = path
		return path
	}
	if fddsLayerDecoder.failed == path && time.Since(fddsLayerDecoder.at) < fddsLayerDecoderRetry {
		return "-"
	}
	fddsLayerDecoder.failed, fddsLayerDecoder.at = path, time.Now()
	fail := func(why string) string {
		log.Printf("[fdds_layers] the decoder could not be built here (%s): %s", fddsLayerArch, why)
		return "-"
	}
	m := fddsLayerDecoderURLRe.FindStringSubmatch(FddsSazDecoder)
	if m == nil {
		return fail("no commit in " + FddsSazDecoder)
	}
	have := func(c string) bool {
		return exec.Command("git", "-C", fddsLayerEOSDir, "cat-file", "-e", c+"^{commit}").Run() == nil
	}
	fetch := func(c string) {
		if !have(c) {
			exec.Command("git", "-C", fddsLayerEOSDir, "fetch", "-q", "--depth", "1", "origin", c).Run()
		}
	}
	fetch(m[1])
	msg, err := exec.Command("git", "-C", fddsLayerEOSDir, "log", "-1", "--format=%B", m[1]).Output()
	if err != nil {
		return fail("the pin's commit " + m[1][:12] + " is not in " + fddsLayerEOSDir)
	}
	src := fddsLayerBuiltFromRe.FindSubmatch(msg)
	if src == nil {
		return fail("the pin's commit " + m[1][:12] + " names no source it was built from")
	}
	from := string(src[1])
	fetch(from)
	tmp, err := os.MkdirTemp("", "fddsgame-src-")
	if err != nil {
		return fail(err.Error())
	}
	defer os.RemoveAll(tmp)
	tar, err := exec.Command("git", "-C", fddsLayerEOSDir, "archive", "--format=tar", from).Output()
	if err != nil {
		return fail("git archive " + from[:12] + ": " + err.Error())
	}
	x := exec.Command("tar", "-x", "-C", tmp)
	x.Stdin = bytes.NewReader(tar)
	if out, err := x.CombinedOutput(); err != nil {
		return fail("tar: " + strings.TrimSpace(string(out)))
	}
	os.MkdirAll(filepath.Dir(path), 0o755)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	b := exec.CommandContext(ctx, "go", "build", "-trimpath", "-o", path+".tmp", "./cmd/fddsgame")
	b.Dir = tmp
	b.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := b.CombinedOutput(); err != nil {
		return fail("go build: " + strings.TrimSpace(string(out)))
	}
	if os.Rename(path+".tmp", path) != nil {
		return fail("rename")
	}
	log.Printf("[fdds_layers] the decoder is built here: %s (from %s, the source of the pin %s…, which is %s and this machine %s)",
		path, from[:12], want[:8], fddsLayerPinnedArch, fddsLayerArch)
	fddsLayerDecoder.path, fddsLayerDecoder.failed = path, ""
	return path
}

// fddsLayerDecoder: the decoder found here, or the one that could not be had and when.
var fddsLayerDecoder struct {
	mu     sync.Mutex
	path   string
	failed string
	at     time.Time
}

// fddsLayerDecoderRetry: a decoder not to be had is not tried again before this.
var fddsLayerDecoderRetry = 10 * time.Minute
