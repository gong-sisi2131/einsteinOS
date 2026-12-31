package kernel

// fdds_saz_pool: the live conversations of fdds_saz as a LiveStream (live_pool.go) — config, not
// code: a sample (a whole game, 1215_majiang.saz), the conversations' number, two .format templates.
// With no sample set fdds_saz is as it was: one conversation forked at the first commit of a hand.

import (
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// FddsSazSamplePath is the file every conversation of the pool is given — uploaded to its sandbox
// before its first message — to build its tools and its own templates from, before the game starts:
// the decoder's own lines for a recorded game (cmd/fddsgame/testdata/1215_decisions.txt, which
// fddsgame -replay writes), not the game's capture, which the decoder reads and a conversation need
// not; empty: no pool.
var FddsSazSamplePath string

// FddsSazPoolN is the number of conversations kept alive and primed.  Each takes a request of its
// account's window (40) to begin with, and 2.5 MB of upload: 3.
var FddsSazPoolN = 3

// FddsSazPrime is the first message of each conversation of the pool; each {field} is put in by
// .format: the sample's name, the repository, the branches, the decoder, the deadline.
var FddsSazPrime = "saz prime sample=/mnt/user-data/uploads/{sample} n={n} deadline={deadline} effort={effort} sample_url={sample_url}\n" +
	"repo={saz_url} branch={saz_branch} answer_branch={answer_branch}\n" +
	"decoder={decoder} sha256={decoder_sha256} usage: fddsgame [-capture NAME] REPOSITORY (its state line)\n" +
	"sample: the decisions of a game as the decoder writes them, each with what the player played\n" +
	"build: from the sample, in this sandbox, the one command a read is — the newest commit's state line, by the decoder; the hand comes in one message naming a commit (sha=, prev=), and from it you read the hand on, each decision answered within the deadline of its commit\n" +
	FddsSazDecisionYours +
	FddsSazPlanLine +
	FddsSazBranchesNotYours +
	FddsSazPhases +
	FddsLayerHints

// FddsSazDecisionYours is the line of the priming message on who decides: the conversation, each
// decision from its state line — greedy= and layer= hints beside it — its answer a line of its text
// the kernel takes as it streams (claudeweb fddsTextScan) and puts on the answers branch
// (fddsSazAnswerPush); its tools read, none chooses or pushes.  12/29 the person: 输入一堆action, 输出
// action … 有工具调用需要使用吗.  12/29 06:46-06:48 1cf627c0 wrote in the lobby a script of the shanten rule of main's old
// layers/1/infer and ran it once for the hand: its 8 answers, 2-3 s after their commits, were the
// script's, a greedy moved from linux1 into the sandbox — the person, 12/21: 本地只是作为.format(arg).
var FddsSazDecisionYours = "decision: each one yours — read its state line and choose; layer= is the hint beside it; the answer is a line of your text, einsteinos fdds answer <sha> <choice> next:<discard>,… pong:<tile>,…, taken by the kernel as you write it and put on {answer_branch} by it; no script of yours chooses or pushes\n"

// FddsSazPlanLine is the line of the priming message on an answer's next: and pong:, the conversation's
// next choices written with each answer, answered by the kernel when the next decision comes, before
// its next read (fdds_plan.go): 12/30 03:20-03:24 a plan of its own form was never written; the person,
// 12/30: 提前读取策略 … 要设计好 .format 插入什么数据.
var FddsSazPlanLine = "next: the discards after this answer's, first choice first; pong: the tiles you would pong — the first that applies is your next answer when its decision comes, sent before your next read, and stands\n"

// FddsSazBranchesNotYours is the line of the priming message on where the conversation writes: its
// -choice to the answers branch and nothing else, the capture's branch PC1's alone.  12/22 18:24-19:23
// the layer's conversation committed its layers/1/infer and a decoder binary to main, seven commits
// (ad68b3c..770e005), and 12/29 every conversation of the pool read them there as the way to play.
var FddsSazBranchesNotYours = "branches: you push nothing — your answers are lines of your text; {saz_branch} and the other branches are the capture's — nothing of yours goes there\n"

// RoleThinkingOff: the roles whose requests go with no thinking (thinking_mode "off"): the live
// conversation, each step of which — a read, a decision, the next read — is due within its commit's
// deadline.  12/29 09:57:15-09:58:43 3e989014's reading round, with thinking: 4 tool calls in 88.5 s,
// 22 s a step for 2-3 s of reads, its answers 13.8 s and 36 s from their commits; the person, 12/29:
// 如果不加--thinking呢？
func RoleThinkingOff(role string) bool { return role == RoleFddsLive }

// FddsSazPhases is the line of the priming message on the lobby and the hand — the hand read in one
// round (LiveStream.Stream): 12/28 a message per commit, each a request, the proxy refused the second
// within 2 s; 12/21 the person: 不是每个对话一个决策，而是流线跑监测 — and 12/22 18:24-18:44 on
// linux1 the three primed conversations, in the lobby, spent 34 to 50 tool calls each (one at the
// sandbox's limit) on watch loops with sleep, left running with setsid, which died and were written
// again; then waited 2h30 for a hand that was not played and were ended by the idle limit
var FddsSazPhases = "lobby: this first message comes in the lobby, no decision waiting — the capture's branch is live now: filter from it your dataflow (the game's socket among its segments) and make and try your tools on it and on the sample, then the round ends; nothing left running in the background, no loop, no sleep\n" +
	"hand: the message naming a commit begins the hand — in that one round each tool call is one read of the newest commit's state line, returning at once; a decision pending: its answer line written in your text before the next read — no sleep, no timeout, no loop, nothing in the background — until the hand's settlement is in its segments, then the round ends; a message naming a commit after a round ended: read on from it the same way\n"

// FddsSazPoolMessage is the message of each commit of the hand to the conversation it goes to.
var FddsSazPoolMessage = "saz live round={round} deadline={deadline} effort={effort} last_in_time={last_in_time}\n" +
	"repo={saz_url} branch={saz_branch} sha={pointer} prev={prev}\n" +
	"state: {state}\n"

// FddsSazLobbyMessage is the message the pool's conversations waiting are sent when a layer was made
// between hands (fddsSazLobby): the lobby's line and the layers, the newest first, by .format.
var FddsSazLobbyMessage = "saz lobby layer={layer} effort={effort}\n" +
	FddsSazPhases +
	FddsLayerHints

// fddsSazLobby sends the pool's conversations waiting the lobby's message; false with no pool.
func fddsSazLobby() bool {
	fddsSaz.mu.Lock()
	p := fddsSazPool
	fddsSaz.mu.Unlock()
	if p == nil {
		return false
	}
	p.Lobby(FddsSazLobbyMessage)
	return true
}

// fddsSazSampleURL: the sample where a conversation can fetch it too, "-" when it is nowhere but here
// (fddsSampleURL).
var fddsSazSampleURL = "-"

// fddsSampleURL: the sample file at the commit of its checkout, on the repository the decoder is
// fetched from (decoder: https://raw.githubusercontent.com/<owner>/<repo>/<commit>/<file>) — when that
// commit is on a remote branch, the file tracked; "-" otherwise.  12/31 03:41 66684a67's sandbox had
// not the sample uploaded to it and it went on without one; the same bytes on GitHub, a fetch away.
func fddsSampleURL(sample, decoder string) string {
	const raw = "https://raw.githubusercontent.com/"
	if !strings.HasPrefix(decoder, raw) {
		return "-"
	}
	parts := strings.SplitN(strings.TrimPrefix(decoder, raw), "/", 3)
	if len(parts) < 3 {
		return "-"
	}
	dir := filepath.Dir(sample)
	git := func(args ...string) string {
		out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).Output()
		if err != nil {
			return ""
		}
		return strings.TrimSpace(string(out))
	}
	head, rel := git("rev-parse", "HEAD"), git("ls-files", "--full-name", filepath.Base(sample))
	if head == "" || rel == "" || git("branch", "-r", "--contains", head) == "" {
		return "-"
	}
	return raw + parts[0] + "/" + parts[1] + "/" + head + "/" + rel
}

// fddsSazPool is the pool, when there is one.
var fddsSazPool *LiveStream

// fddsSazPoolFields are the pool's templates' fields from the config: no lock of fddsSaz's is taken,
// the pool being dispatched to with it held.
func fddsSazPoolFields(sample string) func() map[string]string {
	return func() map[string]string {
		url := FddsSazURL
		if url == "" {
			url = FddsSazRepo
		}
		m := map[string]string{
			"sample": sample, "sample_url": fddsSazSampleURL, "effort": os.Getenv("EINSTEINOS_FDDS_EFFORT"), "last_in_time": fddsSazLastIn(),
			"saz_url": url, "saz_branch": FddsSazBranch, "answer_branch": FddsSazAnswerBranch,
			"decoder": FddsSazDecoder, "decoder_sha256": FddsSazDecoderSHA256,
		}
		for k, v := range fddsLayerFields() {
			m[k] = v
		}
		return m
	}
}

// FddsSazStartPool makes the pool of the config and registers it as the stream of RoleFddsLive; with
// no FddsSazSamplePath it does nothing.  Its conversations are started by what the stream's
// activity says (fddsSazMain), not here.
func FddsSazStartPool() error {
	if FddsSazSamplePath == "" {
		return nil
	}
	data, err := os.ReadFile(FddsSazSamplePath)
	if err != nil {
		return fmt.Errorf("fdds_saz: the sample: %w", err)
	}
	name := filepath.Base(FddsSazSamplePath)
	fddsSazSampleURL = fddsSampleURL(FddsSazSamplePath, FddsSazDecoder)
	log.Printf("[live fdds_saz] the sample %s is uploaded to each conversation and at %s", name, fddsSazSampleURL)
	p := &LiveStream{
		Name: "fdds_saz", Role: RoleFddsLive, N: FddsSazPoolN,
		Sample:   []ForkFile{{Name: name, Data: data}},
		Prime:    FddsSazPrime,
		Message:  FddsSazPoolMessage,
		State:    func(p string) string { return fddsLiveStateFn(p) }, // the commit's state line (fddsLiveState)
		Deadline: FddsShadowDeadline,
		Fields:   fddsSazPoolFields(name),
		Stream:   true, // the hand read in one round, not a message per commit
	}
	RegisterLiveStream(p)
	fddsSaz.mu.Lock()
	fddsSazPool = p
	fddsSaz.mu.Unlock()
	return nil
}

// fddsSazMain takes the newest commit read of the capture's branch.  The first read is what was
// there before; one that moves after it is the stream's activity — the game's socket is up, a hand
// not yet dealt — and the pool is made ready: Ensure starts the conversations missing, so that they
// are primed with the sample when the first decision comes, not forked by it.
func fddsSazMain(sha string) {
	s := &fddsSaz
	s.mu.Lock()
	p, moved := fddsSazPool, sha != "" && s.mainSha != "" && sha != s.mainSha
	if sha != "" && sha != s.mainSha {
		fddsLiveMoved(sha) // the mirror follows main: an answer's commit is here when it is taken
	}
	if sha != "" {
		s.mainSha = sha
		if s.mainSeenAt == nil {
			s.mainSeenAt = map[string]time.Time{}
		}
		if _, ok := s.mainSeenAt[sha]; !ok { // when this machine read it: an answer naming it is timed from it
			s.mainSeenAt[sha] = fddsSazNow()
			s.mainOrder = append(s.mainOrder, sha)
			if len(s.mainOrder) > fddsSazKeep {
				delete(s.mainSeenAt, s.mainOrder[0])
				s.mainOrder = s.mainOrder[1:]
			}
		}
	}
	s.mu.Unlock()
	if p != nil && moved {
		p.Ensure()
	}
}

// fddsSazStopPool ends the pool: its conversations waiting are told there is no next message.
func fddsSazStopPool() {
	fddsSaz.mu.Lock()
	p := fddsSazPool
	fddsSaz.mu.Unlock()
	if p != nil {
		p.Stop()
	}
}

// fddsSazStatusLine is the state of fdds_saz in one line, written every ten reads: the newest commits
// of the hand's ref and of the capture's branch, the last ls-remote's time and the longest since the
// last line, the answers in time, late and refused, the commits past their deadline with none, and
// the pool's — so that a run's log has the clock of every stage of it on the machine.
func fddsSazStatusLine() string {
	s := &fddsSaz
	s.mu.Lock()
	p := fddsSazPool
	line := fmt.Sprintf("[fdds_saz] status: hand-ref %s main %s; %d reads, %d failed, last %.2fs, longest %.2fs; answers %d in time, %d late, %d refused, %d with none",
		short7(s.head), short7(s.mainSha), s.reads, s.fails, s.readLast.Seconds(), s.readMax.Seconds(), s.inTime, s.late, s.refused, s.missed)
	s.readMax = 0
	s.mu.Unlock()
	if p != nil {
		line += "; " + p.Stat()
	}
	if ls := fddsLayerStat(); ls != "" {
		line += "; " + ls
	}
	return line
}
